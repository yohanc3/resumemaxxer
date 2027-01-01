package web

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/lib/pq"
	"github.com/yohanc3/resumemaxxer/internal/config"
	"golang.org/x/oauth2"
)

const (
	telegramIssuer = "https://oauth.telegram.org"
	callbackPath   = "/api/telegram/callback"
	linkCookie     = "rm_telegram_link"
	linkLifetime   = 300 // seconds
)

// Only the browser initiating the link receives this signed, short-lived cookie.
type pendingLink struct {
	ClerkID  string
	State    string
	Verifier string
}

func telegramOAuth(cfg config.Config) oauth2.Config {
	return oauth2.Config{
		ClientID:     cfg.TelegramClientID,
		ClientSecret: cfg.TelegramClientSecret,
		RedirectURL:  cfg.WebOrigin + callbackPath,
		Scopes:       []string{"openid", "profile"},
		Endpoint: oauth2.Endpoint{
			AuthURL:   telegramIssuer + "/auth",
			TokenURL:  telegramIssuer + "/token",
			AuthStyle: oauth2.AuthStyleInHeader,
		},
	}
}

// connectTelegram starts authorization without exposing the PKCE verifier to JavaScript.
func (h *Handler) connectTelegram(w http.ResponseWriter, r *http.Request, clerkID string) {
	if h.oauth.ClientID == "" || h.oauth.ClientSecret == "" {
		http.Error(w, "Telegram linking is awaiting BotFather setup.", http.StatusServiceUnavailable)
		return
	}

	link := pendingLink{ClerkID: clerkID, State: rand.Text(), Verifier: oauth2.GenerateVerifier()}
	value, err := h.links.Encode(linkCookie, link)
	if err != nil {
		http.Error(w, "Could not start Telegram login.", http.StatusInternalServerError)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name: linkCookie, Value: value, Path: callbackPath, MaxAge: linkLifetime,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})

	url := h.oauth.AuthCodeURL(link.State, oauth2.S256ChallengeOption(link.Verifier))
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"url": url})
}

// telegramCallback matches the browser to the original request before exchanging the code.
func (h *Handler) telegramCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")

	var link pendingLink
	cookie, err := r.Cookie(linkCookie)
	query := r.URL.Query()
	if err != nil || h.links.Decode(linkCookie, cookie.Value, &link) != nil || query.Get("state") != link.State {
		http.Redirect(w, r, "/?telegram=expired", http.StatusSeeOther)
		return
	}

	http.SetCookie(w, &http.Cookie{Name: linkCookie, Path: callbackPath, Secure: true, HttpOnly: true, MaxAge: -1})
	if query.Get("code") == "" {
		http.Redirect(w, r, "/?telegram=cancelled", http.StatusSeeOther)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	chatID, err := h.telegramID(ctx, query.Get("code"), link.Verifier)
	if err != nil {
		http.Redirect(w, r, "/?telegram=invalid", http.StatusSeeOther)
		return
	}

	result := h.linkSubscriber(ctx, link.ClerkID, chatID)
	http.Redirect(w, r, result, http.StatusSeeOther)
}

// linkSubscriber attaches the latest private signup. A new bot upload still
// creates its own subscriber and leaves any existing web link in place.
func (h *Handler) linkSubscriber(ctx context.Context, clerkID string, chatID int64) string {
	var id string
	err := h.db.QueryRowContext(ctx, `
		UPDATE subscribers AS s SET web_user_id = w.id
		FROM web_users AS w
		WHERE w.clerk_id = $1 AND s.web_user_id IS NULL
		  AND s.id = (
			SELECT id FROM subscribers WHERE chat_id = $2
			ORDER BY created_at DESC, id DESC LIMIT 1
		  )
		RETURNING s.id
	`, clerkID, chatID).Scan(&id)

	var conflict *pq.Error
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "/?telegram=unavailable"
	case errors.As(err, &conflict) && conflict.Code == "23505":
		return "/?telegram=conflict"
	case err != nil:
		return "/?telegram=failed"
	default:
		return "/"
	}
}

// telegramID verifies the signed ID token. Telegram's numeric profile id
// matches a private bot chat. Its OIDC subject is a different identifier.
func (h *Handler) telegramID(ctx context.Context, code, verifier string) (int64, error) {
	response, err := h.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return 0, err
	}

	raw, _ := response.Extra("id_token").(string)
	token, err := h.telegram.Verify(ctx, raw)
	if err != nil {
		return 0, err
	}

	var profile struct {
		ID int64 `json:"id"`
	}
	if token.Claims(&profile) != nil || profile.ID <= 0 {
		return 0, errors.New("missing Telegram profile id")
	}
	return profile.ID, nil
}
