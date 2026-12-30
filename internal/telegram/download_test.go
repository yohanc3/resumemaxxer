package telegram

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/yohanc3/resumemaxxer/internal/config"
	objectstorage "github.com/yohanc3/resumemaxxer/internal/storage/objectStorage"
)

func TestResumeDownload(t *testing.T) {
	db := preferencesDB(t)
	// Simulate one ready alert with a stored PDF, using only temporary tables.
	_, err := db.Exec(`
		CREATE TEMP TABLE job_postings (LIKE public.job_postings INCLUDING ALL);
		CREATE TEMP TABLE resume_generation_queue (LIKE public.resume_generation_queue INCLUDING ALL);
		CREATE TEMP TABLE tailored_resumes (LIKE public.tailored_resumes INCLUDING ALL);
		CREATE TEMP TABLE parsed_resumes (LIKE public.parsed_resumes INCLUDING ALL);

		UPDATE subscribers SET preferences = '{Software}';
		INSERT INTO parsed_resumes (subscriber_id, parsed_resume)
		SELECT id, '{"Header":{"FirstName":"Jane","LastName":"Doe"}}' FROM subscribers;
		INSERT INTO job_postings (id, category, role, details_status)
		VALUES (gen_random_uuid(), 'Software', 'Developer Intern', 'ready');
		INSERT INTO resume_generation_queue (subscriber_id, job_posting_id, company_name, job_posting_url, match_level, status)
		SELECT s.id, j.id, 'Example', 'https://example.org/apply', 'Good match', 'deliver'
		FROM subscribers s CROSS JOIN job_postings j;
		INSERT INTO tailored_resumes (subscriber_id, job_posting_id, object_key_base, filename, status)
		SELECT subscriber_id, job_posting_id, 'stored', 'original', 'archived' FROM resume_generation_queue;
	`)
	if err != nil {
		t.Fatal(err)
	}

	old := config.Cfg.TelegramWebhookURL
	config.Cfg.TelegramWebhookURL = "https://bot.example.org"
	defer func() { config.Cfg.TelegramWebhookURL = old }()

	actions := make(chan tgbotapi.InlineKeyboardMarkup, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bottest/getMe":
		case "/bottest/sendMessage":
			if !strings.HasPrefix(r.FormValue("text"), "<b>Example — Developer Intern</b>") {
				t.Error("missing company and role")
			}
			var keyboard tgbotapi.InlineKeyboardMarkup
			if err := json.Unmarshal([]byte(r.FormValue("reply_markup")), &keyboard); err != nil {
				t.Error(err)
			}
			actions <- keyboard
		default:
			t.Errorf("unexpected Telegram method %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"ok":true,"result":{}}`)
	}))
	defer server.Close()
	bot, err := tgbotapi.NewBotAPIWithAPIEndpoint("test", server.URL+"/bot%s/%s")
	if err != nil {
		t.Fatal(err)
	}

	// Signing is local. Do not follow the redirect or contact R2.
	storage, err := objectstorage.NewR2(t.Context(), "bucket", "key", "secret", "account")
	if err != nil {
		t.Fatal(err)
	}
	h := NewTelegramHandler(db, storage, bot, nil, 1)
	if err := h.handleAlerts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(actions) != 1 {
		t.Fatal("expected one text alert")
	}
	rows := (<-actions).InlineKeyboard
	var token string
	if err := db.QueryRow("SELECT download_token FROM tailored_resumes").Scan(&token); err != nil {
		t.Fatal(err)
	}
	link := *rows[0][0].URL
	if token == "" || link != "https://bot.example.org/download/"+token || *rows[0][1].URL != "https://bot.example.org/overleaf/stored" || *rows[1][0].URL != "https://example.org/apply" {
		t.Fatal("wrong alert links")
	}

	mux := http.NewServeMux()
	h.RegisterEndpoints(mux)
	for range 2 {
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, httptest.NewRequest(http.MethodGet, link, nil))
		target, err := res.Result().Location()
		if err != nil || res.Code != http.StatusFound || target.Path != "/stored.pdf" || res.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("expected a non-cached PDF redirect, got %d: %v", res.Code, err)
		}
		q := target.Query()
		if q.Get("X-Amz-Expires") != "60" || q.Get("X-Amz-Signature") == "" || !strings.Contains(q.Get("response-content-disposition"), "Jane_Doe_Resume.pdf") {
			t.Fatal("wrong download expiry, signature or filename")
		}
	}
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/download/invalid", nil))
	if res.Code != http.StatusNotFound {
		t.Fatal(res.Code)
	}
}
