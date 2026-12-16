-- Evidence added while the team's storage was full is recorded without its content
-- (ADR 0043).
ALTER TABLE evidence DROP CONSTRAINT IF EXISTS evidence_state_check;
ALTER TABLE evidence ADD CONSTRAINT evidence_state_check CHECK (state IN ('uploading', 'ready', 'not_stored'));
