# <img src="docs/brand/mark.svg" alt="" width="36" height="36" align="top"> Prova

**Proofs that a change works, published by the AI agent that made it.**

Coding agents say "done". Prova lets them show it: an agent runs a test scenario, captures
evidence (screenshots, videos, API requests and responses, logs, notes) and publishes a
*proof* linked to the pull request, and adds a **Proof** section to the PR description
with each proof's result, its screenshots embedded and its videos linked. Reviewers open the
rest of the evidence in Prova.

- **MCP server** for agents: create proofs, attach evidence (resumable uploads for large
  files), link pull requests, set pass/fail.
- **Web UI** to browse proofs by repository and pull request, view screenshots, stream
  videos and read API exchanges.
- **Proof section** for pull request descriptions, returned by `set_proof_status` and
  `get_pull_request_section`: works on every repository, with or without the GitHub App.
- **GitHub App** (optional) that keeps one summary comment per pull request up to date.
- **PR workflow** per application or repository: agents open drafts that run no CI until a
  person marks them ready, optionally merging by themselves once checks pass; Prova can set the
  `PR_WORKFLOW` Actions variable CI follows, if you turn it on ([docs/pr-workflow.md](docs/pr-workflow.md)).
- **Slack notifications** (optional): each application picks Slack channels that hear about
  its new proofs, reviews and comments ([docs/slack.md](docs/slack.md)).
- **Agents are identities of their own.** Add an MCP client in the dashboard by name (for
  example "Claude") and get a token, or connect with OAuth. Agents act as bots sponsored
  by a person, never as the person.
- **CI** publishes with GitHub Actions OIDC (no stored secret) or an API token.
- **Data-source flags**: every evidence item says whether it is synthetic; anything else
  marks the proof "possibly sensitive".
- Runs anywhere: Docker Compose or the Helm chart, Postgres, local disk or any
  GCS-compatible object storage.

Prova is source-available under the [Functional Source License](LICENSE.md) (FSL-1.1-ALv2): run it for your own team, modify it and share it, but not offer it as a competing commercial service. Each release becomes Apache-2.0 two years later. One deployment serves one team.

## Quickstart

You need Docker with Compose.

```bash
git clone --branch v0.1.55 https://github.com/nomukaiki/prova-observer && cd prova-observer
make up                       # creates .env with fresh secrets, builds, starts on :8080
make seed AGENT=Claude        # demo proofs + an agent token and setup prompt
```

Open http://localhost:8080. Without sign-in configured Prova runs in open local mode (only
allowed on localhost). Set the token in your agent's environment and paste the printed
prompt into it; the prompt never contains the token. Or add the MCP server by hand:

```bash
export PROVA_TOKEN=prova_agt_...      # from make seed or Settings → Add MCP client
# single quotes: .mcp.json keeps the variable reference and Claude Code expands it at start-up
claude mcp add --transport http --scope project prova http://localhost:8080/mcp --header 'Authorization: Bearer ${PROVA_TOKEN}'
```

Then ask the agent to *prove the change in this branch's pull request*. The `prove_change`
MCP prompt and the [agent skill](skills/prova/SKILL.md) describe the flow.

### Make it automatic

Agents only publish proofs unprompted when something triggers them. Three layers do that:

- **The Claude Code plugin** ([plugins/prova](plugins/prova/README.md)): the skill, the MCP
  server, a session-start reminder and a hook that, before `gh pr create` or a GitHub MCP
  `create_pull_request`, checks whether UI paths changed without a proof at HEAD and
  reminds the agent (or blocks, if you choose).

  ```
  claude plugin marketplace add nomukaiki/prova-observer
  claude plugin install prova@prova --scope project   # commit .claude/settings.json
  ```

- **A standing rule** in `CLAUDE.md` / `AGENTS.md`: *Any change that affects UI or
  user-visible behaviour is not ready until a Prova proof is published and linked in the
  PR, with a Proof section in the PR description (proof links, screenshots and video).* The setup prompt adds it; so does `prova init`.
- **The GitHub App's check**: a *Prova proofs* check and a comment on pull requests that
  change UI paths without a proof ([docs/github-app.md](docs/github-app.md)).

UI paths default to common framework layouts; override them in `.prova.yml` at the
repository root (`proof_check: remind | block | off`, `ui_paths`, `extra_ui_paths`). See
[ADR 0014](docs/adr/0014-automatic-proofs.md).

Pin a [release tag](https://github.com/nomukaiki/prova-observer/releases) rather than `main`.
For a real deployment, set `PROVA_PUBLIC_URL`, Google sign-in (`PROVA_OIDC_*`) and,
optionally, the GitHub App; see [.env.example](.env.example) and
[docs/deployment.md](docs/deployment.md). The first person to sign in becomes the team's
admin and invites everyone else from Settings → People.

## How it fits together

```
 agent ──MCP──▶ /mcp ─┐                                   ┌─▶ Postgres
                      │  api (public origin)              │
 browser ─────▶ / ────┼─▶ UI · Connect API · tus uploads ─┼─▶ object storage (disk | GCS)
 CI (OIDC) ───▶ /api ─┘   signed evidence links · OAuth   │
                                       ▲                  └─▶ jobs ─▶ worker ─▶ GitHub comment
 GitHub ──webhook──────────────────────┘
```

The MCP server is a thin client of the API: it exchanges the agent's token for a
short-lived API token and calls the same API the UI and CLI use. See
[docs/architecture.md](docs/architecture.md).

## MCP tools

Each MCP client has roles, set under Settings > MCP clients: a **builder** publishes proofs,
a **reviewer** reviews proofs other clients built (it never reviews its own), or both. The
server lists only the tools of the client's roles and the API refuses the rest
([ADR 0043](docs/adr/0043-builder-and-reviewer-agents.md)). Builder tools are marked B,
reviewer tools R; the rest are for both.

| Tool | What it does |
|---|---|
| `create_proof` (B) | New proof: title, steps, expected/actual result, environment, linked PRs or, without a repository, a version; `supersedes` replaces a reviewed proof |
| `update_proof` (B) | Change text, steps, environment or commit (not once the proof is reviewed) |
| `set_proof_status` (B) | passed / failed / blocked / draft, with warnings about gaps |
| `add_evidence` (B) | Note, log, HTTP exchange, or a file up to 8 MiB (base64) |
| `start_upload` (B) | Resumable (tus) upload for large screenshots, videos, logs, files |
| `get_upload_status` (B) | Bytes received and readiness of an upload |
| `link_pull_request` (B) | Link or unlink a proof and a GitHub pull request |
| `list_proofs` | Proofs by repository, pull request, status or review (approved, changes requested, rejected, none) |
| `get_proof` | One proof with steps, links, evidence (15-minute download links), review and replacements |
| `connect_repository` (B) | Connect the repository to a Prova application at setup (never moves it from another app) |
| `list_applications` | The team's applications with their ids, repositories, and whether they work without one |
| `list_repositories` | Repositories with proofs and whether the GitHub App is installed |
| `list_comments` | A proof's review comments, with the screenshot and point each is pinned to |
| `reply_to_comment` | Reply to a comment thread, optionally resolving it |
| `resolve_comment` | Resolve or reopen a comment thread |
| `add_comment` | Start a comment thread, optionally pinned to a point on a screenshot, with a severity and category |
| `set_video_markers` (B) | Where each action starts in a video (videos need at least 2 markers) |
| `set_video_captions` (B) | The subtitles that explain a video: goal, next action, what to expect, what went wrong |
| `request_review` | Ask people by name to review a proof; each must approve before it is approved |
| `list_reviewers` | Who can review an application's proofs, and who is asked on every one |
| `wait_for_review` (B) | Wait up to 50 seconds for a reviewer's verdict on a proof |
| `view_evidence` | A screenshot (tall pages in parts, or a zoomed region) or video frames, as images |
| `review_proof` (R) | Approve, request changes or reject, with items: severity (blocker, major, minor) and category (flow, visual, copy, accessibility); in a review lane with its criteria |
| `list_review_lanes` | An app's review lanes (design, legal, anything the team names) with their criteria |
| `get_review_lane` | One lane with its full instructions: the brief a reviewer follows |
| `list_review_queue` (R) | Proofs waiting for your review, with the lanes you may still review in |

**Review lanes and review experts** (ADR 0044): an app's lanes each give a proof a verdict, and
the proof is approved once every required lane approves. A lane can be installed from a
review expert package on GitHub (`expert.yaml` + `SKILL.md`; see `docs/review-experts.md` and
the packages in `experts/`). `prova review --lane NAME [--watch]` runs a reviewer agent
headless (Claude Code by default, any agent with `--agent`), and `prova expert check DIR`
checks a package before you share it.

Also a `prova://proofs/{id}` resource, the builder's `prove_change`, `address_comments` and
`address_rejection` prompts and the reviewer's `review_proof` prompt.

**People in reviews** (ADR 0056): an application's People page names its owners and reviewers.
Reviewers are asked on every proof, and people or agents can ask someone by name for one proof.
Each person finds theirs under **Waiting for you**.

**Events** (beta): MCP clients that support the MCP events extension can subscribe to
`proof.reviewed`, `comment.created` and `proof.ready_for_review`, so an agent wakes up when one
happens. A team admin turns this on in Settings > MCP clients; see
[docs/mcp-events.md](docs/mcp-events.md).

## Repository layout

| Path | |
|---|---|
| `proto/` | API definition (protobuf, Connect/gRPC) — source of truth |
| `cmd/` | `api`, `mcp`, `worker`, `migrate`, `seed`, `prova` (CLI) |
| `experts/` | Review expert packages that install as review lanes |
| `pkg/` | Importable packages: store, api, mcpserver, auth, oauth, blob, github, worker, setup, proofcheck |
| `web/` | React + TypeScript UI |
| `skills/prova/` | Drop-in agent skill (also served at `/setup/skill.md`) |
| `plugins/prova/` | Claude Code plugin: skill, MCP server, proof-check hook (marketplace in `.claude-plugin/`) |
| `deploy/` | Dockerfile and Helm chart; `compose.yaml` at the root |
| `docs/` | Architecture, auth, deployment, GitHub App, ADRs |
| `examples/` | Example agent session, proof file and CI workflow |

## Development

```bash
make tools && make dev          # api, mcp and worker against a local Postgres
make test lint                  # unit tests, go vet, buf lint, tsc
make test-integration           # Postgres-backed tests
make e2e PROVA_URL=https://... PR=owner/repo#1   # simulated agent run against a deployment
```

`make e2e` plays a coding agent against a running Prova with `PROVA_TOKEN`: it connects
over MCP, publishes a proof linked to the pull request with every kind of evidence
(including a resumable upload it interrupts and resumes), marks it passed, then checks the
signed downloads, `list_proofs` and the proof page. It writes `e2e-report.json` and uses
synthetic data only.

See [CONTRIBUTING.md](CONTRIBUTING.md). Security reports: [SECURITY.md](SECURITY.md).

## License

[FSL-1.1-ALv2](LICENSE.md): free to use, modify and self-host for any purpose except a competing commercial service; each version becomes Apache-2.0 two years after release. The Claude Code plugin (`plugins/prova`) and the agent skill (`skills/`) are Apache-2.0.
