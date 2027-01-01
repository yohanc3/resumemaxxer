# Reviewing unified users

**Follow one chat through two uploads.** The subscriber ID stays the same. The signup queue ID changes. Every delayed action needs to prove it still belongs to the current signup or an active generation job.

### 1. Who owns the data?

Previously every PDF created a subscriber. Settings picked the newest signup for that chat. Jobs, parsed resumes and PDFs used the subscriber UUID.

[Migration 19](../../cmd/dbsetup/migration_files/000019_unified_users.up.sql) keeps that UUID. The newest row per positive chat wins, even if unfinished. Older and nonprivate rows move to `legacy_chat_id` and pending work is skipped. Web-only users start with a null chat and alerts off. Web accounts, sessions and link challenges are separate tables. [Rollback](../../cmd/dbsetup/migration_files/000019_unified_users.down.sql) refuses web data and cannot restore overwritten resumes.

### 2. What happens on upload?

The bot used to enqueue the Telegram file, archive it, parse it and ask for preferences. Start at [enqueueSignup](../../internal/telegram/telegram.go#L236), then [restartTelegram → restartSignup](../../internal/telegram/signup.go#L18).

- Private chat uploads use `ON CONFLICT(chat_id) DO UPDATE` with a sender check. One transaction resets preferences, clears the baseline and parsed profile, skips generation and pending delivery, and replaces even a stuck signup.
- [Workers](../../internal/telegram/telegram.go#L298) claim work. [handleSignup](../../internal/telegram/signup.go#L86) archives under a fresh key, reads the stored PDF and parses it. Web uploads already archived the PDF, so they start at parsing.
- [advanceSignup](../../internal/telegram/signup.go#L122) locks by `id + subscriber_id + status` before publishing. A replaced worker exits. Three failures at a step require a fresh upload.
- [Preferences](../../internal/telegram/preferences.go#L125) bind buttons to the attempt. Save restores matching. [Settings](../../internal/telegram/settings.go#L25) targets the current chat. Web users save through the API and skip bot prompts.

### 3. Can an old job still send?

[Observer](../../internal/observer/observer.go#L160) queued matching categories and job types. It now excludes legacy rows and locks the subscriber during enqueue. [Delegator](../../internal/job-delegator/delegator.go#L352) still screens when needed, skips low matches, tailors, saves metadata, uploads PDF and TeX, then marks the files archived.

[Resume handler](../../internal/resume-handler/resume-handler.go#L49) guards profile and score writes. [Checkpoint and error handling](../../internal/job-delegator/delegator.go#L468) only advance active generation. Enabled users move to `deliver`, others to `done`. [Telegram](../../internal/telegram/telegram.go#L553) rechecks delivery, chat and alerts under lock before sending the links and marking done. **Review boundary** — a late worker can still write files and tailored metadata before checkpoint. A sent alert cannot be recalled.

### 4. How does web join?

Previously the shell only showed examples. [App](../../web/src/App.tsx) now opens [Account](../../web/src/Account.tsx) with [its own styles](../../web/src/account.css). The feed remains mocked. [Vite](../../web/vite.config.ts) proxies /api. [Compose](../../docker-compose.yml) and [Telegram startup](../../cmd/telegram/main.go#L110) gate the API. Enable both flags in the [rollout guide](README.md).

[Accounts](../../internal/telegram/accounts.go#L42) adds origin checks, peer limits, bcrypt via x/crypto in go.mod and go.sum, seven-day cookie sessions, login, logout, profile, uploads and preferences. Pausing alerts finishes queued deliveries. [Linking](../../internal/telegram/link.go#L22) uses a bot deep link and a single-use eight-character code entered on web within five minutes and five guesses. Keep the Telegram subscriber if the web account is empty, otherwise attach a new chat to the web subscriber. Conflicting accounts return 409.

**Read the tests last** — [replacement, linking and late parsing](../../internal/telegram/accounts_test.go), [keyboard callbacks](../../internal/telegram/preferences_test.go) and [delivery after a restart or toggle](../../internal/job-delegator/screening_test.go#L99).
