# 0032. Team admins rename their team and change its address

Status: Accepted (2026-12-13)

## Context
A team's name was fixed when the team was created, and on a distribution that gives each
team its own address (prova-cloud: `<slug>.prova.observer`) so was the address. Joao asked
that a team's admin can edit both.

## Decision
- **`AccessService.UpdateTeam`** takes a new name and, optionally, a new address label.
  Team owners (admins) only, people only (admin scope, ADR 0012); it acts in the caller's
  team. Names are 1 to 100 characters. An empty field keeps the current value.
- **Addresses belong to the distribution.** The engine serves one team and has no
  addresses. `api.Options.TeamAddress` (prefix, suffix, how many days an old address keeps
  forwarding, and `Change`) turns them on: `GetMe` then returns `team_address`, and
  `UpdateTeam` calls `Change`, which validates the label, keeps it unique and does whatever
  moving the team needs. Its `*connect.Error` reaches the person as it is. The address
  changes before the name, so a refused address changes nothing.
- **Settings > Team** (single-team deployments only; a distribution with an account site,
  `AccountURL`, manages the team there and Settings keeps to day-to-day work, per Joao
  2026-12-13) shows the name (and the address where there is one). Admins edit them;
  others read them. Changing the address asks first, says where people and MCP clients go
  and how long the old address keeps working, then moves the browser to the new origin, where
  the distribution signs the person in again.

## Consequences
- A single-team deployment can rename its team; nothing else changes.
- Links, MCP client URLs and OAuth grants that embed an old address are the distribution's
  concern (prova-cloud ADR 0006).
