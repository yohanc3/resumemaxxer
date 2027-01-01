# 06. One account for Telegram and the website

A user can start with either channel. The subscriber UUID remains the account key for resumes, preferences and jobs. A unique web account can be attached to it. A private chat can have one current subscriber.

| Entry path | Web identity | Telegram identity | Alerts |
| --- | --- | --- | --- |
| First bot upload | Absent | Private chat and sender | Enabled after setup |
| Website registration | Username and bcrypt password hash | Absent | Off |
| Confirmed link | Existing web login | Verified private chat and sender | Enabled, with a switch to pause |

## Signup and replacement

- [x] Reuse the subscriber on a second upload. Reset the baseline, parsed data, screening profile, preference draft and saved choices. Pause matching by clearing categories until Save.
- [x] Replace even a stuck queue entry. Give the next signup a fresh queue ID. Check that ID and expected step when publishing results and bind preference buttons to the attempt.
- [x] Give each uploaded file a unique storage key. Read the archived PDF for parsing. After three failures at one step, show a retry instruction. A replacement starts fresh.
- [x] Cancel unfinished generation and delivery on replacement. A worker finishing late cannot move a skipped row to delivery. Previously completed jobs and issued links remain. A message already sent to Telegram cannot be recalled.
- [x] Keep matching and generating for web-only users. A completed PDF can finish without a Telegram delivery.

## Linking and web access

- [x] Register and sign in with a username and password. Sessions use a secure HTTP-only cookie and expire after seven days. Sign out invalidates the session.
- [x] From the signed-in account, request a [Telegram deep link](https://core.telegram.org/bots/features#deep-linking). Press Start in the private bot. Enter the eight-character code from the bot in the originating browser and confirm alert activation. The challenge lasts five minutes, allows five guesses and is consumed on success. A replacement link invalidates the prior one.
- [x] For an existing Telegram subscriber, attach the web login to the Telegram subscriber and remove the empty web placeholder. For a new Telegram chat, retain the website subscriber. Refuse links to an already linked identity or a merge that could discard web data. Existing bot users should connect before uploading on the website.
- [x] Support web PDF uploads, progress, preferences and the Telegram alert switch. Jobs in the shell are still examples. Live jobs and protected downloads are planned for the feed integration.

## Review and rollout

1. Use an isolated PostgreSQL database migrated through 000019. Set TELEGRAM_TEST_DSN, OBSERVER_TEST_DSN and DELEGATOR_TEST_DSN to that database. Run `go test ./internal/telegram ./internal/observer ./internal/job-delegator`. Tests use temporary tables and simulated Telegram requests.
2. For a staging bot, set WEB_ACCOUNTS_ENABLED=true on the Telegram service. Set VITE_WEB_ACCOUNTS=true when starting or building the web app. Vite forwards /api to 127.0.0.1:8443. Use same-origin HTTPS outside local development. Open Sign in in the header. The flags control web access only. Bot signup changes apply with the new binaries.
3. Before deployment, inspect duplicate chat IDs, non-private chats, and multiple signup queue entries per subscriber. Migration 19 keeps the newest subscriber per positive chat, including unfinished signups, consistent with /settings. It moves earlier chat IDs and nonpositive IDs to legacy_chat_id and skips outstanding deliveries and generation for those rows. Historical records stay under their original IDs. Resolve multiple queue entries for a single subscriber before applying the unique constraint.
4. Back up PostgreSQL, stop writers and workers, migrate, then start compatible versions together. Old keyboards can be reopened with /settings. Check bot signup, replacement during parsing, linking from both sides, and delivery with alerts off and on. Verify new jobs only target one subscriber per chat.
5. The down migration restores legacy chat IDs, but does not replay skipped jobs or recover overwritten baselines. It refuses to run with web accounts or web uploads. Use a verified backup and reconcile later writes for a full rollback.

## Before public rollout

- [ ] Test with a staging bot, object storage and real PDF parsing. Inspect production counts before deciding how to handle legacy rows.
- [ ] Decide how to recover accounts and reconcile two independently populated accounts. Add cleanup for expired sessions, link challenges and unused baseline objects. Existing storage deletion is unimplemented.
- [ ] Review signup throttling and processing costs behind the production proxy. The current per-process limit uses the immediate peer, which may be shared by proxied users.
- [ ] Connect the real jobs API separately. Keep the website free of notifications.
