# 0053. Pause people whose roles were not confirmed recently

Status: Accepted (2026-12-22)
Extends ADR 0050 and 0052. Part 3 of ADR 0050.

## Context
Roles from the identity provider are read at sign-in only (ADR 0050). Someone who loses their
role, or their account, and never signs in again keeps their Prova session for up to
`PROVA_SESSION_TTL`, and their MCP clients and API tokens for as long as those last. The
provider cannot be asked in between: Prova keeps no refresh token for it, and SCIM is out of
scope.

## Decision
- **`PROVA_OIDC_ROLES_MAX_AGE`**, a duration such as `12h`, at least `5m`. It is off by default,
  and needs `PROVA_OIDC_ROLES_CLAIM`. An invalid value stops the api.
- When the provider last confirmed someone's roles longer ago than that
  (`memberships.roles_confirmed_at`), or never, that person is **paused**: Prova treats their
  credentials as if they were not a member. Signing in confirms the roles and ends the pause,
  or removes them when they have no role left.
- **Paused, not revoked.** No row changes, so the same session, agent tokens, API tokens and
  OAuth grants work again. A refresh token presented during the pause is refused before it is
  used up; otherwise a retry would count as reuse and revoke the grant.
- **One place decides**: `store.Store.RolesMaxAge`, which `auth.NewSessions` sets from the roles
  settings. `Store.Role` and `Store.ActiveAgent` apply it on every request, and everything that
  acts for a person goes through them: sessions, agent tokens, API tokens, exchanged tokens, and
  the token endpoint's code, refresh, exchange and Claude auto-connect grants.
- **Event webhooks wait** (ADR 0051). Nobody presents a credential for those, so the delivery
  queries check the pause themselves. The subscription stays, and what happened meanwhile is
  delivered after the next sign-in, unless the subscription or the event expired first. Event
  streams and polling end like any other request.
- **Not affected**: the operator, CI workloads, and clients and tokens the operator made. They
  have no person whose roles could be confirmed.
- Settings > People and > MCP clients show who and what is paused (`Member.paused`,
  `Agent.paused`).

## Consequences
- An agent that runs unattended stops when its person has not signed in for that long. Choose
  a duration longer than a weekend for those, or let the operator make the client.
- Members from before the roles settings were turned on are paused at once until they sign in.
  This closes the gap ADR 0050 left for people who never come back.
- MCP clients see an expired sign-in (`invalid_grant`) and open the browser again, which also
  confirms the roles.
- Open pages stop getting live updates within 15 minutes, when their stream reconnects.
