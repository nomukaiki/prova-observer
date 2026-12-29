-- Subtitles of a video (ADR 0061): the agent explains what it is trying to achieve, what it
-- does next, what to expect and what went wrong. Stored as a JSON array of
-- {"start_ms", "kind", "text"}, ordered by start_ms; NULL for evidence without subtitles.
ALTER TABLE evidence ADD COLUMN captions jsonb;
