ALTER TABLE job_postings ADD COLUMN structured_description JSONB;

ALTER TABLE job_description_fetch_queue
    ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN retry_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    DROP CONSTRAINT job_description_fetch_queue_status_check,
    ADD CONSTRAINT job_description_fetch_queue_status_check
        CHECK (status IN ('enqueued', 'processing', 'processed', 'failed'));
