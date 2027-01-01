package telegram

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/lib/pq"
	objectstorage "github.com/yohanc3/resumemaxxer/internal/storage/objectStorage"
)

func (t *TelegramHandler) restartTelegram(ctx context.Context, chat, sender int64, url string) error {
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `
		INSERT INTO subscribers(id,chat_id,telegram_user_id) VALUES(gen_random_uuid(),$1,$2)
		ON CONFLICT(chat_id) DO UPDATE SET telegram_user_id=EXCLUDED.telegram_user_id
		WHERE subscribers.telegram_user_id IS NULL OR subscribers.telegram_user_id=EXCLUDED.telegram_user_id
		RETURNING id`, chat, sender).Scan(&id)
	if err != nil {
		return err
	}
	if err = restartSignup(ctx, tx, id, url); err != nil {
		return err
	}
	return tx.Commit()
}

// Caller locks the account first. A fresh queue ID invalidates old workers and keyboards.
func restartSignup(ctx context.Context, tx *sql.Tx, id string, url string) error {
	for _, query := range []string{
		`UPDATE subscribers SET preferences=DEFAULT, f1_alert_mode=DEFAULT,
		     job_type_preference=DEFAULT, minimum_match=DEFAULT WHERE id=$1`,
		`UPDATE resume_generation_queue SET status='skipped'
		     WHERE subscriber_id=$1 AND status IN ('create_tailored_resume','deliver')`,
		`DELETE FROM resumes WHERE subscriber_id=$1`,
		`INSERT INTO parsed_resumes(subscriber_id) VALUES($1) ON CONFLICT(subscriber_id)
		     DO UPDATE SET parsed_resume=NULL, screening_profile=NULL, updated_at=now()`,
		`DELETE FROM subscription_queue WHERE subscriber_id=$1`,
	} {
		if _, err := tx.ExecContext(ctx, query, id); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO subscription_queue(subscriber_id,telegram_document_url,status)
		VALUES($1,NULLIF($2,''),CASE WHEN $2::text='' THEN 'parse_resume_text' ELSE 'archive' END)`, id, url)
	return err
}

func (t *TelegramHandler) archiveResume(ctx context.Context, s *SignupQueueJob) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.telegramDocumentURL, nil)
	if err != nil {
		return errors.New("invalid Telegram file URL")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return errors.New("could not download Telegram file")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Telegram file status %d", resp.StatusCode)
	}
	pdf, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	s.filename, s.objectKey = objectstorage.CreateFileMetadata(s.subscriberID)
	_, err = t.objectStorage.Put(ctx, pdf, s.objectKey, "application/pdf")
	return err
}

// Do slow storage and parsing outside the transaction. Publish only if this
// exact attempt still owns the step, including after an interrupted signup.
func (t *TelegramHandler) handleSignup(ctx context.Context, s *SignupQueueJob) error {
	for {
		var parsed []byte
		var profile string
		switch s.status {
		case "archive":
			if err := t.archiveResume(ctx, s); err != nil {
				return err
			}
		case "parse_resume_text":
			pdf, err := t.objectStorage.Get(ctx, s.objectKey)
			if err != nil {
				return err
			}
			resume, err := t.resumeHandler.ParseResume(ctx, pdf)
			if err != nil {
				return fmt.Errorf("parse resume: %w", err)
			}
			parsed, err = json.Marshal(resume)
			if err != nil {
				return err
			}
			profile = resume.ScreeningProfile()
		case "awaiting_preferences", "finished":
			return nil
		}
		err := t.advanceSignup(ctx, s, parsed, profile)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (t *TelegramHandler) advanceSignup(ctx context.Context, s *SignupQueueJob, parsed []byte, profile string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var web bool
	err = tx.QueryRowContext(ctx, `SELECT telegram_document_url IS NULL FROM subscription_queue
		WHERE id=$1 AND subscriber_id=$2 AND status=$3 FOR UPDATE`, s.id, s.subscriberID, s.status).Scan(&web)
	if err != nil {
		return err
	}
	var next string
	switch s.status {
	case "archive":
		_, err = tx.ExecContext(ctx, `INSERT INTO resumes(subscriber_id,object_key,filename,status)
		  VALUES($1,$2,$3,'archived') ON CONFLICT(subscriber_id) DO UPDATE
		  SET object_key=excluded.object_key,filename=excluded.filename,status='archived'`, s.subscriberID, s.objectKey, s.filename)
		next = "parse_resume_text"
	case "parse_resume_text":
		_, err = tx.ExecContext(ctx, `UPDATE parsed_resumes SET parsed_resume=$1, screening_profile=$2,updated_at=now()
		   WHERE subscriber_id=$3`, string(parsed), profile, s.subscriberID)
		next = "send_preferences_request"
		if web {
			next = "awaiting_preferences"
		}
	case "send_preferences_request":
		var p preferences
		err = tx.QueryRowContext(ctx, `SELECT preferences,f1_alert_mode,job_type_preference FROM subscribers WHERE id=$1`, s.subscriberID).Scan(pq.Array(&p.Categories), &p.F1Mode, &p.JobType)
		if err != nil {
			return err
		}
		msg := tgbotapi.NewMessage(s.chatID, preferencePrompt)
		msg.ReplyMarkup = p.keyboard(s.id)
		_, err = t.bot.Send(msg)
		next = "awaiting_preferences"
	case "notify_user":
		if !web {
			_, err = t.bot.Send(tgbotapi.NewMessage(s.chatID, "Signup complete. Your job preferences are saved."))
		}
		next = "finished"
	default:
		return fmt.Errorf("unknown signup step %q", s.status)
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE subscription_queue SET status=$1,failures=0,claim_token=NULL,claim_until=NULL WHERE id=$2`, next, s.id)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.status = next
	return nil
}

// Bound retries on malformed documents. A new upload always starts at zero.
func (t *TelegramHandler) failSignup(ctx context.Context, s *SignupQueueJob) error {
	var failures int
	err := t.db.QueryRowContext(ctx, `UPDATE subscription_queue SET failures=failures+1
		WHERE id=$1 AND status=$2 RETURNING failures`, s.id, s.status).Scan(&failures)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if failures == 3 && s.telegramDocumentURL != "" {
		_, err = t.bot.Send(tgbotapi.NewMessage(s.chatID, "Signup failed. Send your resume again to restart."))
	}
	return err
}
