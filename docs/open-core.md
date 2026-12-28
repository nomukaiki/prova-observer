# Open core: engine and hosted service

This repository is the **engine**: everything a team needs to run Prova for itself. It
serves **one team per deployment**: there is no sign-up, no team names or subdomains and no
team switcher. The team is created on first start (`PROVA_TEAM_NAME`); the first person to
sign in becomes its owner, and admins invite everyone else (ADR 0012). `org_id` exists in every table so the same code can serve many
teams in a distribution.

The hosted service at prova.observer is built from the private **prova-cloud** repository,
which imports this module and adds:

- the website, sign-up and onboarding of new teams;
- team names that become subdomains (`acme.prova.observer`, MCP at
  `acme.prova.observer/mcp`), all teams on one shared deployment;
- plan limits and billing.

## Extension points it uses

| Hook | Engine default | Distribution |
|---|---|---|
| `api.Options.ResolveOrganization` | the deployment's team | team from the `Host` subdomain |
| `api.Options.PublicURLFor`, `mcpserver.Options.PublicURLFor`, `worker.Options.PublicURLFor` | `PROVA_PUBLIC_URL` | `https://<team>.prova.observer` |
| `api.Options.InstallationOrg` | the deployment's team | `store.ErrNotFound`: only the install button links installations (ADR 0021) |
| `slack.App.RedirectURL` | `PROVA_PUBLIC_URL/slack/oauth` | the shared Slack app's one redirect URL on the account host; the team comes from the signed state (ADR 0026) |
| `api.Options.Register`, `Middleware`, `Interceptors` | none | sign-up routes, plan limits |
| `api.Options.StorageQuota`, `store.TeamStorageBytes` | no limit | the plan's storage limit on the Usage page, and enforcing it (ADR 0019) |
| `auth.SessionsOptions.SignInURL`, `auth.Sessions.Start` | OIDC sign-in on the team's origin | sign-in on the account origin, one-time handoff to the team's subdomain (ADR 0010) |
| `api.Options.Live` (`live.NewHub`, run with `Hub.Run`) | the engine's api runs one | the same; nil turns live updates off (ADR 0025) |
| `api.Options.Events` (`events.NewDispatcher`, run with `Dispatcher.Run`) | the engine's api runs one | one with `PublicURLFor`; nil means MCP clients get no events (ADR 0051) |
| `api.Options.Lupa` | nil: no analytics | usage analytics in the web UI, with the host's own Lupa (ADR 0059) |
| `api.Options.AccountURL` | empty | account origin: switch team, invite people |
| `store.CreateOrg`, `GetOrgBySlug`, `AddMember`, `ListUserOrgs` | unused | team creation, invites, team list |
| `migrations.PostgresSet` | — | the distribution's own tables, namespaced |
| `blob.Store` | local disk, GCS | any |

Changes that only a hosted service needs belong in prova-cloud. If prova-cloud needs a new
hook, add it here as an additive, documented option.
