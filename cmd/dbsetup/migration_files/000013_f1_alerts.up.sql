ALTER TABLE subscribers
    ADD COLUMN f1_alert_mode TEXT NOT NULL DEFAULT 'all'
    CHECK (f1_alert_mode IN ('all', 'highlight', 'only'));

-- Keep unfinished choices out of the observer's subscriber query.
ALTER TABLE subscription_queue ADD COLUMN preferences_draft JSONB;

ALTER TABLE resume_generation_queue
    DROP CONSTRAINT resume_generation_queue_status_check,
    ADD CONSTRAINT resume_generation_queue_status_check
        CHECK (status IN ('create_tailored_resume', 'deliver', 'done', 'failed', 'skipped'));
