# 06. Google sign-in and Telegram linking

[Migration 19](../../cmd/dbsetup/migration_files/000019_unified_users.up.sql) adds `web_users` and one optional reference on `subscribers`. No existing rows move. This replaces the earlier, unmerged password version of 19. If you applied that draft locally, use a fresh development database or migrate its accounts separately.

## Review order

1. [Account.tsx](../../web/src/Account.tsx) opens Clerk’s Google sign-in and sends a session token with each API request.
2. [accounts.go](../../internal/web/accounts.go) verifies the token against the configured issuer and website origin. The first visit creates a web user keyed by Clerk ID.
3. [telegram.go](../../internal/web/telegram.go) starts Telegram OIDC with PKCE. A five-minute signed cookie ties the callback to the browser and Clerk user. Restarting the process expires pending links.
4. The callback verifies Telegram’s ID token and matches the numeric profile ID to the newest private subscriber. Missing subscribers must sign up in the bot first. Existing links stay put, including after a later resume upload.

## Configuration

- In [Clerk](https://dashboard.clerk.com/), enable Google. Put the publishable key in `web/.env.local` as `VITE_CLERK_PUBLISHABLE_KEY`. Set `CLERK_ISSUER` in the root `.env` to the corresponding Frontend API URL. Production needs [Google OAuth credentials](https://clerk.com/docs/guides/configure/auth-strategies/social-connections/google).
- Set `WEB_ORIGIN` to the exact web origin without a trailing slash. Vite uses `http://localhost:5173` and proxies `/api` to port 8443. In production, serve the app and API under the same HTTPS origin.
- In [BotFather](https://core.telegram.org/bots/telegram-login), open the bot’s Login Widget settings. Register the exact URL `<WEB_ORIGIN>/api/telegram/callback`. Set `TELEGRAM_OIDC_CLIENT_ID` and `TELEGRAM_OIDC_CLIENT_SECRET` in the root `.env`. Keep the secret server-side. The existing bot token is separate.
- Restart the Telegram service after changing its environment. The web routes are always registered. Only linking requires BotFather credentials.

Run `go test ./internal/web` with `WEB_TEST_DSN` pointing to a migrated test database. Tests use temporary tables, locally signed tokens and a simulated Telegram exchange.
