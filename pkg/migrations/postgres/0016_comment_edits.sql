-- Authors edit their comments (ADR 0037): when the text last changed, so readers and agents
-- see that a comment is not as first written.
ALTER TABLE proof_comments ADD COLUMN edited_at timestamptz;
