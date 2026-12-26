ALTER TABLE job_postings
    ADD COLUMN role TEXT,
    ADD COLUMN job_type TEXT CHECK (job_type IN ('internship', 'new_grad', 'unknown')),
    ADD COLUMN f1_acceptance TEXT CHECK (f1_acceptance IN ('accepted', 'excluded', 'unknown')),
    ADD COLUMN details_status TEXT NOT NULL DEFAULT 'pending'
        CHECK (details_status IN ('pending', 'ready', 'failed')),
    ADD COLUMN details_failures INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN details_retry_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

CREATE INDEX pending_job_details ON job_postings (date_posted DESC NULLS LAST, id)
WHERE details_status = 'pending' AND formatted_description IS NOT NULL;
