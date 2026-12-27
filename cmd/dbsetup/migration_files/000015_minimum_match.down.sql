ALTER TABLE subscribers DROP COLUMN minimum_match;

ALTER TABLE resume_generation_queue
    DROP CONSTRAINT resume_generation_queue_match_level_check,
    ADD CONSTRAINT resume_generation_queue_match_level_check
        CHECK (match_level IN ('Low match', 'Fair match', 'Good match', 'Strong match'));
