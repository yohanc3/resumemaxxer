package telegram

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestSettings(t *testing.T) {
	db := preferencesDB(t)
	ctx := t.Context()
	messageID := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bottest/getMe":
			fmt.Fprint(w, `{"ok":true,"result":{"id":1}}`)
		case "/bottest/sendMessage":
			messageID++
			fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d}}`, messageID)
		default:
			fmt.Fprint(w, `{"ok":true,"result":true}`)
		}
	}))
	defer server.Close()

	bot, err := tgbotapi.NewBotAPIWithAPIEndpoint("test", server.URL+"/bot%s/%s")
	if err != nil {
		t.Fatal(err)
	}
	h := NewTelegramHandler(db, nil, bot, nil, 1)
	msg := &tgbotapi.Message{Chat: &tgbotapi.Chat{ID: 42, Type: "private"}, From: &tgbotapi.User{ID: 42}}
	open := func() {
		t.Helper()
		if err := h.openSettings(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	tap := func(data string) error {
		return h.handleUserPreferencesCallback(ctx, &tgbotapi.CallbackQuery{Message: msg, From: msg.From, Data: data})
	}
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}

	msg.Chat.Type = "group"
	open()
	msg.Chat.Type = "private"
	msg.Chat.ID, msg.From.ID = 99, 99
	open()
	msg.Chat.ID, msg.From.ID = 42, 42
	exec("UPDATE subscription_queue SET status='archive'")
	open()
	if len(h.settings) != 0 {
		t.Fatal("opened settings without an eligible signup")
	}

	exec("UPDATE subscription_queue SET status='awaiting_preferences'")
	open()
	msg.MessageID = h.settings[42].messageID
	if err := tap("signup:Software"); err != nil {
		t.Fatal(err)
	}
	open()
	if !slices.Equal(h.settings[42].choices.Categories, []string{"Software"}) {
		t.Fatal("lost signup draft")
	}
	msg.MessageID = h.settings[42].messageID
	if err := tap("signup:Submit"); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow("SELECT status FROM subscription_queue").Scan(&status); err != nil || status != "notify_user" {
		t.Fatal(status, err)
	}

	exec("UPDATE subscription_queue SET status='finished'")
	open()
	msg.MessageID = h.settings[42].messageID
	open()
	selectAction := func(action string) {
		t.Helper()
		if err := tap("settings:" + action); err != nil {
			t.Fatal(err)
		}
	}
	selectAction("Hardware") // stale message
	msg.MessageID = h.settings[42].messageID
	msg.From.ID = 99
	selectAction("Product")
	msg.From.ID = 42
	selectAction("forged")
	selectAction("Software")
	selectAction("Submit")
	if h.settings[42] == nil {
		t.Fatal("saved empty or invalid categories")
	}
	selectAction("Hardware")
	selectAction("only")
	selectAction("new_grad")
	if h.settings[42].choices.MinimumMatch != "Fair match" {
		t.Fatal("expected all scores enabled by default")
	}
	selectAction("Good match")
	selectAction("both")
	if h.settings[42].choices.JobType != "new_grad" {
		t.Fatal("invalid job type accepted")
	}
	exec("ALTER TABLE subscribers ADD CONSTRAINT fail_save CHECK (f1_alert_mode <> 'only')")
	if tap("settings:Submit") == nil || h.settings[42] == nil {
		t.Fatal("lost draft on failed save")
	}
	exec("ALTER TABLE subscribers DROP CONSTRAINT fail_save")
	selectAction("Submit")
	selectAction("Submit")
	if h.settings[42] != nil {
		t.Fatal("saved draft still active")
	}

	open()
	msg.MessageID = h.settings[42].messageID
	selectAction("Quant")
	selectAction("internship")
	selectAction("Strong match")
	selectAction("cancel")
	open()
	p := h.settings[42].choices
	if p.MinimumMatch != "Good match" || !slices.Equal(p.Categories, []string{"Hardware"}) || p.F1Mode != "only" || p.JobType != "new_grad" {
		t.Fatal(p)
	}
	msg.MessageID = h.settings[42].messageID
	h.settings[42].expires = time.Now().Add(-time.Minute)
	selectAction("highlight")
	if h.settings[42].choices.F1Mode != "only" {
		t.Fatal("expired callback accepted")
	}
	if err := db.QueryRow("SELECT status FROM subscription_queue").Scan(&status); err != nil || status != "finished" {
		t.Fatal(status, err)
	}
}
