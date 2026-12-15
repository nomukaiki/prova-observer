-- Claude auto-connect (Enterprise Managed Auth, ADR 0040): a team trusts the identity
-- assertions of the Claude organizations its admins register here, and each assertion's
-- jti is accepted once.
CREATE TABLE oauth_trusted_issuers (
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    issuer      text NOT NULL CHECK (length(issuer) BETWEEN 1 AND 300),
    created_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, issuer)
);

CREATE TABLE oauth_assertion_jtis (
    issuer      text NOT NULL,
    jti         text NOT NULL,
    expires_at  timestamptz NOT NULL,
    PRIMARY KEY (issuer, jti)
);
