# 0042. Sancho monitoring per team (Settings > Sancho)

Status: Accepted (2026-12-16)

## Context
ADR 0008 monitors the MCP server with the Sancho SDK, configured only by the operator's
environment (`SANCHO_TOKEN`, `SANCHO_ENDPOINT`). That has two gaps: nothing is sent unless the
operator edits the deployment's environment (the hosted service ran for a week without it),
and teams on a shared deployment cannot see how their own agents use Prova. The owner asked
(2026-12-16) for Sancho to be included by default and turned on from a tab in team Settings.

## Decision
- **Always built in.** The SDK is part of the MCP server; a team turns it on without any
  deployment change.
- **Settings > Sancho.** Team admins switch "Send this team's MCP usage to Sancho" on and
  paste an ingest token of a Sancho server (`AccessService.Get/Set/DisconnectMonitoring`,
  table `team_monitoring`). The collector defaults to https://app.sancho.observer
  (`PROVA_SANCHO_DEFAULT_ENDPOINT`); a self-hosted Sancho can be named instead. Members see
  whether it is on. The switch turns it off and on again without the token.
- **Checked before saving.** Turning it on sends an empty batch to the collector, which
  authenticates the token and stores nothing; a refused token or an unreachable address is
  shown at once instead of silently sending nothing.
- **Token at rest.** Sealed with AES-256-GCM under a key derived from `PROVA_SIGNING_KEY`;
  only its public prefix (`sancho_<id>`) comes back to the browser. Changing the signing key
  means pasting the token again.
- **MCP server.** After token exchange it knows the request's team, reads the team's
  connection from the API at `GET /oauth/mcp/monitoring?team=` (authenticated as the token
  exchange client, never served to anyone else), keeps it for 30 seconds and reports through
  a Sancho client of the team's own, next to the operator's client. Every SDK option is set
  explicitly so the operator's `SANCHO_*` environment never applies to a team's client.
- **Same privacy as ADR 0008.** Payload capture off in code; agent and team ids hashed with
  a random salt per team (kept when the token changes); no catalog watcher.
- **Usage only.** Since SDK 0.3.1 a Sancho server can also switch on questions to agents and a
  rating tool from its own settings. Teams' clients have that turned off in code, so connecting
  Sancho never changes what a team's agents see. The operator's client follows its Sancho
  settings, where both are off by default; payload capture stays off in code for both.
- **No private networks.** Team endpoints must be https and are reached through a client
  that refuses private, loopback and link-local addresses after DNS resolution and follows
  no redirects. `PROVA_SANCHO_ALLOW_PRIVATE_ENDPOINTS` lifts that for local development.
- The operator's environment variables keep working as before (all teams, to the operator's
  server).

## Consequences
A team is one switch and one token away from MCP analytics; on the hosted service each team
can send its usage to its own Sancho server. The API serves the plaintext token to the MCP
server, so the MCP client secret now also guards teams' Sancho tokens. Turning it off takes
effect within 30 seconds.
