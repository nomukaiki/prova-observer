# 0050. Roles from the identity provider

Status: Accepted (2026-12-22). Part 1 is implemented with this ADR; parts 2 and 3 follow in their own pull requests.
Extends ADR 0012, 0018 and 0043.

## Context
Teams that run Prova themselves often manage access to every application in one place: the
identity provider gives people roles or groups, and applications follow. Prova read only the
name and e-mail address from the ID token. Team roles were given in Prova (ADR 0012), and
access to a restricted application person by person (ADR 0018), so taking someone's role
away in the provider changed nothing in Prova.

This belongs in the engine: it is about one team's sign-in, uses only standard OpenID
Connect, and nothing in it needs several teams, sign-up or billing (docs/open-core.md). A
distribution that signs people in itself (`SessionsOptions.SignInURL`) is unaffected and
cannot turn it on.

## Decision, part 1: map claims to roles
- **Settings.** `PROVA_OIDC_ROLES_CLAIM` (a JSON Pointer) turns it on, with
  `PROVA_OIDC_ROLE_MAP`, `PROVA_OIDC_ROLES_SOURCE` (`id_token`, `userinfo` or
  `access_token`) and `PROVA_OIDC_SCOPES`. `docs/auth.md` describes them. A wrong or
  incomplete setting stops the api at startup, including a map that admits nobody. Without
  the settings, sign-in runs the same code as before (`store.Admit`).
- **Admission** (`store.AdmitProvider`). The claim must give a team role (`owner` or
  `member`). Invitations, `PROVA_ALLOWED_DOMAINS` and "the first person becomes owner" do not
  apply. An application role alone does not admit anyone. The verified e-mail check stays.
- **Every sign-in syncs, both ways,** in one transaction with its audit entries (actor
  `system`/`oidc`, old and new role). The highest matching role wins for the team and for each
  application. A member without a team role is removed exactly as an admin would remove them:
  sessions, MCP clients and API tokens end.
- **The last owner** can be lowered or removed by the provider, with a warning in the log. The
  guard stays for changes made in Prova.
- **No roles and unreadable roles are different.** Providers leave the claim out for people
  who have no roles, so a missing claim means none, and removes a member. A claim that is
  there with the wrong shape, one Microsoft Entra ID left out because the person is in too
  many groups, a failed userinfo request or an access token that does not verify says nothing
  about the person: sign-in is refused and *nothing changes*. Removal revokes credentials for
  good, so a mistake in the provider's settings must not do it to everyone who signs in.
- **Access tokens** must be JWTs with a valid signature, issuer and expiry, issued to this
  client: `azp`, `client_id` or Okta's `cid` is there, and each one that is names it. When the
  ID token has `at_hash`, it must match. The two tokens' `sub` are not compared, since a
  provider may use another subject in access tokens; both come from the same token response.
  For userinfo the `sub` must be the ID token's.
- **Application roles** have a source (`app_members.source`: `manual` or `oidc`). Sign-in
  changes only `oidc` rows; saving an application's access changes only `manual` ones. The
  higher role applies. `Application.provider_members` lists the provider's people apart from
  `members`: in one list, a client that sends back what it read would turn a mapped role into
  a permanent one. For the same reason an editor by the provider who restricts an application
  gets no second role. If the settings are removed later, the remaining `oidc` rows are shown
  and saved as ordinary members, so none is left that nobody can see.
- **Applications are named, not created.** A name the team does not have is logged. Renaming
  an application means changing the map too; until then its mapped people lose access when
  they next sign in.
- **In Prova,** inviting people and `SetMemberRole` answer `failed_precondition`; removing
  someone still works, at once, and lasts until they sign in with a role again. Settings >
  People says where roles come from and marks people whose role the provider has not given
  yet (`memberships.roles_confirmed_at`).

### Limits of part 1
Roles are read at sign-in only. Until a person signs in again they keep their session (14 days
by default, `PROVA_SESSION_TTL`), and their MCP clients and API tokens keep working. That
includes members from before the settings were turned on, and members of a previous provider,
who never sign in with the new one: remove those by hand. Part 3 closes this.

Microsoft Entra ID sends no `email_verified` claim in its ID tokens, and Prova has always
refused people whose address is not verified, so Entra sign-in needs a separate decision.

## Plan, part 2: permissions and more team roles
Named permissions on `auth.Principal`, one per RPC beside `procedureScopes` (an unlisted
method stays closed), and the fixed roles `viewer`, `reviewer`, `member` and `owner`. `GetMe`
returns the caller's permissions.

- An application role never adds to a team role, and reviewing on a restricted application
  keeps needing its editor role (ADR 0024). A team `reviewer` who is a `viewer` there reads and
  comments: whoever restricted the application chose who decides on it.
- The proposed table takes managing CI trust policies, and other people's MCP clients and API
  tokens, away from `member`. That changes existing teams, with or without the new settings, so
  it goes in its own pull request with a release note.

## Plan, part 3: agents and tokens follow the person
An agent's or API token's permissions are worked out per request as the overlap of its own and
its person's. `PROVA_OIDC_ROLES_MAX_AGE` pauses, without revoking, everyone whose
`roles_confirmed_at` is older. Besides sessions, agent tokens and API tokens, the check has to
cover Claude auto-connect (ADR 0040), which gives tokens to members without a Prova sign-in,
and the token endpoint's refresh and exchange grants. CI workloads and credentials without a
person are not affected.

## Consequences
- With the settings on, whoever manages the provider decides who is a team admin.
- Migration 0025 changes the primary key of `app_members`. While old and new api versions run
  side by side during an upgrade, saving an application's access on the old one fails.
- Not planned: SCIM, custom roles, more than one team per deployment.
