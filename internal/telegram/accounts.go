package telegram

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"
	"github.com/yohanc3/resumemaxxer/internal/llm"
	objectstorage "github.com/yohanc3/resumemaxxer/internal/storage/objectStorage"
	"golang.org/x/crypto/bcrypt"
)

const sessionCookie = "__Host-rm"

type account struct {
	id, webID         string
	session           []byte
	Username          string
	Connected, Alerts bool
	Status, SignupID  string
	Preferences       preferences
}

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func serverError(w http.ResponseWriter) { http.Error(w, "Could not complete the request.", 500) }

func (t *TelegramHandler) RegisterAccounts(mux *http.ServeMux) {
	api := http.NewServeMux()
	api.HandleFunc("POST /api/register", t.authenticate)
	api.HandleFunc("POST /api/login", t.authenticate)
	api.HandleFunc("GET /api/me", t.authenticated(func(w http.ResponseWriter, r *http.Request, a account) { respond(w, a) }))
	api.HandleFunc("POST /api/logout", t.authenticated(func(w http.ResponseWriter, r *http.Request, a account) {
		if _, err := t.db.ExecContext(r.Context(), "DELETE FROM web_sessions WHERE token_hash=$1", a.session); err != nil {
			serverError(w)
			return
		}
		setCookie(w, "", -1)
		w.WriteHeader(204)
	}))
	api.HandleFunc("POST /api/telegram/start", t.authenticated(t.startLink))
	api.HandleFunc("POST /api/telegram/confirm", t.authenticated(func(w http.ResponseWriter, r *http.Request, a account) {
		var payload struct{ Code string }
		if json.NewDecoder(r.Body).Decode(&payload) != nil {
			http.Error(w, "Enter the code from Telegram.", 400)
			return
		}
		switch err := t.finishLink(r.Context(), a, payload.Code); err {
		case nil:
			w.WriteHeader(204)
		case errCode:
			http.Error(w, "Invalid or expired code.", 400)
		case errConflict:
			http.Error(w, "Already linked or both accounts have data. No changes made.", 409)
		default:
			serverError(w)
		}
	}))
	api.HandleFunc("POST /api/alerts", t.authenticated(t.toggleAlerts))
	api.HandleFunc("POST /api/resume", t.authenticated(t.uploadResume))
	api.HandleFunc("POST /api/preferences", t.authenticated(t.webPreferences))
	guard := http.NewCrossOriginProtection()
	// Bound expensive calls per peer. Do not trust client-supplied forwarding headers.
	var mu sync.Mutex
	var minute int64
	counts := make(map[string]int)
	allow := func(key string, limit int) bool {
		mu.Lock()
		defer mu.Unlock()
		if now := time.Now().Unix() / 60; now != minute {
			clear(counts)
			minute = now
		}
		counts[key]++
		return counts[key] <= limit
	}
	mux.Handle("/api/", guard.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == "POST" && r.Header.Get("X-ResumeMaxxer") != "1" {
			http.Error(w, "Missing request header.", 403)
			return
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		limit := int64(4096)
		if r.URL.Path == "/api/resume" {
			limit = 10 << 20
		}
		if r.Method == http.MethodPost {
			switch r.URL.Path {
			case "/api/login", "/api/register", "/api/telegram/start", "/api/resume":
				if !allow(host+r.URL.Path, 12) {
					http.Error(w, "Try again in a minute.", 429)
					return
				}
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		api.ServeHTTP(w, r)
	})))
}

func setCookie(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: value, Secure: true, HttpOnly: true, Path: "/", SameSite: http.SameSiteLaxMode, MaxAge: age})
}

var usernamePattern = regexp.MustCompile("^[a-z0-9_]{3,32}$")

func (t *TelegramHandler) authenticate(w http.ResponseWriter, r *http.Request) {
	var input struct{ Username, Password string }
	if json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&input) != nil {
		http.Error(w, "Invalid credentials.", 400)
		return
	}
	name := strings.ToLower(strings.TrimSpace(input.Username))
	pass := []byte(input.Password)
	if !usernamePattern.MatchString(name) || len(pass) < 12 || len(pass) > 72 {
		http.Error(w, "Use 3–32 letters, digits or underscores and a password of 12–72 bytes.", 400)
		return
	}
	ctx := r.Context()
	var webID string
	var hash []byte
	register := r.URL.Path == "/api/register"
	if register {
		var err error
		hash, err = bcrypt.GenerateFromPassword(pass, 12)
		if err != nil {
			serverError(w)
			return
		}
	} else {
		err := t.db.QueryRowContext(ctx, "SELECT id,password_hash FROM web_accounts WHERE username=$1", name).Scan(&webID, &hash)
		if err != nil || bcrypt.CompareHashAndPassword(hash, pass) != nil {
			http.Error(w, "Invalid credentials.", 401)
			return
		}
	}
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w)
		return
	}
	defer tx.Rollback()
	if register {
		err = tx.QueryRowContext(ctx, `INSERT INTO web_accounts(username,password_hash) VALUES($1,$2)
		  ON CONFLICT DO NOTHING RETURNING id`, name, string(hash)).Scan(&webID)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Username unavailable.", 409)
			return
		}
		if err != nil {
			serverError(w)
			return
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO subscribers(id,web_id,is_telegram_enabled) VALUES(gen_random_uuid(),$1,false)", webID)
		if err != nil {
			serverError(w)
			return
		}
	}
	token := rand.Text()
	_, err = tx.ExecContext(ctx, `INSERT INTO web_sessions(token_hash,web_id,expires_at) VALUES($1,$2,now()+interval '7 days')`, digest(token), webID)
	if err != nil || tx.Commit() != nil {
		serverError(w)
		return
	}
	setCookie(w, token, int(7*24*time.Hour/time.Second))
	w.WriteHeader(204)
}

func (t *TelegramHandler) authenticated(next func(http.ResponseWriter, *http.Request, account)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			http.Error(w, "Sign in required.", 401)
			return
		}
		a := account{session: digest(c.Value)}
		p := &a.Preferences
		err = t.db.QueryRowContext(r.Context(), `SELECT s.id,s.web_id,w.username,s.chat_id IS NOT NULL,s.is_telegram_enabled,
		  CASE WHEN q.failures>=3 THEN 'failed' ELSE COALESCE(q.status,'new') END,COALESCE(q.id::text,''),s.preferences,s.job_type_preference,s.f1_alert_mode,s.minimum_match
		  FROM web_sessions x JOIN web_accounts w ON x.web_id=w.id JOIN subscribers s ON s.web_id=w.id
		  LEFT JOIN subscription_queue q ON q.subscriber_id=s.id
		  WHERE x.token_hash=$1 AND x.expires_at>now()`, a.session).Scan(&a.id, &a.webID, &a.Username, &a.Connected, &a.Alerts,
			&a.Status, &a.SignupID, pq.Array(&p.Categories), &p.JobType, &p.F1Mode, &p.MinimumMatch)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Sign in required.", 401)
			return
		}
		if err != nil {
			serverError(w)
			return
		}
		next(w, r, a)
	}
}

func (t *TelegramHandler) toggleAlerts(w http.ResponseWriter, r *http.Request, a account) {
	var input struct{ Enabled bool }
	if !a.Connected || json.NewDecoder(r.Body).Decode(&input) != nil {
		http.Error(w, "Connect Telegram first.", 400)
		return
	}
	tx, err := t.db.BeginTx(r.Context(), nil)
	if err != nil {
		serverError(w)
		return
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(r.Context(), "UPDATE subscribers SET is_telegram_enabled=$1 WHERE id=$2", input.Enabled, a.id)
	if err == nil && !input.Enabled {
		_, err = tx.ExecContext(r.Context(), "UPDATE resume_generation_queue SET status='done' WHERE subscriber_id=$1 AND status='deliver'", a.id)
	}
	if err != nil || tx.Commit() != nil {
		serverError(w)
		return
	}
	w.WriteHeader(204)
}

func (t *TelegramHandler) uploadResume(w http.ResponseWriter, r *http.Request, a account) {
	pdf, err := io.ReadAll(r.Body)
	if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		http.Error(w, "Choose a PDF up to 10 MB.", 400)
		return
	}
	ctx := r.Context()
	name, key := objectstorage.CreateFileMetadata(a.id)
	if _, err = t.objectStorage.Put(ctx, pdf, key, "application/pdf"); err != nil {
		serverError(w)
		return
	}
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w)
		return
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, "SELECT id FROM subscribers WHERE id=$1 AND web_id=$2 FOR UPDATE", a.id, a.webID).Scan(&id)
	if err != nil {
		serverError(w)
		return
	}
	if err = restartSignup(ctx, tx, id, ""); err != nil {
		serverError(w)
		return
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO resumes(subscriber_id,filename,object_key,status) VALUES($1,$2,$3,'archived')", id, name, key)
	if err != nil || tx.Commit() != nil {
		serverError(w)
		return
	}
	w.WriteHeader(202)
}

func (t *TelegramHandler) webPreferences(w http.ResponseWriter, r *http.Request, a account) {
	var input struct {
		SignupID string
		preferences
	}
	if json.NewDecoder(r.Body).Decode(&input) != nil || input.SignupID == "" || input.SignupID != a.SignupID ||
		input.validationError() != "" || !slices.Contains(llm.MatchLevels, input.MinimumMatch) ||
		!slices.Contains([]string{"all", "highlight", "only"}, input.F1Mode) {
		http.Error(w, "Check your selections and refresh if signup restarted.", 400)
		return
	}
	for _, c := range input.Categories {
		if !slices.Contains(categories, c) {
			http.Error(w, "Invalid category.", 400)
			return
		}
	}
	ctx := r.Context()
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w)
		return
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `SELECT s.id FROM subscribers s JOIN subscription_queue q ON q.subscriber_id=s.id
		WHERE s.id=$1 AND q.id=$2 AND q.status IN ('awaiting_preferences','finished') FOR UPDATE OF s,q`, a.id, input.SignupID).Scan(&id)
	if err != nil {
		http.Error(w, "Refresh signup and try again.", 409)
		return
	}
	if err = saveSignupPreferences(ctx, tx, id, input.preferences); err != nil {
		serverError(w)
		return
	}
	_, err = tx.ExecContext(ctx, "UPDATE subscribers SET minimum_match=$1 WHERE id=$2", input.MinimumMatch, id)
	if err != nil || tx.Commit() != nil {
		serverError(w)
		return
	}
	w.WriteHeader(204)
}
