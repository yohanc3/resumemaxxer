package telegram

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/lib/pq"
)

type settingsDraft struct {
	subscriberID string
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

	// Each resume upload creates a subscriber. Open the most recent signup for this chat.
	err := t.db.QueryRowContext(ctx, `
		SELECT s.id, q.status, s.preferences, s.f1_alert_mode, s.job_type_preference, q.preferences_draft
		FROM subscribers s JOIN subscription_queue q ON q.subscriber_id = s.id
		WHERE s.chat_id = $1
		ORDER BY s.created_at DESC LIMIT 1
	`, chatID).Scan(&draft.subscriberID, &status, pq.Array(&p.Categories), &p.F1Mode, &p.JobType, &pending)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = t.bot.Send(tgbotapi.NewMessage(chatID, "Send your resume (PDF) to start signup."))
		return err
	case err != nil:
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

	message := tgbotapi.NewMessage(chatID, preferencePrompt)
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

		var savedID string
		err := t.db.QueryRowContext(ctx, `
			UPDATE subscribers SET preferences = $1, f1_alert_mode = $2, job_type_preference = $3
			WHERE id = $4 AND chat_id = $5 RETURNING id
		`, pq.Array(p.Categories), p.F1Mode, p.JobType, draft.subscriberID, chatID).Scan(&savedID)
		if err != nil {
			_ = answer("Could not save preferences. Try again.")
			return err
		}
		confirmation = "Preferences saved."
	default:
		if !p.selectOption(action) {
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
