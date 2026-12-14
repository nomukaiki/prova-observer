# 0032. Team admins rename their team and change its address

Status: Accepted (2026-12-13); editing in Settings > Team on distributions superseded by 0036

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
- **Settings > Team** shows the name (and the address where there is one). Admins edit them;
  others read them. Changing the address moves the browser to the new origin afterwards,
  where the distribution signs the person in again. With `ForwardDays` 0 (prova-cloud: the
  old address stops working at once, Joao 2026-12-13) a move is deliberately disruptive: a
  warning lists what breaks (links, connected MCP clients, everyone signs in again) and the
  admin types the new address before the red *Move team* button works. With forwarding it
  asks in a plain confirmation.

## Consequences
- A single-team deployment can rename its team; nothing else changes.
- Links, MCP client URLs and OAuth grants that embed an old address are the distribution's
  concern (prova-cloud ADR 0006).
