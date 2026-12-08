-- Team invitations (docs/adr/0012-team-membership.md). Sign-in no longer adds everyone the
-- identity provider verified: a new person joins only with a pending invitation for their
-- verified e-mail address, from an allowed domain, or as the first member of an empty team.
CREATE TABLE team_invitations (
    id           uuid PRIMARY KEY,
    org_id       uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    email        text NOT NULL CHECK (email = lower(email) AND length(email) BETWEEN 3 AND 320),
    role         text NOT NULL CHECK (role IN ('owner', 'member')),
    invited_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    accepted_at  timestamptz,
    accepted_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    revoked_at   timestamptz
);
-- One open invitation per address and team.
CREATE UNIQUE INDEX team_invitations_open_idx ON team_invitations (org_id, email)
    WHERE accepted_at IS NULL AND revoked_at IS NULL;
CREATE INDEX team_invitations_org_idx ON team_invitations (org_id, created_at DESC);
