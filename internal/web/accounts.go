// Package web serves signed-in website users independently of bot signup.
package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gorilla/securecookie"
	"github.com/yohanc3/resumemaxxer/internal/config"
	"golang.org/x/oauth2"
)

type Handler struct {
	db       *sql.DB
	origin   string
	clerk    *oidc.IDTokenVerifier
	telegram *oidc.IDTokenVerifier
	oauth    oauth2.Config
	links    *securecookie.SecureCookie
}

// NewHandler caches each provider's public keys across requests.
func NewHandler(db *sql.DB, cfg config.Config) *Handler {
	ctx := oidc.ClientContext(context.Background(), &http.Client{Timeout: 10 * time.Second})
	clerkKeys := oidc.NewRemoteKeySet(ctx, cfg.ClerkIssuer+"/.well-known/jwks.json")
	telegramKeys := oidc.NewRemoteKeySet(ctx, telegramIssuer+"/.well-known/jwks.json")

	// Clerk session JWTs identify the originating website through azp instead of aud.
	clerk := oidc.NewVerifier(cfg.ClerkIssuer, clerkKeys, &oidc.Config{SkipClientIDCheck: true})
	telegram := oidc.NewVerifier(telegramIssuer, telegramKeys, &oidc.Config{
		ClientID:             cfg.TelegramClientID,
		SupportedSigningAlgs: []string{"RS256", "ES256", "EdDSA"},
	})

	return &Handler{
		db:       db,
		origin:   cfg.WebOrigin,
		clerk:    clerk,
		telegram: telegram,
		oauth:    telegramOAuth(cfg),
		links:    securecookie.New(securecookie.GenerateRandomKey(32), nil).MaxAge(linkLifetime),
	}
}

// RegisterRoutes requires a Clerk session to start linking. Telegram redirects
// the browser back without an Authorization header, so the callback checks state.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/me", h.signedIn(h.account))
	mux.HandleFunc("POST /api/telegram/connect", h.signedIn(h.connectTelegram))

	mux.HandleFunc("GET "+callbackPath, h.telegramCallback)
}

// signedIn gives each handler the verified Clerk user ID.
func (h *Handler) signedIn(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || h.origin == "" {
			http.Error(w, "Sign in required.", http.StatusUnauthorized)
			return
		}

		token, err := h.clerk.Verify(r.Context(), raw)
		if err != nil || token.Subject == "" {
			http.Error(w, "Invalid session.", http.StatusUnauthorized)
			return
		}

		var claims struct {
			Origin  string `json:"azp"`
			Session string `json:"sid"`
			Status  string `json:"sts"`
		}
		if token.Claims(&claims) != nil || claims.Origin != h.origin || claims.Session == "" || claims.Status == "pending" {
			http.Error(w, "Invalid session.", http.StatusUnauthorized)
			return
		}

		next(w, r, token.Subject)
	}
}

// account creates the local identity on first sign-in. Telegram remains optional.
func (h *Handler) account(w http.ResponseWriter, r *http.Request, clerkID string) {
	ctx := r.Context()

	_, err := h.db.ExecContext(ctx, `
		INSERT INTO web_users (clerk_id) VALUES ($1)
		ON CONFLICT (clerk_id) DO NOTHING
	`, clerkID)
	if err != nil {
		http.Error(w, "Could not create account.", http.StatusInternalServerError)
		return
	}

	var connected bool
	err = h.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM subscribers s
			JOIN web_users w ON w.id = s.web_user_id
			WHERE w.clerk_id = $1
		)
	`, clerkID).Scan(&connected)
	if err != nil {
		http.Error(w, "Could not load account.", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"connected": connected})
}
