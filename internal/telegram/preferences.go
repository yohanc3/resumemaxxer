package telegram

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/lib/pq"
)

const preferencePrompt = `Choose one or more job categories, then pick a job type and an alert option.

All jobs — Get every posting in your categories.
Highlight F-1 — Get every posting, with a ⭐ when the employer explicitly welcomes F-1 applicants.
F-1 only — Get starred postings only. Jobs with no F-1 information are skipped.`

// Ordered from the lowest selectable minimum to the highest.
var matchLevels = []string{"Low match", "Fair match", "Good match", "Strong match"}

var categories = []string{"Software", "AI/ML/Data", "Product", "Hardware", "Quant"}

type preferences struct {
	Categories   []string
	F1Mode       string
	JobType      string
	MinimumMatch string `json:",omitempty"`
}

func (p *preferences) selectOption(action string) bool {
	switch action {
	case "internship", "new_grad":
		if p.JobType == action {
			return false
		}
		p.JobType = action
	case "all", "highlight", "only":
		if p.F1Mode == action {
			return false
		}
		p.F1Mode = action
	default:
		if !slices.Contains(categories, action) {
			return false
		}

		i := slices.Index(p.Categories, action)
		if i == -1 {
			p.Categories = append(p.Categories, action)
		} else {
			p.Categories = slices.Delete(p.Categories, i, i+1)
		}
	}
	return true
}

func (p preferences) validationError() string {
	if len(p.Categories) == 0 {
		return "Select at least one category."
	}
	if p.JobType != "internship" && p.JobType != "new_grad" {
		return "Choose Internships or New grad."
	}
	return ""
}

func (p preferences) keyboard(prefix string) tgbotapi.InlineKeyboardMarkup {
	button := func(label, action string, selected bool) tgbotapi.InlineKeyboardButton {
		if selected {
			label = "✅ " + label
		}
		return tgbotapi.NewInlineKeyboardButtonData(label, prefix+":"+action)
	}

	var buttons []tgbotapi.InlineKeyboardButton
	for _, category := range categories {
		selected := slices.Contains(p.Categories, category)
		buttons = append(buttons, button(category, category, selected))
	}

	controls := tgbotapi.NewInlineKeyboardRow(button("Save preferences", "Submit", false))
	if prefix == "settings" {
		controls = append(controls, button("Cancel", "cancel", false))
	}

	rows := [][]tgbotapi.InlineKeyboardButton{
		tgbotapi.NewInlineKeyboardRow(buttons[:3]...),
		tgbotapi.NewInlineKeyboardRow(buttons[3:]...),
		tgbotapi.NewInlineKeyboardRow(
			button("All jobs", "all", p.F1Mode == "all"),
			button("Highlight F-1", "highlight", p.F1Mode == "highlight"),
			button("F-1 only", "only", p.F1Mode == "only"),
		),
		tgbotapi.NewInlineKeyboardRow(
			button("Internships", "internship", p.JobType == "internship"),
			button("New grad", "new_grad", p.JobType == "new_grad"),
		),
	}
	if prefix == "settings" {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			button("🟥 Low+", "Low match", p.MinimumMatch == "Low match"),
			button("🟧 Fair+", "Fair match", p.MinimumMatch == "Fair match"),
			button("🟨 Good+", "Good match", p.MinimumMatch == "Good match"),
			button("🟩 Strong", "Strong match", p.MinimumMatch == "Strong match"),
		))
	}
	return tgbotapi.NewInlineKeyboardMarkup(append(rows, controls)...)
}

func (t *TelegramHandler) sendUserPreferencesMessage(ctx context.Context, s *SignupQueueJob) error {
	var p preferences
	err := t.db.QueryRowContext(ctx, `
		SELECT preferences, f1_alert_mode, job_type_preference FROM subscribers WHERE id = $1
	`, s.subscriberID).Scan(pq.Array(&p.Categories), &p.F1Mode, &p.JobType)
	if err != nil {
		return err
	}

	message := tgbotapi.NewMessage(s.chatID, preferencePrompt)
	message.ReplyMarkup = p.keyboard(s.subscriberID)
	if _, err := t.bot.Send(message); err != nil {
		return err
	}

	_, err = t.db.ExecContext(ctx, `
		UPDATE subscription_queue SET claim_token = NULL, claim_until = NULL
		WHERE subscriber_id = $1
	`, s.subscriberID)
	return err
}

func (t *TelegramHandler) handleUserPreferencesCallback(ctx context.Context, cb *tgbotapi.CallbackQuery) error {
	if cb == nil {
		return nil
	}

	answer := func(text string) error {
		_, err := t.bot.Request(tgbotapi.NewCallback(cb.ID, text))
		return err
	}

	if cb.Message == nil || cb.Message.Chat == nil || !cb.Message.Chat.IsPrivate() || cb.From == nil {
		return answer("Open /settings in our private chat.")
	}

	chatID := cb.Message.Chat.ID
	prefix, action, ok := strings.Cut(cb.Data, ":")
	if !ok || cb.From.ID != chatID {
		return answer("Invalid selection.")
	}

	id := prefix
	draft := t.settings[chatID]
	if id == "settings" || id == "signup" {
		if draft == nil || draft.prefix != prefix || draft.messageID != cb.Message.MessageID || time.Now().After(draft.expires) {
			return answer("Open /settings again.")
		}
		if prefix == "settings" {
			return t.editSettings(ctx, chatID, draft, action, answer)
		}
		id = draft.subscriberID
	} else if draft != nil && draft.subscriberID == id {
		return answer("Use the latest /settings message.")
	}

	p, err := t.updateSignupPreferences(ctx, id, chatID, action)
	if errors.Is(err, errNoChange) {
		return answer("")
	}
	if errors.Is(err, sql.ErrNoRows) {
		return answer("This signup is no longer active.")
	}
	if err != nil {
		_ = answer("Could not update preferences. Try again.")
		return err
	}

	if action == "Submit" && p.validationError() != "" {
		return answer(p.validationError())
	}

	if err := answer(""); err != nil {
		return err
	}

	if action == "Submit" {
		delete(t.settings, chatID)
		_, err = t.bot.Request(tgbotapi.NewDeleteMessage(chatID, cb.Message.MessageID))
	} else {
		_, err = t.bot.Request(tgbotapi.NewEditMessageReplyMarkup(chatID, cb.Message.MessageID, p.keyboard(prefix)))
	}
	return err
}

var errNoChange = errors.New("unchanged preference")

func (t *TelegramHandler) updateSignupPreferences(ctx context.Context, id string, chatID int64, action string) (preferences, error) {
	var p preferences
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()

	// Serialize taps on this signup. Existing keyboards start with the saved categories.
	var draft []byte
	err = tx.QueryRowContext(ctx, `
		SELECT s.preferences, s.f1_alert_mode, s.job_type_preference, q.preferences_draft
		FROM subscription_queue q
		JOIN subscribers s ON s.id = q.subscriber_id
		WHERE s.id = $1 AND s.chat_id = $2 AND q.status = 'awaiting_preferences'
		FOR UPDATE OF q
	`, id, chatID).Scan(pq.Array(&p.Categories), &p.F1Mode, &p.JobType, &draft)
	if err != nil {
		return p, err
	}

	if draft != nil {
		if err := json.Unmarshal(draft, &p); err != nil {
			return p, err
		}
	}

	if action == "Submit" {
		if p.validationError() != "" {
			return p, nil
		}
		err = saveSignupPreferences(ctx, tx, id, p)
	} else {
		if !p.selectOption(action) {
			return p, errNoChange
		}
		draft, err = json.Marshal(p)
		if err != nil {
			return p, err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE subscription_queue SET preferences_draft = $1 WHERE subscriber_id = $2
		`, string(draft), id)
	}
	if err != nil {
		return p, err
	}
	return p, tx.Commit()
}

// Publish both preferences and advance signup together, before deleting the keyboard.
func saveSignupPreferences(ctx context.Context, tx *sql.Tx, id string, p preferences) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE subscribers SET preferences = $1, f1_alert_mode = $2, job_type_preference = $3 WHERE id = $4
	`, pq.Array(p.Categories), p.F1Mode, p.JobType, id)
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE subscription_queue
		SET status = 'notify_user', queued_at = NOW(), preferences_draft = NULL
		WHERE subscriber_id = $1 AND status = 'awaiting_preferences'
	`, id)
	return err
}
