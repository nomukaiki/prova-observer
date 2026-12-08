-- Who has opened which proof (ADR 0015). viewer is "user:<uuid>" for people and "operator"
-- for the admin token / open mode; agents and tokens have no viewed state.
CREATE TABLE proof_views (
    proof_id   uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    viewer     text NOT NULL,
    viewed_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (proof_id, viewer)
);
CREATE INDEX proof_views_viewer_idx ON proof_views (viewer);

-- Pull requests whose state may still change, oldest sync first (worker refresh).
CREATE INDEX pull_requests_refresh_idx ON pull_requests (synced_at NULLS FIRST) WHERE state NOT IN ('merged', 'closed');
