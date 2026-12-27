-- Keep all scored alerts enabled until a subscriber chooses a higher minimum.
ALTER TABLE subscribers
    ADD COLUMN minimum_match TEXT NOT NULL DEFAULT 'Fair match'
    CHECK (minimum_match IN ('Fair match', 'Good match', 'Strong match'));

-- Fold the former lowest tier into Fair before narrowing the allowed scores.
UPDATE resume_generation_queue SET match_level = 'Fair match' WHERE match_level = 'Low match';

ALTER TABLE resume_generation_queue
    DROP CONSTRAINT resume_generation_queue_match_level_check,
    ADD CONSTRAINT resume_generation_queue_match_level_check
        CHECK (match_level IN ('Fair match', 'Good match', 'Strong match'));
