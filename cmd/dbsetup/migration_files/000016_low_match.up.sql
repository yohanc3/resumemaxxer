ALTER TABLE subscribers
    DROP CONSTRAINT subscribers_minimum_match_check,
    ALTER COLUMN minimum_match SET DEFAULT 'Low match',
    ADD CONSTRAINT subscribers_minimum_match_check
        CHECK (minimum_match IN ('Low match', 'Fair match', 'Good match', 'Strong match'));

-- Fair+ previously meant all matches. Keep those subscribers opted into every tier.
UPDATE subscribers SET minimum_match = 'Low match' WHERE minimum_match = 'Fair match';

ALTER TABLE resume_generation_queue
    DROP CONSTRAINT resume_generation_queue_match_level_check,
    ADD CONSTRAINT resume_generation_queue_match_level_check
        CHECK (match_level IN ('Low match', 'Fair match', 'Good match', 'Strong match'));
