package web

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/yohanc3/resumemaxxer/internal/config"
	"golang.org/x/oauth2"
)

// Sign test tokens locally so the real verification code runs without provider credentials.
func signedToken(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	token, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestLinkTelegram(t *testing.T) {
	dsn := os.Getenv("WEB_TEST_DSN")
	if dsn == "" {
		t.Skip("set WEB_TEST_DSN to a database migrated through 19")
	}

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	_, err = db.Exec(`
		CREATE TEMP TABLE web_users (LIKE public.web_users INCLUDING ALL);
		CREATE TEMP TABLE subscribers (LIKE public.subscribers INCLUDING ALL);
		SET search_path TO pg_temp;
		INSERT INTO subscribers (id,chat_id,created_at)
		VALUES (gen_random_uuid(),42,now()-interval '1 day'),(gen_random_uuid(),42,now());
	`)
	if err != nil {
		t.Fatal(err)
	}

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keys := &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}
	cfg := config.Config{
		WebOrigin:            "https://app.example",
		ClerkIssuer:          "https://clerk.example",
		TelegramClientID:     "123",
		TelegramClientSecret: "test",
	}

	h := NewHandler(db, cfg)
	h.clerk = oidc.NewVerifier(cfg.ClerkIssuer, keys, &oidc.Config{SkipClientIDCheck: true})
	h.telegram = oidc.NewVerifier(telegramIssuer, keys, &oidc.Config{ClientID: cfg.TelegramClientID})
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	call := func(method, path, token string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		return res
	}

	// Only the signed-in browser should be able to initiate linking.
	if res := call("POST", "/api/telegram/connect", "invalid", nil); res.Code != 401 {
		t.Fatal("accepted invalid session")
	}

	expiry := time.Now().Add(time.Minute).Unix()
	claims := map[string]any{"iss": cfg.ClerkIssuer, "sub": "user_1", "sid": "session_1", "azp": "https://wrong.example", "exp": expiry}
	if res := call("GET", "/api/me", signedToken(t, key, claims), nil); res.Code != 401 {
		t.Fatal("accepted a different origin")
	}
	claims["azp"] = cfg.WebOrigin
	session := signedToken(t, key, claims)
	if res := call("GET", "/api/me", session, nil); res.Body.String() != "{\"connected\":false}\n" {
		t.Fatal(res.Body.String())
	}

	// Simulate Telegram exchanging the authorization code and verifying PKCE.
	var challenge string
	idToken := signedToken(t, key, map[string]any{"iss": telegramIssuer, "aud": "123", "sub": "999", "id": 42, "exp": expiry})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("code") != "valid" || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != challenge {
			t.Error("invalid code exchange")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"access_token": "test", "id_token": idToken})
	}))
	defer server.Close()
	h.oauth.Endpoint.TokenURL = server.URL

	start := call("POST", "/api/telegram/connect", session, nil)
	var redirect struct{ URL string }
	if err := json.Unmarshal(start.Body.Bytes(), &redirect); err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(redirect.URL)
	if err != nil {
		t.Fatal(err)
	}
	challenge = target.Query().Get("code_challenge")
	cookies := start.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected a single linking cookie, got %d", len(cookies))
	}
	cookie := cookies[0]
	if !cookie.HttpOnly || !cookie.Secure || target.Query().Get("code_challenge_method") != "S256" {
		t.Fatal("missing cookie or PKCE protection")
	}

	callback := callbackPath + "?code=valid&state="
	if res := call("GET", callback+"wrong", "", cookie); res.Header().Get("Location") != "/?telegram=expired" {
		t.Fatal("accepted incorrect state")
	}
	if res := call("GET", callback+target.Query().Get("state"), "", cookie); res.Header().Get("Location") != "/" {
		t.Fatal(res.Header())
	}
	if res := call("GET", "/api/me", session, nil); res.Body.String() != "{\"connected\":true}\n" {
		t.Fatal(res.Body.String())
	}

	// Reusing the link must never transfer an existing subscriber.
	if _, err = db.Exec("INSERT INTO web_users (clerk_id) VALUES ('user_2')"); err != nil {
		t.Fatal(err)
	}
	if got := h.linkSubscriber(t.Context(), "user_2", 42); got != "/?telegram=unavailable" {
		t.Fatal("reassigned linked subscriber")
	}
	if got := h.linkSubscriber(t.Context(), "user_2", 77); got != "/?telegram=unavailable" {
		t.Fatal("linked a missing subscriber")
	}

	var newest bool
	err = db.QueryRow("SELECT web_user_id IS NOT NULL FROM subscribers ORDER BY created_at DESC LIMIT 1").Scan(&newest)
	if err != nil || !newest {
		t.Fatalf("wrong subscriber linked: %v", err)
	}
}
