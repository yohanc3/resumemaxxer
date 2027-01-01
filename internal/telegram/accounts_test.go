package telegram

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	objectstorage "github.com/yohanc3/resumemaxxer/internal/storage/objectStorage"
)

func accountDB(t *testing.T) *sql.DB {
	db := preferencesDB(t)
	for _, name := range []string{"web_accounts", "web_sessions", "telegram_links", "resumes", "parsed_resumes", "resume_generation_queue"} {
		if _, err := db.Exec("CREATE TEMP TABLE " + name + " (LIKE public." + name + " INCLUDING ALL)"); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestRestartSignup(t *testing.T) {
	db := accountDB(t)
	ctx := t.Context()
	h := NewTelegramHandler(db, nil, nil, nil, 1)
	var old SignupQueueJob
	if err := db.QueryRow("SELECT id,subscriber_id,status FROM subscription_queue").Scan(&old.id, &old.subscriberID, &old.status); err != nil {
		t.Fatal(err)
	}
	_, err := db.Exec(`
		UPDATE subscribers SET preferences='{Hardware}',minimum_match='Strong match';
		INSERT INTO parsed_resumes(subscriber_id,parsed_resume,screening_profile) SELECT id,'{}','old' FROM subscribers;
		INSERT INTO resumes(subscriber_id,object_key,filename) SELECT id,'old','old.pdf' FROM subscribers;
		INSERT INTO resume_generation_queue(subscriber_id,job_posting_id,company_name,job_posting_url,status)
		SELECT id,gen_random_uuid(),'company','url',status FROM subscribers CROSS JOIN (VALUES('deliver'),('create_tailored_resume'),('done')) jobs(status)`)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.restartTelegram(ctx, 42, 42, "new"); err != nil {
		t.Fatal(err)
	}
	jobs, err := h.getSignupQueueJobs(ctx)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, len(jobs))
	}
	first := jobs[0]
	if first.id == old.id || first.subscriberID != old.subscriberID || first.telegramDocumentURL != "new" {
		t.Fatal("wrong replacement")
	}
	if err = h.restartTelegram(ctx, 42, 42, "last"); err != nil {
		t.Fatal(err)
	}
	if err = h.advanceSignup(ctx, first, nil, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("superseded archive", err)
	}
	var ok bool
	err = db.QueryRow(`SELECT count(*)=1 AND bool_and(q.status='archive' AND q.telegram_document_url='last'
		AND s.minimum_match='Low match' AND cardinality(s.preferences)=0 AND p.parsed_resume IS NULL AND p.screening_profile IS NULL)
		AND (SELECT count(*) FROM resume_generation_queue WHERE status='skipped')=2
		AND NOT EXISTS(SELECT FROM resumes)
		FROM subscribers s JOIN subscription_queue q ON q.subscriber_id=s.id JOIN parsed_resumes p ON p.subscriber_id=s.id`).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("restart did not reset subscriber", err)
	}
	if _, err = db.Exec("UPDATE subscription_queue SET status='awaiting_preferences'"); err != nil {
		t.Fatal(err)
	}
	if _, err = h.updateSignupPreferences(ctx, old.id, 42, "Software"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("stale keyboard", err)
	}
}

type testUpload struct{ objectstorage.ObjectStorage }

func (testUpload) Put(context.Context, []byte, string, string) (string, error) { return "stored", nil }

func TestWebAccounts(t *testing.T) {
	for _, scenario := range []string{"telegram first", "web first", "two resumes", "expired", "attempt limit"} {
		t.Run(scenario, func(t *testing.T) {
			db := accountDB(t)
			codes := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/bottest/sendMessage" {
					codes <- strings.TrimSuffix(strings.Fields(r.FormValue("text"))[5], ".")
				}
				fmt.Fprint(w, `{"ok":true,"result":{"username":"ResumeMaxxerBot"}}`)
			}))
			defer server.Close()
			bot, err := tgbotapi.NewBotAPIWithAPIEndpoint("test", server.URL+"/bot%s/%s")
			if err != nil {
				t.Fatal(err)
			}
			h := NewTelegramHandler(db, testUpload{}, bot, nil, 1)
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
			me := func() account {
				var a account
				if err := json.Unmarshal([]byte(call("me", "", 200)), &a); err != nil {
					t.Fatal(err)
				}
				return a
			}
			if a := me(); a.Connected || a.Alerts || a.Status != "new" {
				t.Fatal(a)
			}
			chat := int64(42)
			if scenario == "web first" || scenario == "two resumes" {
				call("resume", "%PDF-example", 202)
				a := me()
				if a.Status != "parse_resume_text" {
					t.Fatal(a)
				}
				if _, err = db.Exec("UPDATE subscription_queue SET status='awaiting_preferences' WHERE id=$1", a.SignupID); err != nil {
					t.Fatal(err)
				}
				call("preferences", fmt.Sprintf(`{"SignupID":"%s","Categories":["Software"],"F1Mode":"all","JobType":"new_grad","MinimumMatch":"Good match"}`, a.SignupID), 204)
				if me().Preferences.MinimumMatch != "Good match" {
					t.Fatal("preferences not saved")
				}
				if scenario == "web first" {
					chat = 77
				}
			}
			var link struct{ URL string }
			if err = json.Unmarshal([]byte(call("telegram/start", "", 200)), &link); err != nil {
				t.Fatal(err)
			}
			text := "/start " + strings.Split(link.URL, "?start=")[1]
			msg := &tgbotapi.Message{Text: text, Entities: []tgbotapi.MessageEntity{{Type: "bot_command", Length: 6}}, Chat: &tgbotapi.Chat{ID: chat, Type: "private"}, From: &tgbotapi.User{ID: chat}}
			if err = h.enqueueSignup(t.Context(), tgbotapi.Update{Message: msg}); err != nil {
				t.Fatal(err)
			}
			payload := fmt.Sprintf(`{"Code":"%s"}`, <-codes)
			switch scenario {
			case "two resumes":
				call("telegram/confirm", payload, 409)
				if me().Connected {
					t.Fatal("merged profiles")
				}
				return
			case "expired":
				if _, err = db.Exec("UPDATE telegram_links SET expires_at=now()"); err != nil {
					t.Fatal(err)
				}
				call("telegram/confirm", payload, 400)
				return
			case "attempt limit":
				for range 5 {
					call("telegram/confirm", `{"Code":"wrong"}`, 400)
				}
				call("telegram/confirm", payload, 400)
				return
			}
			call("telegram/confirm", payload, 204)
			call("telegram/confirm", payload, 400)
			if a := me(); !a.Connected || !a.Alerts || a.Status == "new" {
				t.Fatal(a)
			}
			call("alerts", `{"Enabled":false}`, 204)
			call("logout", "", 204)
			call("me", "", 401)
			call("login", creds, 204)
			if me().Alerts {
				t.Fatal("alerts re-enabled")
			}
		})
	}
}

func TestReplacementDuringParse(t *testing.T) {
	db := accountDB(t)
	ctx := t.Context()
	h := NewTelegramHandler(db, nil, nil, nil, 1)
	upload := func(url string) *SignupQueueJob {
		t.Helper()
		if err := h.restartTelegram(ctx, 73, 73, url); err != nil {
			t.Fatal(err)
		}
		jobs, err := h.getSignupQueueJobs(ctx)
		if err != nil || len(jobs) != 1 {
			t.Fatal(err, len(jobs))
		}
		job := jobs[0]
		job.objectKey = url
		job.filename = "resume.pdf"
		if err := h.advanceSignup(ctx, job, nil, ""); err != nil {
			t.Fatal(err)
		}
		return job
	}
	first := upload("first")
	second := upload("second")
	if first.subscriberID != second.subscriberID {
		t.Fatal("subscriber changed")
	}
	if err := h.advanceSignup(ctx, first, []byte("{}"), "old"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("late parse was accepted", err)
	}
	if err := h.advanceSignup(ctx, second, []byte("{}"), "current"); err != nil {
		t.Fatal(err)
	}
	var valid bool
	err := db.QueryRow(`SELECT r.object_key='second' AND p.screening_profile='current' AND q.status='send_preferences_request'
 FROM resumes r JOIN parsed_resumes p USING(subscriber_id) JOIN subscription_queue q USING(subscriber_id)
 WHERE q.id=$1`, second.id).Scan(&valid)
	if err != nil || !valid {
		t.Fatal("wrong resume", err)
	}
}
