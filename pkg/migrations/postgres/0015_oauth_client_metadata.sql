-- Client ID Metadata Documents (ADR 0033): the client's logo is shown on the consent page,
-- and a fetched document is reused until the expiry its Cache-Control allows.
ALTER TABLE oauth_clients
    ADD COLUMN logo_uri text NOT NULL DEFAULT '' CHECK (length(logo_uri) <= 2000),
    ADD COLUMN expires_at timestamptz;
