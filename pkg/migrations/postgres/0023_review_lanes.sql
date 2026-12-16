-- Review lanes (ADR 0044): an application's own kinds of review (design, legal, anything the
-- team names), each with criteria and instructions for its reviewers. A proof gets one
-- verdict per lane; once every required lane is settled, the proof gets its verdict.
CREATE TABLE review_lanes (
    id           uuid PRIMARY KEY,
    org_id       uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    app_id       uuid NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    name         text NOT NULL,
    description  text NOT NULL DEFAULT '',
    instructions text NOT NULL DEFAULT '',
    -- [{id, title, description, severity, category}]
    criteria     jsonb NOT NULL DEFAULT '[]',
    required     boolean NOT NULL DEFAULT true,
    -- any: an agent's or a person's verdict settles the lane; person: a person confirms.
    sign_off     text NOT NULL DEFAULT 'any' CHECK (sign_off IN ('any', 'person')),
    -- Reviewer clients that may review in the lane; empty means any reviewer client.
    reviewer_ids uuid[] NOT NULL DEFAULT '{}',
    -- The review expert package it was installed from: {location, name, version, ref,
    -- digest, license, homepage, modified}. NULL for lanes written by hand.
    source       jsonb,
    position     integer NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX review_lanes_name_idx ON review_lanes (app_id, lower(name));
CREATE INDEX review_lanes_org_idx ON review_lanes (org_id);

-- At most one agent verdict and one person verdict per lane and proof.
CREATE TABLE proof_lane_reviews (
    proof_id      uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    lane_id       uuid NOT NULL REFERENCES review_lanes (id) ON DELETE CASCADE,
    by_person     boolean NOT NULL,
    org_id        uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    verdict       text NOT NULL CHECK (verdict IN ('approved', 'rejected', 'changes_requested')),
    reviewer_kind text NOT NULL,
    reviewer_id   text NOT NULL,
    reviewer_name text NOT NULL DEFAULT '',
    note          text NOT NULL DEFAULT '',
    reviewed_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (proof_id, lane_id, by_person)
);
CREATE INDEX proof_lane_reviews_lane_idx ON proof_lane_reviews (lane_id);

-- Review items say which lane and criterion they come from.
ALTER TABLE proof_comments
    ADD COLUMN lane_id   uuid REFERENCES review_lanes (id) ON DELETE SET NULL,
    ADD COLUMN criterion text NOT NULL DEFAULT '',
    ADD CONSTRAINT proof_comments_lane_thread CHECK (parent_id IS NULL OR (lane_id IS NULL AND criterion = ''));

-- Pages update when lanes or lane verdicts change (ADR 0025).
CREATE TRIGGER review_lanes_live AFTER INSERT OR UPDATE OR DELETE ON review_lanes FOR EACH ROW EXECUTE FUNCTION prova_live_notify('apps');
CREATE TRIGGER proof_lane_reviews_live AFTER INSERT OR UPDATE OR DELETE ON proof_lane_reviews FOR EACH ROW EXECUTE FUNCTION prova_live_notify('proofs');
