CREATE TABLE IF NOT EXISTS tailored_resumes (
  id UUID DEFAULT gen_random_uuid() PRIMARY KEY,
  job_posting_id UUID NOT NULL,
  subscriber_id UUID NOT NULL,
  object_key_base VARCHAR(150) NOT NULL,
  filename VARCHAR(150) NOT NULL,
  status VARCHAR(20) NOT NULL CHECK (status IN ('pending', 'archived')),
  created_at TIMESTAMPTZ DEFAULT NOW (),
  FOREIGN KEY (job_posting_id) REFERENCES job_postings(id),
  FOREIGN KEY (subscriber_id) REFERENCES subscribers(id),
  CONSTRAINT unique_subscriber_job_posting UNIQUE (job_posting_id, subscriber_id)
);
