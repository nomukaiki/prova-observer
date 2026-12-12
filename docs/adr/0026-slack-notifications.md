# 0026. Slack notifications for new proofs and new applications

Status: Accepted (2026-12-12)

## Context
People want to hear about new proofs where they already work, without watching Prova. Some
want a whole channel told, some only themselves, and what they care about is one application
rather than the whole team. A distribution hosting many teams (Prova Cloud) runs one shared
Slack app for all of them, as it does with the GitHub App (ADR 0021).

## Decision
- **One workspace per team, connected with Add to Slack.** A team admin opens
  `/slack/install`; Prova sends them to Slack's OAuth v2 page with a state signed like the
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
- **Subscriptions are per application.** Each application's settings have a Slack section:
  channels and people that hear about its new proofs. The team's own list (Settings > Slack)
  hears about new applications, including ones an agent creates by naming them on a proof.
  Editors of an application add channels and other people (team admins for the team's list);
  anyone who can see it adds or removes themselves. People are matched to Slack by their
  e-mail address and messaged directly by the bot. A private channel needs the bot invited.
- **Delivery by the worker.** A new proof queues a `slack_event` job a minute later (so the
  agent has attached evidence); a new application at once. The job finds the subscriptions and
  queues one `slack_post` per channel or person, so a failure is retried for that target only.
  People are skipped when they left the team or cannot see a restricted application
  (ADR 0018). Archived or deleted channels lose their subscriptions; a revoked token is logged.
- Messages carry the title, a short summary, status, author, pull requests and a link to the
  proof; never evidence (ADR 0016).
- Settings RPCs (`SlackService`) are for people only (admin scope); agents never manage Slack.

## Consequences
- Prova Cloud distributes one public Slack app; self-hosters create their own (docs/slack.md).
- Slack keeps the app installed after Disconnect revokes the token; a workspace admin removes
  it in Slack.
- People whose Prova and Slack addresses differ cannot get direct messages yet.
