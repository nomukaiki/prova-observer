# 0010. Hooks for sign-in on a separate account origin

Status: Accepted (2026-12-05)

## Context
prova-cloud hosts many teams on one deployment, each on its own subdomain
(`acme.prova.observer`), with invite-only accounts that can belong to many teams. OIDC
providers such as Google do not accept wildcard redirect URIs, so people sign in once on
an account origin (`app.prova.observer`) and are handed to a team's origin from there.
The engine's sign-in signs people in on the team's own origin and makes everyone who signs
in a member, which suits one team per deployment only (ADR 0002).

## Decision
Additive hooks; the single-team engine behaves as before:

- `auth.SessionsOptions.SignInURL`: sign-in happens elsewhere. `/auth/login` redirects
  there, `/auth/callback` is not served and no OIDC client is needed on the team origin.
- `auth.Sessions.Start`: issues a team session for a person the caller has identified
  (for example with a one-time code from the account origin). It refuses people who are
  not members of the team.
- `store`: `GetOrgBySlug`, `CreateOrg` (with its owner, `ErrSlugTaken`), `AddMember`,
  `ListUserOrgs`, `DeleteUserSessions`.
- `api.Options.AccountURL`, returned by `GetMe` as `account_url`: the web UI turns the team
  name into a *switch team* link and shows *Invite people* when it is set.

Sessions stay bound to one team and one origin (`__Host-` cookies), so a page on one team's
subdomain can never act in another team.

## Consequences
Invites, team creation, reserved names and the account pages live in prova-cloud. The
engine has no notion of invites.
