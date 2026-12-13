# 0033. A menu under the person's name

Status: Accepted; the role line and Add users changed in ADR 0034 (2026-12-13)

## Context
The top bar showed the person's e-mail address and a Sign out button. A distribution that
hosts many teams linked back to its account site only through the team name and "Invite
people", so people who are in several teams, or want to create one, had no obvious way to get
there. Organisations above teams were considered and dropped: a team, with its own address,
stays the only level.

## Decision
- The person's name at the top right opens a menu: name and e-mail, their role in this team
  (Admin or Member) and the team, then a distribution's additions, then Sign out.
- `api.Options.AccountMenu(ctx, team, user)` returns those additions: the teams the person is
  in (the menu lists them under "Switch team" when there is more than one) and ordered links
  such as Create a team and Invites, and optionally one `TopLink` shown in the top bar too
  (hosted Prova shows Invite people there while a team is new). When the distribution sets a
  menu, the top bar shows only that link; otherwise it keeps its old Invite people link.
  Nil, or a nil result, adds nothing.
- `GetMeResponse.account_menu` (field 15) carries them for people only; agents and tokens get
  none. Field 14 is `team_address` (ADR 0032).

## Consequences
- Additive and wire-compatible: a single-team deployment gets the menu with the person, role
  and Sign out.
- A distribution should keep the hook cheap; GetMe runs on every page load.
