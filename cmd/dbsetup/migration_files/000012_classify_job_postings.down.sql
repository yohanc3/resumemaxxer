DROP INDEX pending_job_details;

ALTER TABLE job_postings
    DROP COLUMN details_retry_at,
    DROP COLUMN details_failures,
    DROP COLUMN details_status,
    DROP COLUMN f1_acceptance,
    DROP COLUMN job_type,
    DROP COLUMN role;
