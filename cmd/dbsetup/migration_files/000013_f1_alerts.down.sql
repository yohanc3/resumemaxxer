-- Keep skipped jobs terminal when rolling back to the previous queue states.
UPDATE resume_generation_queue SET status = 'done' WHERE status = 'skipped';

ALTER TABLE resume_generation_queue
    DROP CONSTRAINT resume_generation_queue_status_check,
    ADD CONSTRAINT resume_generation_queue_status_check
        CHECK (status IN ('create_tailored_resume', 'deliver', 'done', 'failed'));

ALTER TABLE subscription_queue DROP COLUMN preferences_draft;
ALTER TABLE subscribers DROP COLUMN f1_alert_mode;
