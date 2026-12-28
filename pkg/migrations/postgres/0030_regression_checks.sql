-- Regression checks (ADR 0058): approved proofs are what later changes must not break.
-- Which proofs are checks is worked out when read; a person can take one out.
ALTER TABLE proofs ADD COLUMN regression_excluded boolean NOT NULL DEFAULT false;

-- What happened to a check when it was gone through again for a later proof.
CREATE TABLE proof_regressions (
    proof_id     uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    check_id     uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    result       text NOT NULL CHECK (result IN ('holds', 'broken', 'changed')),
    note         text NOT NULL DEFAULT '',
    -- Evidence of proof_id that shows it.
    evidence_ids uuid[] NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (proof_id, check_id),
    CHECK (proof_id <> check_id)
);
CREATE INDEX proof_regressions_check_idx ON proof_regressions (check_id);

CREATE TRIGGER proof_regressions_live AFTER INSERT OR UPDATE OR DELETE ON proof_regressions FOR EACH ROW EXECUTE FUNCTION prova_live_notify('proofs');
