# Architecture

Prova has four processes, one database and one object store.

| Process | Role | Exposed |
|---|---|---|
| `api` | Public origin: web UI, Connect API (`/api`), tus uploads (`/uploads`), signed evidence downloads (`/blobs`), OAuth (`/oauth`, `/.well-known`), browser sign-in (`/auth`), onboarding (`/setup`), GitHub webhook, Add to Slack (`/slack`), reverse proxy to `mcp` at `/mcp` | yes |
| `mcp` | MCP server (streamable HTTP, stateless). Exchanges the caller's token and calls the API | through `api` only |
| `worker` | Jobs from the `jobs` table: PR metadata sync, PR comment, PR proof check (UI paths without a proof), hourly storage snapshot, cleanup | no |
| `migrate` | Applies the Postgres schema, then exits | no |

```
agent ─MCP─▶ api /mcp ─proxy─▶ mcp ─token exchange─▶ api /oauth/token
                                 └─Connect (as the agent)─▶ api /api
```

## Data model

```
organizations (one per deployment in the engine; "team")
├── memberships ── users (OIDC identities; first sign-in becomes owner, others are invited)
├── team_invitations (by e-mail address, sent by owners)
├── agents (MCP clients: token or OAuth; sponsored by a user)
├── api_tokens, trust_policies (CI)
├── repositories ── pull_requests ── pr_comments
└── proofs ── proof_steps
          ├── proof_links (repository, optional pull request, commit)
          └── evidence (kind, data_source, storage key | text | HTTP JSON) ── uploads
usage_daily (storage per day, app and evidence kind; ADR 0019)
jobs, audit_log, sessions, oauth_clients, oauth_codes, oauth_tokens
```

- A **proof** is one test scenario: title, summary, preconditions, ordered steps (action,
  expected, actual, status), expected and actual result, status (draft, passed, failed,
  blocked), environment (local, preview with URL, CI), commit and author.
- **Evidence** belongs to a proof and optionally a step: screenshot, video, HTTP exchange,
  log, note or file. Binary evidence lives in the object store under
  `<team>/<proof>/<evidence>`; notes, logs sent as text and HTTP exchanges live in Postgres.
  Videos carry step markers (where each step starts) that the video viewer shows on its
  timeline, and subtitles that explain it, shown under the picture (ADR 0061); comments on a
  video cover a stretch of it (ADR 0041).
- `data_source` is `synthetic`, `production` or unspecified. A proof is
  **non-production** only when it has evidence and all of it is synthetic; otherwise it
  is **possibly sensitive**. This is computed on read, never stored.

## API

`proto/prova/v1` defines the Connect services served under `/api`, reachable with gRPC,
gRPC-Web or JSON over HTTP:

- `ProofService` — create, update, set status (returns warnings), get, list (with screenshot previews), delete to the trash, restore or delete for good (author, their agent's sponsor or a team admin; ADR 0013, ADR 0022), move to an app, list apps. Lists filter by folder: inbox, merged, closed, archived (merged or closed) or deleted. In an application without a repository, a proof without a pull request is archived by its review: approved, or replaced by a newer proof (ADR 0055).
- `ApplicationService` — the team's applications (ADR 0017): list, get (with setup text), create, update (rename, automation), merge, delete, and assign repositories. Repositories report how Prova follows their pull requests. Applications can be restricted to members, viewers or editors (ADR 0018). An application can have no repository (`without_repository`, ADR 0055): its proofs name a `version` instead of a commit, and its setup text asks for a review instead of a pull request.
  Its owners and reviewers (`app_people`), the people asked by name (`proof_reviewers`) and each
  reviewer's verdict (`proof_votes`) decide when a proof has its own verdict (ADR 0056).
  Its approved, shipped proofs are its regression checks: `ListRegressionChecks` works them out
  when read, and `proof_regressions` holds what happened to them on later proofs (ADR 0058).
- `EvidenceService` — inline evidence up to 8 MiB, `CreateUpload` for resumable uploads,
  get, delete.
- `RepositoryService` — repositories, link/unlink pull requests, pull request views.
- `UsageService` — storage now, its daily history, breakdowns (application, evidence type,
  repository, age, largest proofs) and proof activity, for the applications the caller sees
  (ADR 0019).
- `EventService` — the events switch, and events for MCP clients (ADR 0051).
- `AccessService` — current identity, agents (MCP clients), API tokens, CI trust policies.

Every handler acts in the caller's team. A scope interceptor checks the method's scope
(`proofs:read`, `proofs:write`, `evidence:write`, `admin`); unclassified methods need
`admin`. Credentials limited to repositories (API tokens, CI policies) may only change
proofs linked to those repositories.

## Live updates

Database triggers send a Postgres notification (`prova_live`) with the team and a topic
(`proofs`, `comments`, `pulls`, `apps`, `agents`) whenever what the UI shows changes, from any
process. Each api process listens once (`pkg/live`) and streams the topics of the caller's team
to open pages over server-sent events at `GET /api/events`; pages reload through the API.
Events carry no ids or content (ADR 0025).

## Events for MCP clients

While a team has events on, database triggers also write reviews, comments and proofs ready for
review to `proof_events`, numbered per team. The MCP server offers them as the MCP events
extension: it answers `events/*` in front of the SDK by calling `EventService` as the agent.
Streams are long polls of `PollEvents`. Webhooks are posted by `events.Dispatcher` in the api
process, which checks the agent's access before every delivery. See [mcp-events.md](mcp-events.md)
and ADR 0051.

## Uploads and downloads

- `CreateUpload` creates the evidence item in state `uploading` and returns a tus URL and a
  single-purpose `prova_upl_` token. Clients send bytes with tus 1.0 core (`HEAD` for the
  offset, `PATCH` to append). Each `PATCH` is stored as one part, written whole or not at
  all, so an interrupted request is retried from the last offset. When the last byte
  arrives the parts are joined (GCS compose, or a file concatenation on disk), hashed, and
  the evidence becomes `ready`. The worker removes uploads that expire unfinished.
- Downloads go through `/blobs/{id}?exp=…&sig=…`, an HMAC-signed link valid for 15 minutes
  that the API mints whenever it returns evidence. The api streams the object with HTTP
  range support, so videos seek. Only images, video, plain text, JSON and PDF are shown
  inline; everything else downloads with a sandboxing CSP.
- Embed links, `/embed/{id}/{sig}.{ext}`, are long-lived (HMAC of the id, no expiry) and
  exist only for ready screenshots and videos flagged `synthetic`. Agents put them in the
  Proof section of pull request descriptions, where GitHub fetches images through its camo
  proxy without credentials. They stop working when the evidence is deleted, or for the
  whole deployment with `PROVA_EVIDENCE_EMBEDS=false` (ADR 0016).

## GitHub

The GitHub App (optional) is told about installations and pull request changes by webhook.
Linking a proof enqueues `sync_pr` (fetch title, state, head) and `pr_comment`. Comment jobs
are debounced for 30 seconds per pull request, so an agent adding evidence produces one
edit. The worker renders a table of the PR's proofs (status, environment, evidence count,
data flag, link) behind the marker `<!-- prova:summary -->`, skips unchanged bodies, edits
the existing comment or creates a new one. Comments never embed evidence. The comment
only exists where the App is installed, so agents also put a Proof section in the pull
request description (ADR 0016).

With the App's OAuth client configured, the web UI's *Install on GitHub* goes through
`/github/install` and GitHub returns to `/github/setup`, which links the installation to the
team named in a signed state once the person's own GitHub token shows they can see it
(ADR 0021). The button lives in Settings > GitHub; an admin of two teams can move an
installation between them (ADR 0035).

## Single origin

Everything a person or agent needs is on one origin (`PROVA_PUBLIC_URL`): the MCP endpoint
is `<origin>/mcp`, its OAuth metadata is `<origin>/.well-known/oauth-protected-resource/mcp`,
the API is `<origin>/api`. The api proxies `/mcp` to the mcp process and keeps the `Host`
header, so distributions can serve several teams on different hosts.

## Extension points

`pkg/api.Options` (`ResolveOrganization`, `PublicURLFor`, `InstallationOrg`, `Register`,
`Middleware`, `Interceptors`, `StorageQuota`), `pkg/mcpserver.Options.PublicURLFor`,
`pkg/worker.Options.PublicURLFor`, `pkg/migrations.PostgresSet` for extra schemas, and the
`blob.Store` interface. See [open-core.md](open-core.md).
