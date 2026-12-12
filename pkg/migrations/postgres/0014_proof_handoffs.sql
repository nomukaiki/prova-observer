-- Hand-offs posted on pull requests (ADR 0031): when a person sends a proof back, the prompt
-- for the coding agent can be posted as a comment on the proof's pull requests, by hand or
-- on its own when the app's pr_handoff automation is on. One row per comment, tied to the
-- review it answers (reviewed_at), so a new review can be posted again.
ALTER TABLE apps ADD COLUMN pr_handoff boolean NOT NULL DEFAULT false;

CREATE TABLE proof_handoffs (
    id              uuid PRIMARY KEY,
    proof_id        uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    pull_request_id uuid NOT NULL REFERENCES pull_requests (id) ON DELETE CASCADE,
    reviewed_at     timestamptz NOT NULL,
    comment_id      bigint NOT NULL,
    comment_url     text NOT NULL DEFAULT '',
    -- Who posted it; empty when Prova posted it on its own.
    poster_kind     text NOT NULL DEFAULT '',
    poster_id       text NOT NULL DEFAULT '',
    poster_name     text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX proof_handoffs_proof_idx ON proof_handoffs (proof_id, created_at);

CREATE TRIGGER proof_handoffs_live AFTER INSERT OR UPDATE OR DELETE ON proof_handoffs FOR EACH ROW EXECUTE FUNCTION prova_live_notify('proofs');
