package telegram

import (
	"database/sql"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestF1Highlights(t *testing.T) {
	for _, tc := range []struct {
		mode, acceptance string
		star             bool
	}{
		{"all", "accepted", false},
		{"all", "excluded", false},
		{"all", "unknown", false},
		{"highlight", "accepted", true},
		{"highlight", "excluded", false},
		{"highlight", "unknown", false},
		{"only", "accepted", true},
		{"only", "excluded", false},
		{"only", "unknown", false},
	} {
		t.Run(tc.mode+"/"+tc.acceptance, func(t *testing.T) {
			a := Alert{F1Mode: tc.mode, F1Acceptance: tc.acceptance}
			if strings.Contains(a.caption(), "⭐") != tc.star {
				t.Error("unexpected highlight")
			}
		})
	}
}

func TestPreferencesKeyboard(t *testing.T) {
	p := preferences{F1Mode: "all"}
	for _, action := range []string{"Hardware", "Software", "Hardware", "highlight", "only"} {
		p.selectOption(action)
	}
	if !slices.Equal(p.Categories, []string{"Software"}) || p.F1Mode != "only" {
		t.Fatal(p)
	}
	if p.selectOption("only") || p.selectOption("invalid") {
		t.Fatal("duplicate or invalid mode changed preferences")
	}
	for _, prefix := range []string{"subscriber", "signup", "settings"} {
		var actions []string
		for _, row := range p.keyboard(prefix).InlineKeyboard {
			if len(row) == 0 || len(row) > 2 {
				t.Fatalf("unexpected row width %d", len(row))
			}
			for _, b := range row {
				data := *b.CallbackData
				if key, ok := strings.CutPrefix(data, "help:"); ok {
					if len(row) != 1 || sectionHelp[key] == "" {
						t.Fatal("invalid heading", data)
					}
				} else if !strings.HasPrefix(data, prefix+":") {
					t.Fatal("wrong callback", data)
				}
				actions = append(actions, strings.TrimPrefix(data, prefix+":"))
				if data == prefix+":only" && b.Text != "✅ F-1 only" {
					t.Fatal(b.Text)
				}
			}
		}
		want := []string{"help:categories", "Software", "AI/ML/Data", "Product", "Hardware", "Quant", "help:type", "internship", "new_grad", "help:f1", "all", "highlight", "only"}
		if prefix == "settings" {
			want = append(want, "help:match", "Low match", "Fair match", "Good match", "Strong match", "Submit", "cancel")
		} else {
			want = append(want, "Submit")
		}
		if !slices.Equal(actions, want) {
			t.Fatal(prefix, actions)
		}
	}
}

func preferencesDB(t *testing.T) *sql.DB {
	dsn := os.Getenv("TELEGRAM_TEST_DSN")
	if dsn == "" {
		t.Skip("set TELEGRAM_TEST_DSN to a migrated test database")
	}

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)

	// Temporary tables stay on this connection for the entire signup.
	_, err = db.Exec(`
		CREATE TEMP TABLE subscribers (LIKE public.subscribers INCLUDING ALL);
		CREATE TEMP TABLE subscription_queue (LIKE public.subscription_queue INCLUDING ALL);
		SET search_path TO pg_temp;
		INSERT INTO subscribers (id,chat_id) VALUES (gen_random_uuid(),42);
		INSERT INTO subscription_queue (subscriber_id,status,telegram_document_url)
		SELECT id,'awaiting_preferences','test.pdf' FROM subscribers;
	`)
	if err != nil {
		t.Fatal(err)
	}

	return db
}

func TestSignupPreferences(t *testing.T) {
	db := preferencesDB(t)
	var id string
	if err := db.QueryRow("SELECT id FROM subscription_queue").Scan(&id); err != nil {
		t.Fatal(err)
	}

	bot := TelegramHandler{db: db}
	if _, err := bot.updateSignupPreferences(t.Context(), id, 99, "Software"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("accepted another chat")
	}

	tap := func(action string) {
		t.Helper()
		if _, err := bot.updateSignupPreferences(t.Context(), id, 42, action); err != nil {
			t.Fatal(err)
		}
	}

	tap("Submit")
	tap("Software")
	tap("only")
	tap("new_grad")

	var unchanged bool
	err := db.QueryRow("SELECT cardinality(preferences)=0 AND f1_alert_mode='all' FROM subscribers").Scan(&unchanged)
	if err != nil || !unchanged {
		t.Fatalf("published unfinished choices: %v", err)
	}

	tap("Submit")

	var saved bool
	err = db.QueryRow(`
		SELECT preferences[1]='Software' AND f1_alert_mode='only'
		   AND job_type_preference='new_grad' AND status='notify_user' AND preferences_draft IS NULL
		FROM subscribers s JOIN subscription_queue q ON q.subscriber_id=s.id
	`).Scan(&saved)
	if err != nil || !saved {
		t.Fatalf("signup not saved: %v", err)
	}

	if _, err := bot.updateSignupPreferences(t.Context(), id, 42, "Submit"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("accepted duplicate submit")
	}
}
