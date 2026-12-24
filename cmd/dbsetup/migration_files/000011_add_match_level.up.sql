ALTER TABLE resume_generation_queue
ADD COLUMN match_level VARCHAR(30) CHECK (
    match_level IN ('Low match', 'Fair match', 'Good match', 'Strong match')
);
