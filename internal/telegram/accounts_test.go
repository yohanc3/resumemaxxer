package telegram

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestWebAccounts(t *testing.T) {
	db := preferencesDB(t)
	_, err := db.Exec(`
		CREATE TEMP TABLE web_users (LIKE public.web_users INCLUDING ALL);
		INSERT INTO subscribers(id,chat_id,created_at) VALUES(gen_random_uuid(),42,now()-interval '1 day')`)
	if err != nil {
		t.Fatal(err)
	}

	codes := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bottest/sendMessage" {
			codes <- r.FormValue("text")
		}
		fmt.Fprint(w, `{"ok":true,"result":{"username":"ResumeMaxxerBot"}}`)
	}))
	defer server.Close()
	bot, err := tgbotapi.NewBotAPIWithAPIEndpoint("test", server.URL+"/bot%s/%s")
	if err != nil {
		t.Fatal(err)
	}
	h := NewTelegramHandler(db, nil, bot, nil, 1)
	mux := http.NewServeMux()
	h.RegisterAccounts(mux)
	var cookie *http.Cookie
	call := func(path, body string, want int) string {
		t.Helper()
		method := "POST"
		if path == "me" {
			method = "GET"
		}
		req := httptest.NewRequest(method, "https://example.com/api/"+path, strings.NewReader(body))
		req.Header.Set("X-ResumeMaxxer", "1")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s returned %d %s", path, res.Code, res.Body.String())
		}
		if cookies := res.Result().Cookies(); len(cookies) > 0 {
			cookie = cookies[0]
		}
		return res.Body.String()
	}
	call("me", "", 401)
	creds := `{"Username":"reviewer","Password":"test-only-password"}`
	call("register", creds, 204)

	if !strings.Contains(call("me", "", 200), `"Connected":false`) {
		t.Fatal("new account was already linked")
	}

	requestCode := func(chat int64) string {
		t.Helper()
		msg := &tgbotapi.Message{Chat: &tgbotapi.Chat{ID: chat, Type: "private"}, From: &tgbotapi.User{ID: chat}}
		if err := h.sendLinkCode(t.Context(), msg); err != nil {
			t.Fatal(err)
		}
		return <-codes
	}
	if !strings.Contains(requestCode(77), "Send your resume") {
		t.Fatal("expected normal bot signup for a new chat")
	}
	_, after, ok := strings.Cut(requestCode(42), "code is ")
	if !ok {
		t.Fatal("bot did not send a code")
	}
	code, _, _ := strings.Cut(after, ".")
	payload := fmt.Sprintf(`{"Code":"%s"}`, code)
	h.linkCodes.Store("EXPIRED", linkCode{expires: time.Now().Add(-time.Minute)})
	call("telegram/confirm", `{"Code":"EXPIRED"}`, 400)
	call("telegram/confirm", payload, 204)
	call("telegram/confirm", payload, 400)

	call("logout", "", 204)
	call("me", "", 401)
	call("login", creds, 204)
	if !strings.Contains(call("me", "", 200), `"Connected":true`) {
		t.Fatal("link lost after login")
	}

	var subscribers, linked, unchanged int
	err = db.QueryRow(`
		SELECT count(*),count(s.web_user_id),
		count(*) FILTER (WHERE w.username='reviewer' AND q.status='awaiting_preferences')
		FROM subscribers s LEFT JOIN web_users w ON s.web_user_id=w.id
		LEFT JOIN subscription_queue q ON q.subscriber_id=s.id`).Scan(&subscribers, &linked, &unchanged)
	if err != nil || subscribers != 2 || linked != 1 || unchanged != 1 {
		t.Fatalf("subscribers=%d linked=%d unchanged=%d: %v", subscribers, linked, unchanged, err)
	}
}
