-- Keep subscribers.id as the account key so existing jobs and PDFs retain ownership.
CREATE TABLE web_accounts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL
);

ALTER TABLE subscribers
    ALTER COLUMN chat_id DROP NOT NULL,
    ADD COLUMN telegram_user_id BIGINT UNIQUE,
    ADD COLUMN web_id UUID UNIQUE REFERENCES web_accounts,
    ADD COLUMN is_telegram_enabled BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN legacy_chat_id BIGINT;

-- Retain duplicate records for audit. Never reassign conflicting job or PDF keys.
WITH ranked AS (
    SELECT id, row_number() OVER (
        PARTITION BY chat_id ORDER BY created_at DESC NULLS LAST, id DESC
    ) AS position FROM subscribers
)
UPDATE subscribers s SET legacy_chat_id = chat_id, chat_id = NULL, is_telegram_enabled = false
FROM ranked r WHERE s.id = r.id AND (r.position > 1 OR s.chat_id <= 0);

ALTER TABLE subscribers ADD UNIQUE (chat_id),
    ADD CHECK (NOT is_telegram_enabled OR chat_id IS NOT NULL),
    ADD CHECK (chat_id IS NOT NULL OR web_id IS NOT NULL OR legacy_chat_id IS NOT NULL);

ALTER TABLE subscription_queue ADD COLUMN failures INT NOT NULL DEFAULT 0, ADD UNIQUE (subscriber_id),
    ALTER COLUMN telegram_document_url DROP NOT NULL;
UPDATE resume_generation_queue r SET status = 'skipped'
FROM subscribers s WHERE r.subscriber_id = s.id AND s.legacy_chat_id IS NOT NULL
AND r.status IN ('create_tailored_resume','deliver');

CREATE TABLE web_sessions (
    token_hash BYTEA PRIMARY KEY,
    web_id UUID NOT NULL REFERENCES web_accounts,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE telegram_links (
    token_hash BYTEA PRIMARY KEY,
    session_hash BYTEA UNIQUE NOT NULL REFERENCES web_sessions ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    chat_id BIGINT,
    telegram_user_id BIGINT,
    code_hash BYTEA,
    attempts INT NOT NULL DEFAULT 0
);
