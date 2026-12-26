DROP INDEX job_postings_url_idx;
ALTER TABLE subscribers DROP COLUMN job_type_preference;
ALTER TABLE job_postings DROP COLUMN source_job_type;
