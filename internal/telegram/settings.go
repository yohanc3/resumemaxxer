package telegram

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/lib/pq"
	"github.com/yohanc3/resumemaxxer/internal/llm"
)

type settingsDraft struct {
	subscriberID string
	signupID     string
	messageID    int
	prefix       string
	expires      time.Time
	choices      preferences
}

func (t *TelegramHandler) openSettings(ctx context.Context, msg *tgbotapi.Message) error {
	if msg.Chat == nil || !msg.Chat.IsPrivate() || msg.From == nil || msg.From.ID != msg.Chat.ID {
		return nil
	}

	chatID := msg.Chat.ID
	var status string
	var pending []byte
	draft := settingsDraft{prefix: "settings"}
	p := &draft.choices

	// Bind the draft to this signup so an old button cannot edit a replacement.
	err := t.db.QueryRowContext(ctx, `
		SELECT s.id, q.id, CASE WHEN q.failures>=3 THEN 'failed' ELSE q.status END, s.preferences, s.f1_alert_mode, s.job_type_preference,
		       s.minimum_match, q.preferences_draft
		FROM subscribers s JOIN subscription_queue q ON q.subscriber_id = s.id
		WHERE s.chat_id = $1
	`, chatID).Scan(&draft.subscriberID, &draft.signupID, &status, pq.Array(&p.Categories), &p.F1Mode, &p.JobType, &p.MinimumMatch, &pending)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = t.bot.Send(tgbotapi.NewMessage(chatID, "Send your resume (PDF) to start signup."))
		return err
	case err != nil:
		return err
	case status == "failed":
		_, err = t.bot.Send(tgbotapi.NewMessage(chatID, "Signup failed. Send your resume again to restart."))
		return err
	case status == "awaiting_preferences":
		draft.prefix = "signup"
		if pending != nil {
			if err := json.Unmarshal(pending, p); err != nil {
				return err
			}
		}
	case status != "finished":
		_, err = t.bot.Send(tgbotapi.NewMessage(chatID, "Signup is still processing. Please wait for the next message."))
		return err
	}

	prompt := preferencePrompt
	if draft.prefix == "settings" {
		prompt += "\n\nMinimum match — Low+ includes all matches. Choose a higher minimum to receive only that level and above."
	}
	message := tgbotapi.NewMessage(chatID, prompt)
	message.ReplyMarkup = p.keyboard(draft.prefix)
	sent, err := t.bot.Send(message)
	if err != nil {
		return err
	}

	draft.messageID = sent.MessageID
	draft.expires = time.Now().Add(15 * time.Minute)
	t.settings[chatID] = &draft
	return nil
}

func (t *TelegramHandler) editSettings(ctx context.Context, chatID int64, draft *settingsDraft, action string, answer func(string) error) error {
	p := &draft.choices
	var confirmation string

	switch action {
	case "cancel":
		confirmation = "Changes canceled."
	case "Submit":
		if problem := p.validationError(); problem != "" {
			return answer(problem)
		}

		// Save all choices together, without touching the signup queue.
		var savedID string
		err := t.db.QueryRowContext(ctx, `
			UPDATE subscribers SET preferences = $1, f1_alert_mode = $2, job_type_preference = $3, minimum_match = $4
			WHERE id = $5 AND chat_id = $6 AND EXISTS (SELECT FROM subscription_queue
		            WHERE id=$7 AND subscriber_id=$5 AND status='finished') RETURNING id
		`, pq.Array(p.Categories), p.F1Mode, p.JobType, p.MinimumMatch, draft.subscriberID, chatID, draft.signupID).Scan(&savedID)
		if err != nil {
			_ = answer("Could not save preferences. Try again.")
			return err
		}
		confirmation = "Preferences saved."
	default:
		if slices.Contains(llm.MatchLevels, action) {
			if action == p.MinimumMatch {
				return answer("")
			}
			p.MinimumMatch = action
		} else if !p.selectOption(action) {
			return answer("")
		}
		if err := answer(""); err != nil {
			return err
		}
		_, err := t.bot.Request(tgbotapi.NewEditMessageReplyMarkup(chatID, draft.messageID, p.keyboard(draft.prefix)))
		return err
	}

	delete(t.settings, chatID)
	_, err := t.bot.Request(tgbotapi.NewEditMessageText(chatID, draft.messageID, confirmation))
	return errors.Join(err, answer(""))
}
