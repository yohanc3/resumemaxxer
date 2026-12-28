-- Reuse one requirements summary per posting and one profile per uploaded resume.
ALTER TABLE job_postings ADD COLUMN requirements TEXT;
ALTER TABLE parsed_resumes ADD COLUMN screening_profile TEXT;
