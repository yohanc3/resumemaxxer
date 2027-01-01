# 06. Link a web login to a Telegram subscriber

[Migration 19](../../cmd/dbsetup/migration_files/000019_unified_users.up.sql) adds `web_users` and one nullable, unique foreign key, `subscribers.web_user_id`. Existing rows stay as they are.

1. [Web sign-in](../../internal/telegram/accounts.go) creates only a web user. A new login replaces the previous seven-day session.
2. [The account dialog](../../web/src/Account.tsx) opens the private bot with `/start link`. The bot uses the latest subscriber for that chat. If none exists, it asks the user to start normal Telegram signup.
3. [Link confirmation](../../internal/telegram/link.go) consumes a single-use code and sets `web_user_id` on that subscriber. Codes expire after five minutes or a bot restart. The bot and API run in the same process.

Signup, preferences, jobs and alerts stay unchanged. Uploading another resume still creates a separate subscriber. The existing link stays on the original row.

Enable `WEB_ACCOUNTS_ENABLED=true` on the Telegram service and `VITE_WEB_ACCOUNTS=true` in the web build. Use same-origin HTTPS outside local development. The job feed still shows examples.

Run `go test ./internal/telegram -run TestWebAccounts` with `TELEGRAM_TEST_DSN` pointing to a migrated test database.
