package telegram

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/lib/pq"
)

type linkCode struct {
	subscriberID string
	expires      time.Time
}

func (t *TelegramHandler) sendLinkCode(ctx context.Context, msg *tgbotapi.Message) error {
	if msg.Chat == nil || !msg.Chat.IsPrivate() || msg.From == nil || msg.From.ID != msg.Chat.ID {
		return nil
	}

	// Follow /settings and target the latest subscriber at the time the code is issued.
	var id string
	err := t.db.QueryRowContext(ctx, `
		SELECT id FROM subscribers WHERE chat_id = $1
		ORDER BY created_at DESC, id DESC LIMIT 1`, msg.Chat.ID).Scan(&id)
	text := "Send your resume (PDF) to start signup, then open the link from the website again."
	if err == nil {
		code := rand.Text()[:10]
		const ttl = 5 * time.Minute
		t.linkCodes.Store(code, linkCode{id, time.Now().Add(ttl)})
		time.AfterFunc(ttl, func() { t.linkCodes.Delete(code) })
		text = "Your ResumeMaxxer code is " + code + ". Enter it only on your own signed-in ResumeMaxxer page within five minutes. Never share this code."
	} else if err != sql.ErrNoRows {
		return err
	}
	_, err = t.bot.Send(tgbotapi.NewMessage(msg.Chat.ID, text))
	return err
}

func (t *TelegramHandler) connectTelegram(w http.ResponseWriter, r *http.Request, webID string) {
	var input struct{ Code string }
	if json.NewDecoder(r.Body).Decode(&input) != nil {
		http.Error(w, "Enter the code from the bot.", 400)
		return
	}

	value, _ := t.linkCodes.LoadAndDelete(strings.ToUpper(strings.TrimSpace(input.Code)))
	code, ok := value.(linkCode)
	if !ok || !time.Now().Before(code.expires) {
		http.Error(w, "Invalid or expired code. Request a new code in Telegram.", 400)
		return
	}
	var id string
	err := t.db.QueryRowContext(r.Context(), `
		UPDATE subscribers SET web_user_id = $1
		WHERE id = $2 AND web_user_id IS NULL RETURNING id`, webID, code.subscriberID).Scan(&id)
	var pgErr *pq.Error
	if err == sql.ErrNoRows || (errors.As(err, &pgErr) && pgErr.Code == "23505") {
		http.Error(w, "One of these accounts is already linked.", 409)
		return
	}
	if err != nil {
		serverError(w)
		return
	}
	w.WriteHeader(204)
}
