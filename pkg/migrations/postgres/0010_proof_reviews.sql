-- Proof reviews (ADR 0024): a person approves a proof, requests changes or rejects it, with
-- an optional note. A reviewed proof no longer changes; an agent answers with a new proof
-- whose supersedes_id names the old one. Closing a proof is separate from review: a closed
-- proof sits in the Closed folder whatever its pull requests say.
ALTER TABLE proofs
    ADD COLUMN review        text NOT NULL DEFAULT '' CHECK (review IN ('', 'approved', 'rejected', 'changes_requested')),
    ADD COLUMN reviewed_at   timestamptz,
    ADD COLUMN reviewer_kind text NOT NULL DEFAULT '',
    ADD COLUMN reviewer_id   text NOT NULL DEFAULT '',
    ADD COLUMN reviewer_name text NOT NULL DEFAULT '',
    ADD COLUMN review_note   text NOT NULL DEFAULT '',
    ADD COLUMN supersedes_id uuid REFERENCES proofs (id) ON DELETE SET NULL,
    ADD COLUMN closed_at     timestamptz,
    ADD COLUMN closer_kind   text NOT NULL DEFAULT '',
    ADD COLUMN closer_id     text NOT NULL DEFAULT '',
    ADD COLUMN closer_name   text NOT NULL DEFAULT '';
CREATE INDEX proofs_review_idx ON proofs (org_id, review) WHERE review <> '';
CREATE INDEX proofs_supersedes_idx ON proofs (supersedes_id) WHERE supersedes_id IS NOT NULL;
