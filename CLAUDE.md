# Prova — notes for Claude

Read `README.md`, `docs/architecture.md`, `docs/auth.md` and `docs/open-core.md` before
larger changes.

This is the **public, source-available engine (FSL-1.1-ALv2, ADR 0030)**: one team per deployment. Website, sign-up,
team names and subdomains, multi-team hosting and billing live in the private
prova-cloud repository — never add them here; add an extension point in `pkg/` instead
(ADR 0002).

## Layout
- `proto/` — source of truth for the API (buf). After editing: `make generate`, commit
  `gen/go` and `web/src/gen`. Keep `buf lint` clean and changes wire-compatible.
- `cmd/<binary>` + `pkg/<package>` — api, mcp, worker, migrate, seed, prova (CLI).
- `pkg/migrations/postgres/NNNN_*.sql` — append new files, never edit applied ones.
- `pkg/setup/SKILL.md` — the agent skill; `skills/prova/SKILL.md` and
  `plugins/prova/skills/prova/SKILL.md` must stay identical (a test checks it). Describe
  only current behaviour.
- `plugins/prova/` — the Claude Code plugin (marketplace: `.claude-plugin/marketplace.json`).
  Its hook is a POSIX shell script that must match `pkg/proofcheck` (default UI paths, glob
  rules; tests run it). Check with `claude plugin validate --strict plugins/prova`; bump
  `version` in its `plugin.json` on every change.
- `web/` — React UI (Vite), talks only to `/api`. Built into `web/dist` and embedded in api.
- `deploy/` — Dockerfile, Helm chart; `compose.yaml` at the root.

## Commands
- `make test`, `make lint`, `make test-integration`, `make build`, `make web`, `make up`, `make dev`

## Rules
- Decisions go in `docs/adr/NNNN-title.md` (status Proposed/Accepted/Superseded).
- Every API handler acts in `auth.From(ctx).OrgID`; other teams' resources are `not_found`.
  New RPCs must be classified in `pkg/api/interceptor.go` (unlisted methods need admin).
- People never act through MCP: MCP tokens and agent tokens resolve to agents. The MCP
  server exchanges tokens (RFC 8693) and never forwards the client's token.
- Evidence is served only by signed links; never embed it in PR comments. The one exception is
  embed links for synthetic screenshots and videos in the PR description's Proof section (ADR 0016).
- MCP server monitoring (Sancho SDK): no payload capture, hashed ids, no-op without
  `SANCHO_TOKEN`.
- Target MCP spec 2026-07-28 (stateless) and 2025-11-25.
- Dependencies: pin exact versions released at least two weeks earlier.
- Contributions use DCO sign-off (`git commit -s`).

<!-- prova:rule -->
## Proofs

Any change that affects UI or user-visible behaviour is not ready until a Prova proof is published and linked in the PR, with a Proof section in the PR description (proof links, screenshots and video). Use the prova skill.
<!-- /prova:rule -->
