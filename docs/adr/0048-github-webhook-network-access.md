# 0048. Show where GitHub calls a self-hosted server

Status: Accepted (2026-12-19)

## Context
A self-hosted Prova runs its own GitHub App. GitHub sends the App's events (installations,
pull requests) to `<public URL>/github/webhook`. Deployments on an internal network often
block GitHub there, and nothing in Prova said so: installations never linked, repositories
stayed unconnected, and review hand-offs (ADR 0031) and the proof check silently did nothing.
The network team that opens the firewall needs the exact URL and a way to see it worked.

## Decision
- `GetGitHubAppResponse` gains `webhook_url` and `last_webhook_time`. Settings > GitHub shows
  a *Network access* section with the URL (copyable), whether and when the last event from
  GitHub arrived, and what to open: inbound HTTPS POST from GitHub's `hooks` addresses
  (api.github.com/meta) and outbound HTTPS to api.github.com.
- The webhook records its last delivery with a valid signature in a one-row table
  (`github_webhook_status`, written at most once a minute). It is deployment-wide because
  deliveries such as `ping` name no installation or team. Bad signatures are not recorded.
- Both fields are empty when `api.Options.InstallationOrg` is set: a hosting service that
  picks teams for installations runs the App itself, and its teams have nothing to open.

## Consequences
After opening the firewall, redelivering an event from the App's *Recent deliveries* shows
up in Settings straight away. Anyone who can open Settings > GitHub sees the URL; it is not a
secret (the webhook checks signatures).
