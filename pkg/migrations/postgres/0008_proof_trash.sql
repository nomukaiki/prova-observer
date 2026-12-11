-- Deleted proofs go to the trash first (ADR 0022): deleted_at is set, the proof leaves every
-- folder and list, and the worker deletes it for good 30 days later.
ALTER TABLE proofs ADD COLUMN deleted_at timestamptz;
CREATE INDEX proofs_deleted_idx ON proofs (deleted_at) WHERE deleted_at IS NOT NULL;
