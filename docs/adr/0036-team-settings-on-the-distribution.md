# 0036. Distributions manage teams outside the team; deleting a team

Status: Accepted (2026-12-14)

## Context
Joao asked (2026-12-14) that team admins can delete a team, removing its address, its
storage and everything else, behind a clearly marked danger area with controls against
mistakes. Reviewing it, he asked that renaming, moving and deleting a team live in the
admin area of team management (prova-cloud's account site), and that the team's own
Settings > Team become simple: read-only details. This supersedes the part of ADR 0032 that
has distributions edit name and address in Settings > Team.

## Decision
- **`api.Options.TeamSettingsURL`** names where a team is managed. When set,
  `GetMeResponse.team_settings_url` carries it, Settings > Team shows the name, address and
  the person's role read-only, admins get a *Manage team* link there, and `UpdateTeam` answers
  `failed_precondition`. Unset (a single-team deployment), Settings > Team edits the name as
  before.
- **`api.Options.TeamIconURL`** gives the team's square logo, which the distribution stores
  and serves (admins upload it where they manage the team). `GetMeResponse.team_icon_url`
  carries it; the top bar shows it beside the team's name, and Settings > Team shows it.
- **Deleting is the distribution's**, since only a distribution hosts more than one team.
  The engine gives it the parts that touch engine data:
  - `store.TeamContents`: what a team holds (proofs, evidence bytes, applications, people,
    MCP clients, API tokens, repositories, GitHub accounts, Slack workspace), for a
    confirmation that names what goes.
  - `store.DeleteOrg`: one transaction deletes the `organizations` row (every team table
    cascades: proofs, evidence rows, applications, comments, memberships, sessions, agents,
    OAuth grants, API tokens, repositories, GitHub links, Slack, invitations, usage, audit
    log; user rows stay) and queues a `purge_team_objects` job, so stored objects go only if
    the team did and a restart does not lose the job.
  - The worker deletes every object under `<team id>/` through the optional
    `blob.PrefixDeleter` (local disk and GCS implement it).

## Consequences
- The engine has no delete button: a single-team deployment keeps its one team.
- The safeguards (who may delete, typed confirmation, the address afterwards) are the
  distribution's; prova-cloud ADR 0008 describes them.
