# 0036. Team admins delete their team

Status: Accepted (2026-12-14)

## Context
Joao asked (2026-12-14) that a team's admin can delete the team from Settings, removing its
address, its storage and everything else, from a clearly marked danger area with controls
against doing it by mistake. The engine serves one team per deployment; a distribution that
hosts many (prova-cloud) needs a way to end one.

## Decision
- **`AccessService.DeleteTeam`** deletes the caller's team for good. People who are team
  owners (admins) only: not members, agents, API tokens or the operator token (admin scope,
  ADR 0012, plus a role check in `team_delete.go`).
- **Distribution only.** `api.Options.TeamDeletion` turns it on (`GetMeResponse.team_deletion`
  tells the UI). Without it the RPC answers `failed_precondition` and Settings shows nothing:
  a single-team deployment keeps its one team.
- **Safeguards.** Settings > Team ends with a *Danger zone*. Its button only opens a dialog
  that lists what goes, with numbers from `PreviewTeamDeletion` (proofs and evidence size,
  applications, people, MCP clients and API tokens, GitHub and Slack, the address). Delete
  stays off until the admin types the team's address (its name where teams have no address)
  and ticks "I understand". The server checks the typed text again, so no stray request
  deletes a team.
- **What goes.** One transaction deletes the `organizations` row; every team table cascades
  from it (proofs, evidence rows, applications, comments, memberships, sessions, agents,
  OAuth grants, API tokens, repositories, GitHub installation links, Slack, invitations,
  usage, audit log). People's user rows stay: they may be in other teams. The Slack bot token
  is revoked first (best effort, as in Disconnect). The GitHub App stays installed on the
  GitHub account until someone uninstalls it there; webhooks for it are ignored.
- **Stored objects.** Evidence keys start with the team id. The same transaction queues a
  `purge_team_objects` job; the worker deletes everything under `<team id>/` through the
  optional `blob.PrefixDeleter` (local disk and GCS implement it), so objects go only if the
  team did, and a restart does not lose the job.
- **Hooks.** `TeamDeletion.Before` runs before the deletion (prova-cloud holds the address,
  ADR 0008 there) and can refuse; `After` runs once it is gone (caches). The deletion is
  logged in the server log, since the team's audit log goes with it. The web UI then goes to
  `TeamDeletion.RedirectURL`.

## Consequences
- There is no undo and no grace period: Joao asked for deletion, and the confirmation carries
  the weight. A soft delete could be added later behind the same RPC.
- No re-authentication: on prova-cloud signing in again is silent (the account session
  signs the person in), so it would add a step without proving anything.
