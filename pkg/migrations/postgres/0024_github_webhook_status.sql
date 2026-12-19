-- When this deployment last received a GitHub App event with a valid signature (ADR 0048),
-- shown in Settings > GitHub so whoever opens the firewall for the webhook can see it work.
-- One row for the whole deployment: deliveries such as ping name no installation or team.
CREATE TABLE github_webhook_status (
    id                boolean PRIMARY KEY DEFAULT true CHECK (id),
    last_delivery_at  timestamptz NOT NULL
);
