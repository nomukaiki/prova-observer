-- Reviewable videos (ADR 0040). An agent marks where each step starts in a video it
-- records; the viewer lists those markers on a timeline. Stored as a JSON array of
-- {"start_ms", "title", "step"}, ordered by start_ms; NULL for evidence without markers.
ALTER TABLE evidence ADD COLUMN markers jsonb;

-- A comment on a video covers a stretch of it, in milliseconds from the start: its bubble
-- shows on the frame for as long as that part of the screen stays the same.
ALTER TABLE proof_comments
    ADD COLUMN time_start_ms bigint,
    ADD COLUMN time_end_ms   bigint,
    ADD CONSTRAINT proof_comments_time_range CHECK (
        (time_start_ms IS NULL AND time_end_ms IS NULL)
        OR (time_start_ms >= 0 AND time_end_ms >= time_start_ms)
    ),
    ADD CONSTRAINT proof_comments_time_thread CHECK (parent_id IS NULL OR time_start_ms IS NULL);
