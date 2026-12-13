# 0034. A distribution's invitations and join links in Settings

Status: Accepted (2026-12-13)

## Context
A distribution that hosts many teams signs people in on its own account service
(`api.Options.AccountURL`), so the engine's invitations never apply there and Settings > People
sent admins to the account site to invite people. Joao decided (2026-12-13) that everything
about a team (name and address, people, their roles, usage) is managed in the team itself,
under Settings, and that the account site is only about the person: their teams, invites and
profile. He also asked for one shareable link that lets colleagues with the team's e-mail
domain join on their own.

## Decision
- `api.Options.Invitations` lets a distribution take over the team's invitations: `List`,
  `Create` (returns a link to send, shown once in `CreateInvitationResponse.link`) and
  `Revoke`. With it set, Settings > People shows Add users (e-mail, Admin) even though
  `AccountURL` is set (`GetMeResponse.team_invitations`).
- Optional `GetJoinLink` / `SetJoinLink` add a team join link
  (`AccessService.GetJoinLink`, `SetJoinLink`; `GetMeResponse.join_links`): anyone who signs
  in through it with a verified address at one of its allowed domains joins as a member.
  Admins edit the domains (`SetJoinLinkRequest.domains` with `keep_address`, so the address
  stays); turning it on without `keep_address` gives it a new address. The distribution
  decides the first domain, which domains are allowed, and when a link is not possible
  (`unavailable_reason`).
- Both RPCs are team-admin only (`ScopeAdmin` plus owner role); only people, not agents or
  tokens, use the hook.
- The person's menu (ADR 0033) shows the team name and, for admins, an "Admin" link to the
  team's Settings (Joao's review, 2026-12-13: no role label in the menu; adding people is in
  Settings).

## Consequences
- The engine's own invitation table stays for single-team deployments.
- Roles stay as before: admins (owners) change team settings and people; members do not.
