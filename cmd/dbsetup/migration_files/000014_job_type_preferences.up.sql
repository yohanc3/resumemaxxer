-- All listings before this migration came from the internship feed.
ALTER TABLE job_postings
    ADD COLUMN source_job_type TEXT NOT NULL DEFAULT 'internship'
    CHECK (source_job_type IN ('internship', 'new_grad'));

ALTER TABLE subscribers
    ADD COLUMN job_type_preference TEXT NOT NULL DEFAULT 'internship'
    CHECK (job_type_preference IN ('internship', 'new_grad'));

CREATE INDEX job_postings_url_idx ON job_postings (url);
