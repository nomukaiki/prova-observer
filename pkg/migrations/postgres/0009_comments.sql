-- Review comments on proofs (ADR 0023). A thread is a comment without parent_id; it may be
-- pinned to a point on one of the proof's screenshots, stored relative to the image size
-- (0..1 on each axis) so it stays put at any zoom. Deleting the screenshot keeps the thread
-- as a comment on the whole proof.
CREATE TABLE proof_comments (
    id               uuid PRIMARY KEY,
    org_id           uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    proof_id         uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    parent_id        uuid REFERENCES proof_comments (id) ON DELETE CASCADE,
    evidence_id      uuid REFERENCES evidence (id) ON DELETE SET NULL,
    pin_x            double precision CHECK (pin_x BETWEEN 0 AND 1),
    pin_y            double precision CHECK (pin_y BETWEEN 0 AND 1),
    body             text NOT NULL,
    author_kind      text NOT NULL CHECK (author_kind IN ('user', 'agent', 'ci', 'token')),
    author_id        text NOT NULL,
    author_name      text NOT NULL DEFAULT '',
    resolved_at      timestamptz,
    resolved_by_kind text NOT NULL DEFAULT '',
    resolved_by_id   text NOT NULL DEFAULT '',
    resolved_by_name text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    CHECK ((pin_x IS NULL) = (pin_y IS NULL)),
    CHECK (parent_id IS NULL OR (evidence_id IS NULL AND pin_x IS NULL))
);
CREATE INDEX proof_comments_proof_idx ON proof_comments (proof_id, created_at);
CREATE INDEX proof_comments_parent_idx ON proof_comments (parent_id) WHERE parent_id IS NOT NULL;
CREATE INDEX proof_comments_open_idx ON proof_comments (proof_id) WHERE parent_id IS NULL AND resolved_at IS NULL;
