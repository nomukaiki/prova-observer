-- Owners, reviewers and asking someone to review (ADR 0056).

-- Who looks after an application and who is asked to review its proofs. Responsibility only:
-- access stays in memberships and app_members.
CREATE TABLE app_people (
    app_id     uuid NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    owner      boolean NOT NULL DEFAULT false,
    reviewer   boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (app_id, user_id),
    CHECK (owner OR reviewer)
);
CREATE INDEX app_people_user_idx ON app_people (user_id);

-- How many of the application's reviewers must approve: one of them, or all.
ALTER TABLE apps ADD COLUMN review_rule text NOT NULL DEFAULT 'one' CHECK (review_rule IN ('one', 'all'));

-- People asked by name for one proof, and people taken off it (excused), who are not asked
-- even as a reviewer of the application.
CREATE TABLE proof_reviewers (
    proof_id   uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    state      text NOT NULL CHECK (state IN ('asked', 'excused')),
    -- Who asked for them or took them off.
    by_kind    text NOT NULL DEFAULT '',
    by_id      text NOT NULL DEFAULT '',
    by_name    text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (proof_id, user_id)
);
CREATE INDEX proof_reviewers_user_idx ON proof_reviewers (user_id);

-- Verdicts on the whole proof, one per reviewer. proofs.review is the settled verdict.
CREATE TABLE proof_votes (
    proof_id      uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    reviewer_kind text NOT NULL,
    reviewer_id   text NOT NULL,
    reviewer_name text NOT NULL DEFAULT '',
    verdict       text NOT NULL CHECK (verdict IN ('approved', 'rejected', 'changes_requested')),
    note          text NOT NULL DEFAULT '',
    reviewed_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (proof_id, reviewer_kind, reviewer_id)
);

CREATE TRIGGER app_people_live AFTER INSERT OR UPDATE OR DELETE ON app_people FOR EACH ROW EXECUTE FUNCTION prova_live_notify('apps');
CREATE TRIGGER proof_reviewers_live AFTER INSERT OR UPDATE OR DELETE ON proof_reviewers FOR EACH ROW EXECUTE FUNCTION prova_live_notify('proofs');
CREATE TRIGGER proof_votes_live AFTER INSERT OR UPDATE OR DELETE ON proof_votes FOR EACH ROW EXECUTE FUNCTION prova_live_notify('proofs');
