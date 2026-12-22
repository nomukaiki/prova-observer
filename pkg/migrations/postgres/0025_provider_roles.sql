-- Roles from the identity provider (docs/adr/0050-identity-provider-roles.md).
-- When the provider last confirmed the person's roles; null: never, the role was given in
-- Prova.
ALTER TABLE memberships ADD COLUMN roles_confirmed_at timestamptz;

-- Where an application role comes from: added by hand in Prova, or mapped from the
-- provider at sign-in. A person may have one of each; the higher one applies.
ALTER TABLE app_members ADD COLUMN source text NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'oidc'));
ALTER TABLE app_members DROP CONSTRAINT app_members_pkey, ADD PRIMARY KEY (app_id, user_id, source);
