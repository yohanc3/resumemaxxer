package telegram

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const sessionCookie = "__Host-rm"

var usernamePattern = regexp.MustCompile("^[a-z0-9_]{3,32}$")

func (t *TelegramHandler) RegisterAccounts(mux *http.ServeMux) {
	t.linkCodes = new(sync.Map)
	api := http.NewServeMux()
	// Bound bcrypt work on this small, single-instance service.
	var mu sync.Mutex
	var minute int64
	var attempts int
	authenticate := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if now := time.Now().Unix() / 60; minute != now {
			minute, attempts = now, 0
		}
		attempts++
		limited := attempts > 20
		mu.Unlock()
		if limited {
			http.Error(w, "Try again in a minute.", 429)
			return
		}
		t.authenticate(w, r)
	}
	api.HandleFunc("POST /api/register", authenticate)
	api.HandleFunc("POST /api/login", authenticate)
	api.HandleFunc("GET /api/me", t.account)
	api.HandleFunc("POST /api/logout", t.account)
	api.HandleFunc("POST /api/telegram/confirm", t.account)

	mux.Handle("/api/", http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == "POST" && r.Header.Get("X-ResumeMaxxer") != "1" {
			http.Error(w, "Missing request header.", 403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		api.ServeHTTP(w, r)
	})))
}

func sessionHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func setCookie(w http.ResponseWriter, token string, age int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, MaxAge: age, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func serverError(w http.ResponseWriter) { http.Error(w, "Could not complete the request.", 500) }

func (t *TelegramHandler) authenticate(w http.ResponseWriter, r *http.Request) {
	var input struct{ Username, Password string }
	if json.NewDecoder(r.Body).Decode(&input) != nil {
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
	token := rand.Text()
	var err error
	if r.URL.Path == "/api/register" {
		hash, hashErr := bcrypt.GenerateFromPassword(pass, 12)
		if hashErr != nil {
			serverError(w)
			return
		}
		var id string
		err = t.db.QueryRowContext(ctx, `
			INSERT INTO web_users (username, password_hash, session_hash, session_expires_at)
			VALUES ($1, $2, $3, now() + interval '7 days')
			ON CONFLICT (username) DO NOTHING RETURNING id`, name, string(hash), sessionHash(token)).Scan(&id)
		if err == sql.ErrNoRows {
			http.Error(w, "Username unavailable.", 409)
			return
		}
	} else {
		var hash []byte
		err = t.db.QueryRowContext(ctx, "SELECT password_hash FROM web_users WHERE username=$1", name).Scan(&hash)
		if err != nil && err != sql.ErrNoRows {
			serverError(w)
			return
		}
		if err == sql.ErrNoRows || bcrypt.CompareHashAndPassword(hash, pass) != nil {
			http.Error(w, "Invalid credentials.", 401)
			return
		}
		_, err = t.db.ExecContext(ctx, `
			UPDATE web_users SET session_hash = $1, session_expires_at = now() + interval '7 days'
			WHERE username = $2`, sessionHash(token), name)
	}
	if err != nil {
		serverError(w)
		return
	}
	setCookie(w, token, 7*24*3600)
	w.WriteHeader(204)
}

func (t *TelegramHandler) account(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		http.Error(w, "Sign in required.", 401)
		return
	}
	var id, username string
	var connected bool
	hash := sessionHash(cookie.Value)
	err = t.db.QueryRowContext(r.Context(), `
		SELECT w.id, w.username, s.id IS NOT NULL
		FROM web_users w LEFT JOIN subscribers s ON s.web_user_id = w.id
		WHERE w.session_hash = $1 AND w.session_expires_at > now()`, hash).Scan(&id, &username, &connected)
	if err == sql.ErrNoRows {
		http.Error(w, "Sign in required.", 401)
		return
	}
	if err != nil {
		serverError(w)
		return
	}

	switch r.URL.Path {
	case "/api/me":
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"Username": username, "Connected": connected, "Bot": t.bot.Self.UserName})
	case "/api/logout":
		_, err = t.db.ExecContext(r.Context(), "UPDATE web_users SET session_hash=NULL,session_expires_at=NULL WHERE session_hash=$1", hash)
		if err != nil {
			serverError(w)
			return
		}
		setCookie(w, "", -1)
		w.WriteHeader(204)
	case "/api/telegram/confirm":
		t.connectTelegram(w, r, id)
	}
}
