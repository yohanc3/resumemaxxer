UPDATE job_description_fetch_queue SET status = 'enqueued' WHERE status = 'failed';
ALTER TABLE job_description_fetch_queue
    DROP COLUMN attempts,
    DROP COLUMN retry_at,
    DROP CONSTRAINT job_description_fetch_queue_status_check,
    ADD CONSTRAINT job_description_fetch_queue_status_check
        CHECK (status IN ('enqueued', 'processing', 'processed'));
ALTER TABLE job_postings DROP COLUMN structured_description;
