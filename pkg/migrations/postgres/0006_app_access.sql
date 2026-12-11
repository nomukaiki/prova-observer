-- Per-application access (ADR 0018). An app is open to the whole team unless restricted;
-- a restricted app and its proofs are visible only to team admins and its members.
ALTER TABLE apps ADD COLUMN restricted boolean NOT NULL DEFAULT false;

CREATE TABLE app_members (
    app_id      uuid NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- viewer reads the app's proofs (and publishes its own); editor also changes the app's
    -- settings and repositories and moves or deletes its proofs.
    role        text NOT NULL CHECK (role IN ('viewer', 'editor')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (app_id, user_id)
);
CREATE INDEX app_members_user_idx ON app_members (user_id);
