-- Team roles viewer and reviewer, beside member and owner (docs/adr/0052-permissions-and-team-roles.md).
ALTER TABLE memberships DROP CONSTRAINT memberships_role_check,
    ADD CONSTRAINT memberships_role_check CHECK (role IN ('viewer', 'reviewer', 'member', 'owner'));
ALTER TABLE team_invitations DROP CONSTRAINT team_invitations_role_check,
    ADD CONSTRAINT team_invitations_role_check CHECK (role IN ('viewer', 'reviewer', 'member', 'owner'));
