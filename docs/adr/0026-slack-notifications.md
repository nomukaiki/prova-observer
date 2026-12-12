# 0026. Slack notifications for proofs, reviews and comments

Status: Accepted (2026-12-12; amended the same day: channels only, no new-applications list)

## Context
People want to hear about new proofs where they already work, without watching Prova. Some
want a whole channel told, some only themselves, and what they care about is one application
rather than the whole team. A distribution hosting many teams (Prova Cloud) runs one shared
Slack app for all of them, as it does with the GitHub App (ADR 0021).

## Decision
- **One workspace per team, connected with Add to Slack.** A team admin opens
  `/slack/install` from Settings; Prova sends them to Slack's OAuth v2 page with a state signed like the
  GitHub install state (team, person, origin, page to return to; an hour), purpose-bound so a
  GitHub state is refused. Slack returns to the app's redirect URL, `/slack/oauth`, which
  takes the team from the state, checks the person is still its admin, exchanges the code for
  the workspace's bot token and stores it. A distribution sets `slack.App.RedirectURL` to serve
  the callback on one host. Connecting another workspace drops the old subscriptions.
- **Bot scopes:** `chat:write`, `chat:write.public` (post in public channels without joining),
  `channels:read`, `groups:read` (pick channels), `users:read`, `users:read.email` (find people
  by e-mail address), `im:write` (direct messages). No events, no slash commands.
- **The token is sealed** with AES-256-GCM under a key derived from the app's client secret, so
  a copy of the database alone cannot post. Rotating the secret means connecting again.
- **The connection is team-wide, in Settings > Slack** (team admins): connect, see the
  workspace, disconnect. Applications never connect Slack themselves.
- **Per application: which channels, and which notifications.** Each application's Slack
  section lists channels, and each gets any of *New proofs*, *Reviews* (approved, sent back,
  rejected) and *Comments* (review comments and replies); a new one gets new proofs. Editors
  of an application add, change and remove its channels. A private channel needs the bot
  invited.
- **Settings > Slack** shows the connection and, read-only, every application the person can
  see that posts to Slack: its channels and their notifications, with a link to edit them.
- **No direct messages and no new-applications list** (amended). Both were in the first
  version: people found "Notify me" unclear, and a team-wide list in Settings looked like the
  place to set Slack up while it only heard about new applications. Old subscriptions of
  either kind are kept in the database but neither shown nor sent to; the store keeps
  `user_id` so personal notification settings can come back later, per person.
- **Adding a channel says hello.** Prova posts a short message there at once ("Prova will
  post new proofs in Checkout in this channel"), before saving the subscription, so people
  see it works and a refusal shows in the settings instead of as silence. The bot does not
  answer mentions or messages.
- **Delivery by the worker.** A new proof queues a `slack_event` job a minute later (so the
  agent has attached evidence), a review 15 seconds later (a verdict changed straight back is
  sent once), a comment at once. The job finds the subscriptions and queues one `slack_post`
  per channel, so a failure is retried for that channel only. Archived or deleted channels
  lose their subscriptions; a revoked token is logged.
- Messages carry the title, a short summary, status, author, pull requests and a link to the
  proof (a comment's link opens that comment); never evidence (ADR 0016).
- Settings RPCs (`SlackService`) are for people only (admin scope); agents never manage Slack.

## Consequences
- Prova Cloud distributes one public Slack app; self-hosters create their own (docs/slack.md).
- Slack keeps the app installed after Disconnect revokes the token; a workspace admin removes
  it in Slack.
- People whose Prova and Slack addresses differ cannot get direct messages yet.
