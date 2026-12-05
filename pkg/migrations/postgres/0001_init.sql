-- Prova schema. Every customer row carries org_id (the team); the open-source engine runs
-- one team per deployment, prova-cloud hosts many on one database (ADR 0006).

CREATE TABLE organizations (
    id          uuid PRIMARY KEY,
    name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    slug        text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,30}[a-z0-9]$'),
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE users (
    id              uuid PRIMARY KEY,
    oidc_issuer     text NOT NULL,
    oidc_subject    text NOT NULL,
    email           text NOT NULL,
    email_verified  boolean NOT NULL DEFAULT false,
    name            text NOT NULL DEFAULT '',
    avatar_url      text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    last_login_at   timestamptz,
    UNIQUE (oidc_issuer, oidc_subject)
);

CREATE TABLE memberships (
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role        text NOT NULL CHECK (role IN ('owner', 'member')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, user_id)
);

-- Browser sessions (Google OIDC sign-in). Stored as sha256 of the cookie value.
CREATE TABLE sessions (
    token_hash  bytea PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    csrf        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL
);
CREATE INDEX sessions_expires_idx ON sessions (expires_at);

-- MCP clients acting as bots for their sponsor: created by "Add MCP client" (source token,
-- with a hashed agent token) or by OAuth consent (source oauth).
CREATE TABLE agents (
    id                uuid PRIMARY KEY,
    org_id            uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    sponsor_user_id   uuid REFERENCES users (id) ON DELETE SET NULL,
    name              text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    source            text NOT NULL CHECK (source IN ('token', 'oauth')),
    client_id         text NOT NULL DEFAULT '',
    token_public_id   text UNIQUE,
    token_hash        bytea,
    created_at        timestamptz NOT NULL DEFAULT now(),
    last_seen_at      timestamptz,
    revoked_at        timestamptz
);
CREATE INDEX agents_org_idx ON agents (org_id);
CREATE UNIQUE INDEX agents_oauth_idx ON agents (org_id, sponsor_user_id, client_id) WHERE source = 'oauth' AND revoked_at IS NULL;

CREATE TABLE repositories (
    id               uuid PRIMARY KEY,
    org_id           uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    provider         text NOT NULL DEFAULT 'github',
    owner            text NOT NULL,
    name             text NOT NULL,
    external_id      bigint,
    installation_id  bigint,
    default_branch   text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (org_id, provider, owner, name)
);

CREATE TABLE pull_requests (
    id             uuid PRIMARY KEY,
    org_id         uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    repository_id  uuid NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    number         integer NOT NULL CHECK (number > 0),
    title          text NOT NULL DEFAULT '',
    state          text NOT NULL DEFAULT '',
    author_login   text NOT NULL DEFAULT '',
    head_ref       text NOT NULL DEFAULT '',
    head_sha       text NOT NULL DEFAULT '',
    base_ref       text NOT NULL DEFAULT '',
    url            text NOT NULL DEFAULT '',
    merged_at      timestamptz,
    synced_at      timestamptz,
    updated_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (repository_id, number)
);

CREATE TABLE proofs (
    id                 uuid PRIMARY KEY,
    org_id             uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    title              text NOT NULL CHECK (length(title) BETWEEN 1 AND 300),
    summary            text NOT NULL DEFAULT '',
    preconditions      text NOT NULL DEFAULT '',
    expected_result    text NOT NULL DEFAULT '',
    actual_result      text NOT NULL DEFAULT '',
    status             text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'passed', 'failed', 'blocked')),
    environment_kind   text NOT NULL DEFAULT 'local' CHECK (environment_kind IN ('local', 'preview', 'ci')),
    environment_url    text NOT NULL DEFAULT '',
    environment_label  text NOT NULL DEFAULT '',
    commit_sha         text NOT NULL DEFAULT '',
    author_kind        text NOT NULL CHECK (author_kind IN ('user', 'agent', 'ci', 'token')),
    author_id          text NOT NULL,
    author_name        text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX proofs_org_created_idx ON proofs (org_id, created_at DESC, id DESC);

CREATE TABLE proof_steps (
    proof_id   uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    position   integer NOT NULL,
    action     text NOT NULL,
    expected   text NOT NULL DEFAULT '',
    actual     text NOT NULL DEFAULT '',
    status     text NOT NULL DEFAULT '' CHECK (status IN ('', 'draft', 'passed', 'failed', 'blocked')),
    PRIMARY KEY (proof_id, position)
);

CREATE TABLE proof_links (
    id               uuid PRIMARY KEY,
    proof_id         uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    repository_id    uuid NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    pull_request_id  uuid REFERENCES pull_requests (id) ON DELETE CASCADE,
    commit_sha       text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX proof_links_unique_idx ON proof_links (proof_id, repository_id, COALESCE(pull_request_id, '00000000-0000-0000-0000-000000000000'));
CREATE INDEX proof_links_pr_idx ON proof_links (pull_request_id);

CREATE TABLE evidence (
    id             uuid PRIMARY KEY,
    org_id         uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    proof_id       uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    step           integer NOT NULL DEFAULT 0,
    kind           text NOT NULL CHECK (kind IN ('screenshot', 'video', 'http_exchange', 'log', 'note', 'file')),
    title          text NOT NULL DEFAULT '',
    description    text NOT NULL DEFAULT '',
    data_source    text NOT NULL DEFAULT 'unspecified' CHECK (data_source IN ('synthetic', 'production', 'unspecified')),
    content_type   text NOT NULL DEFAULT '',
    size_bytes     bigint NOT NULL DEFAULT 0,
    sha256         text NOT NULL DEFAULT '',
    storage_key    text NOT NULL DEFAULT '',
    body_text      text NOT NULL DEFAULT '',
    body_json      jsonb,
    state          text NOT NULL DEFAULT 'ready' CHECK (state IN ('uploading', 'ready')),
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX evidence_proof_idx ON evidence (proof_id, created_at);

-- Resumable uploads (tus). The adapter keeps its own state under storage_key.
CREATE TABLE uploads (
    id                 uuid PRIMARY KEY,
    org_id             uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    evidence_id        uuid NOT NULL REFERENCES evidence (id) ON DELETE CASCADE,
    upload_token_hash  bytea NOT NULL,
    offset_bytes       bigint NOT NULL DEFAULT 0,
    total_bytes        bigint NOT NULL CHECK (total_bytes >= 0),
    parts              integer NOT NULL DEFAULT 0,
    completed_at       timestamptz,
    expires_at         timestamptz NOT NULL,
    created_at         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE github_installations (
    installation_id  bigint PRIMARY KEY,
    org_id           uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    account_login    text NOT NULL DEFAULT '',
    suspended_at     timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE pr_comments (
    pull_request_id  uuid PRIMARY KEY REFERENCES pull_requests (id) ON DELETE CASCADE,
    comment_id       bigint NOT NULL,
    body_hash        text NOT NULL,
    updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE api_tokens (
    id            uuid PRIMARY KEY,
    org_id        uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name          text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    public_id     text NOT NULL UNIQUE,
    secret_hash   bytea NOT NULL,
    scopes        text[] NOT NULL,
    repository_ids uuid[] NOT NULL DEFAULT '{}',
    created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz NOT NULL,
    last_used_at  timestamptz,
    revoked_at    timestamptz
);

CREATE TABLE trust_policies (
    id              uuid PRIMARY KEY,
    org_id          uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    issuer          text NOT NULL,
    audience        text NOT NULL,
    repositories    text[] NOT NULL CHECK (cardinality(repositories) > 0),
    ref_pattern     text NOT NULL DEFAULT '',
    scopes          text[] NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE audit_log (
    id          bigserial PRIMARY KEY,
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    actor_kind  text NOT NULL,
    actor_id    text NOT NULL,
    action      text NOT NULL,
    target      text NOT NULL DEFAULT '',
    details     jsonb NOT NULL DEFAULT '{}',
    at          timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_log_org_idx ON audit_log (org_id, at DESC);

-- Background jobs (worker). Claimed with FOR UPDATE SKIP LOCKED; one pending job per key.
CREATE TABLE jobs (
    id          bigserial PRIMARY KEY,
    kind        text NOT NULL,
    key         text NOT NULL,
    payload     jsonb NOT NULL DEFAULT '{}',
    run_at      timestamptz NOT NULL DEFAULT now(),
    attempts    integer NOT NULL DEFAULT 0,
    last_error  text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX jobs_kind_key_idx ON jobs (kind, key);
CREATE INDEX jobs_run_at_idx ON jobs (run_at);

-- OAuth 2.1 for MCP clients. Codes and tokens are stored as sha256 hashes only.
CREATE TABLE oauth_clients (
    id             text PRIMARY KEY CHECK (length(id) <= 2000),
    kind           text NOT NULL CHECK (kind IN ('dcr', 'cimd')),
    name           text NOT NULL DEFAULT '' CHECK (length(name) <= 200),
    client_uri     text NOT NULL DEFAULT '' CHECK (length(client_uri) <= 2000),
    redirect_uris  text[] NOT NULL,
    fetched_at     timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    last_used_at   timestamptz
);

CREATE TABLE oauth_codes (
    code_hash       bytea PRIMARY KEY,
    client_id       text NOT NULL,
    redirect_uri    text NOT NULL,
    code_challenge  text NOT NULL,
    scope           text NOT NULL,
    resource        text NOT NULL,
    org_id          uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    agent_id        uuid NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    expires_at      timestamptz NOT NULL
);

CREATE TABLE oauth_tokens (
    token_hash   bytea PRIMARY KEY,
    kind         text NOT NULL CHECK (kind IN ('access', 'refresh')),
    family_id    uuid NOT NULL,
    client_id    text NOT NULL,
    scope        text NOT NULL,
    resource     text NOT NULL,
    org_id       uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    agent_id     uuid NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    used_at      timestamptz,
    revoked_at   timestamptz
);
CREATE INDEX oauth_tokens_family_idx ON oauth_tokens (family_id);
CREATE INDEX oauth_tokens_expires_idx ON oauth_tokens (expires_at);
CREATE INDEX oauth_tokens_agent_idx ON oauth_tokens (agent_id);
