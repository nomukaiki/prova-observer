-- Approving pull requests on GitHub (ADR 0037): once a person approves a proof, the GitHub
-- App can submit an approving review on the proof's open pull requests, by hand or on its
-- own when the app's pr_approve automation is on. One row per review, tied to the proof
-- review it follows (reviewed_at). dismissed_at is set when Prova dismissed it because the
-- proof's approval was undone or changed.
ALTER TABLE apps ADD COLUMN pr_approve boolean NOT NULL DEFAULT false;

CREATE TABLE proof_pr_approvals (
    id              uuid PRIMARY KEY,
    proof_id        uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    pull_request_id uuid NOT NULL REFERENCES pull_requests (id) ON DELETE CASCADE,
    reviewed_at     timestamptz NOT NULL,
    review_id       bigint NOT NULL,
    review_url      text NOT NULL DEFAULT '',
    -- Who asked for it; empty when Prova approved on its own.
    approver_kind   text NOT NULL DEFAULT '',
    approver_id     text NOT NULL DEFAULT '',
    approver_name   text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    dismissed_at    timestamptz
);
CREATE INDEX proof_pr_approvals_proof_idx ON proof_pr_approvals (proof_id, created_at);

CREATE TRIGGER proof_pr_approvals_live AFTER INSERT OR UPDATE OR DELETE ON proof_pr_approvals FOR EACH ROW EXECUTE FUNCTION prova_live_notify('proofs');
