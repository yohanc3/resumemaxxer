-- Restore the previous lowest tier before tightening the constraints.
UPDATE subscribers SET minimum_match = 'Fair match' WHERE minimum_match = 'Low match';
UPDATE resume_generation_queue SET match_level = 'Fair match' WHERE match_level = 'Low match';

ALTER TABLE subscribers
    DROP CONSTRAINT subscribers_minimum_match_check,
    ALTER COLUMN minimum_match SET DEFAULT 'Fair match',
    ADD CONSTRAINT subscribers_minimum_match_check
        CHECK (minimum_match IN ('Fair match', 'Good match', 'Strong match'));

ALTER TABLE resume_generation_queue
    DROP CONSTRAINT resume_generation_queue_match_level_check,
    ADD CONSTRAINT resume_generation_queue_match_level_check
        CHECK (match_level IN ('Fair match', 'Good match', 'Strong match'));
