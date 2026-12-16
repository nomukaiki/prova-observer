-- Sancho monitoring per team (ADR 0042): team admins send their team's Prova MCP usage to
-- their own Sancho server. The ingest token is stored sealed (AES-GCM, key derived from
-- PROVA_SIGNING_KEY); identity_salt keys the hashed agent and team ids sent to Sancho.
CREATE TABLE team_monitoring (
    org_id        uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    enabled       boolean NOT NULL DEFAULT false,
    endpoint      text NOT NULL CHECK (length(endpoint) BETWEEN 1 AND 300),
    token_sealed  bytea NOT NULL,
    token_hint    text NOT NULL DEFAULT '',
    identity_salt text NOT NULL,
    updated_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at    timestamptz NOT NULL DEFAULT now()
);
