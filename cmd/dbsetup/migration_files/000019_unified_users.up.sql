CREATE TABLE web_users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    session_hash BYTEA UNIQUE,
    session_expires_at TIMESTAMPTZ
);

ALTER TABLE subscribers ADD COLUMN web_user_id UUID UNIQUE REFERENCES web_users(id);
