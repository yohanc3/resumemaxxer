package telegram

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func digest(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// Only the private bot receives the second secret. A forwarded URL alone cannot link accounts.
func (t *TelegramHandler) linkBot(ctx context.Context, msg *tgbotapi.Message) error {
	token := strings.TrimPrefix(msg.CommandArguments(), "link_")
	code := rand.Text()[:8]
	result, err := t.db.ExecContext(ctx, `UPDATE telegram_links SET chat_id=$2, telegram_user_id=$3,code_hash=$4
		WHERE token_hash=$1 AND expires_at>now() AND code_hash IS NULL`, digest(token), msg.Chat.ID, msg.From.ID, digest(code))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	text := "This link has expired or was used. Start again on the website."
	if n == 1 {
		text = "Your ResumeMaxxer link code is " + code + ". Enter it only on your own signed-in ResumeMaxxer page. Linking shares your resume and job history with that account. Never send this code to anyone."
	}
	_, err = t.bot.Send(tgbotapi.NewMessage(msg.Chat.ID, text))
	return err
}

func (t *TelegramHandler) startLink(w http.ResponseWriter, r *http.Request, a account) {
	token := rand.Text()
	_, err := t.db.ExecContext(r.Context(), `INSERT INTO telegram_links(token_hash,session_hash,expires_at)
		VALUES($1,$2,now()+interval '5 minutes')
		ON CONFLICT(session_hash) DO UPDATE SET token_hash=excluded.token_hash,expires_at=excluded.expires_at,
		code_hash=NULL,chat_id=NULL,telegram_user_id=NULL,attempts=0`, digest(token), a.session)
	if err != nil {
		serverError(w)
		return
	}
	respond(w, map[string]string{"url": "https://t.me/" + t.bot.Self.UserName + "?start=link_" + token})
}

var errCode = errors.New("invalid or expired code")
var errConflict = errors.New("accounts already linked or both have resume data")

func (t *TelegramHandler) finishLink(ctx context.Context, a account, code string) error {
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var chat, sender int64
	var want []byte
	err = tx.QueryRowContext(ctx, `SELECT chat_id,telegram_user_id,code_hash FROM telegram_links
		WHERE session_hash=$1 AND code_hash IS NOT NULL AND expires_at>now() AND attempts<5 FOR UPDATE`, a.session).Scan(&chat, &sender, &want)
	if errors.Is(err, sql.ErrNoRows) {
		return errCode
	}
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(digest(strings.ToUpper(strings.TrimSpace(code))), want) != 1 {
		if _, err = tx.ExecContext(ctx, "UPDATE telegram_links SET attempts=attempts+1 WHERE session_hash=$1", a.session); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		return errCode
	}

	// Keep the existing Telegram subscriber and all of its jobs when linking a fresh web login.
	var id, webID string
	err = tx.QueryRowContext(ctx, `SELECT id,web_id FROM subscribers WHERE id=$1 AND web_id=$2 AND chat_id IS NULL FOR UPDATE`, a.id, a.webID).Scan(&id, &webID)
	if errors.Is(err, sql.ErrNoRows) {
		return errConflict
	}
	if err != nil {
		return err
	}
	var existing string
	var available bool
	err = tx.QueryRowContext(ctx, `SELECT id,web_id IS NULL AND (telegram_user_id IS NULL OR telegram_user_id=$2)
		FROM subscribers WHERE chat_id=$1 FOR UPDATE`, chat, sender).Scan(&existing, &available)
	if err == nil {
		if !available {
			return errConflict
		}
		// Refuse destructive merges. Only discard a completely empty web placeholder.
		res, err := tx.ExecContext(ctx, `DELETE FROM subscribers WHERE id=$1
		 AND NOT EXISTS(SELECT FROM subscription_queue WHERE subscriber_id=$1)
		 AND NOT EXISTS(SELECT FROM resume_generation_queue WHERE subscriber_id=$1)
		 AND NOT EXISTS(SELECT FROM resumes WHERE subscriber_id=$1)
		 AND NOT EXISTS(SELECT FROM parsed_resumes WHERE subscriber_id=$1)`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errConflict
		}
		id = existing
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE subscribers SET web_id=$1,chat_id=$2,telegram_user_id=$3,
		is_telegram_enabled=true WHERE id=$4`, webID, chat, sender, id)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM telegram_links WHERE session_hash=$1", a.session); err != nil {
		return err
	}
	return tx.Commit()
}
