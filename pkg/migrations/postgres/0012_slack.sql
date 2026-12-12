-- Slack notifications (ADR 0026). A team connects one Slack workspace; its bot token is
-- stored sealed (AES-GCM, key derived from the Slack app's client secret).
CREATE TABLE slack_workspaces (
    org_id       uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    team_id      text NOT NULL,
    team_name    text NOT NULL DEFAULT '',
    team_url     text NOT NULL DEFAULT '',
    bot_user_id  text NOT NULL DEFAULT '',
    bot_token    bytea NOT NULL,
    connected_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);

-- Who hears about what: a channel or a person (direct message), for one application (app_id:
-- events proofs, reviews, comments) or for the team (app_id NULL: event apps, new applications).
CREATE TABLE slack_subscriptions (
    id            uuid PRIMARY KEY,
    org_id        uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    app_id        uuid REFERENCES apps (id) ON DELETE CASCADE,
    channel_id    text NOT NULL DEFAULT '',
    channel_name  text NOT NULL DEFAULT '',
    user_id       uuid REFERENCES users (id) ON DELETE CASCADE,
    slack_user_id text NOT NULL DEFAULT '',
    events        text[] NOT NULL DEFAULT '{proofs}',
    created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CHECK ((channel_id <> '') <> (user_id IS NOT NULL))
);
CREATE UNIQUE INDEX slack_subscriptions_channel_idx ON slack_subscriptions (org_id, coalesce(app_id, '00000000-0000-0000-0000-000000000000'::uuid), channel_id)
    WHERE channel_id <> '';
CREATE UNIQUE INDEX slack_subscriptions_user_idx ON slack_subscriptions (org_id, coalesce(app_id, '00000000-0000-0000-0000-000000000000'::uuid), user_id)
    WHERE user_id IS NOT NULL;
