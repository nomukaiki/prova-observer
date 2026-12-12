# Slack notifications

Prova can post to Slack when a proof is published, reviewed or commented on in an
application, and when a new application appears ([ADR 0026](adr/0026-slack-notifications.md)). Prova Cloud has this set
up; on your own deployment, create a Slack app once:

1. Open <https://api.slack.com/apps>, **Create New App** > **From an app manifest**, pick a
   workspace for development and paste the manifest below, with your Prova address in place
   of `prova.example.com`.
2. On **Basic Information**, copy the **Client ID** and **Client Secret** into Prova's
   environment and restart the api and the worker:

   ```sh
   PROVA_SLACK_CLIENT_ID=...
   PROVA_SLACK_CLIENT_SECRET=...
   ```

3. To connect workspaces other than the one you created the app in, turn on **Manage
   Distribution** > **Activate Public Distribution** (no Slack Marketplace listing needed).
4. In Prova, a team admin opens **Settings > Slack** and presses **Add to Slack**.

```yaml
display_information:
  name: Prova
  description: Notifications about new proofs and applications in Prova
  background_color: "#5b3df5"
features:
  app_home:
    home_tab_enabled: false
    messages_tab_enabled: true
    messages_tab_read_only_enabled: true
  bot_user:
    display_name: Prova
    always_online: false
oauth_config:
  redirect_urls:
    - https://prova.example.com/slack/oauth
  scopes:
    bot:
      - chat:write
      - chat:write.public
      - channels:read
      - groups:read
      - im:write
      - users:read
      - users:read.email
settings:
  org_deploy_enabled: false
  socket_mode_enabled: false
  token_rotation_enabled: false
```

Then, for each application, its **Slack** section lists the channels and people that hear
about it, each with the notifications it gets: **New proofs**, **Reviews** (approved, sent
back, rejected) and **Comments**. Anyone who can see the application can turn on direct
messages for themselves; its editors add channels and other people. **Settings > Slack**
holds the connection and lists who hears about new applications. For a private channel, invite the app first (`/invite @Prova`).
A channel or person added gets a short hello from Prova at once, so you can see it works. Prova
only posts these notifications: it does not answer mentions or messages.

| Variable | |
|---|---|
| `PROVA_SLACK_CLIENT_ID`, `PROVA_SLACK_CLIENT_SECRET` | the app's OAuth client; api and worker. The secret also seals stored tokens: changing it means connecting Slack again |
| `PROVA_SLACK_REDIRECT_URL` | the redirect URL, when it is not `PROVA_PUBLIC_URL/slack/oauth` |
| `PROVA_SLACK_URL` | another Slack, e.g. `https://slack-gov.com` for GovSlack |
