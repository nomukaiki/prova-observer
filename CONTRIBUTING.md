# Contributing to Prova

Thanks for helping! Prova is the source-available engine that lets AI coding agents publish
proofs (test scenarios with evidence) linked to pull requests: API, MCP server, worker,
web UI, CLI, protocols and deployment files. Bug reports, docs fixes, UI improvements,
storage adapters and agent integrations are all welcome.

## Before you start

- **Small fixes** (typos, docs, obvious bugs): open a pull request directly.
- **Features or behaviour changes**: open an issue first so we can agree on the approach.
  Changes to the protocols (`proto/`) or the database schema need a short design note, and
  larger decisions get an ADR in `docs/adr/`.
- Read [docs/architecture.md](docs/architecture.md) and [docs/open-core.md](docs/open-core.md)
  (what belongs in this repository, and the extension points distributions use).

## Development setup

You need Go (version in `go.mod`), Node 22, Postgres 15+ (or Docker) and `make`.

```bash
make tools                                     # buf + protoc plugins
docker compose up -d postgres                  # or any local Postgres with a prova database
make dev                                       # migrate, then api :8080, mcp :8081, worker
go run ./cmd/seed -agent Claude                # demo data + an agent token
cd web && npm install && npm run dev           # UI with hot reload on http://localhost:5173
```

Or run everything in containers with `make up` and `make seed`.

## Checks

```bash
make lint               # buf lint, go vet, gofmt, tsc
make test               # unit tests
make test-integration   # also the Postgres-backed tests (PROVA_TEST_POSTGRES_URL)
make check-generated    # after editing proto/: run `make generate` and commit gen/
```

Rules that keep the project healthy:

- `proto/` is the source of truth for the API. Keep `buf lint` clean and changes
  wire-compatible (`make breaking`).
- Migrations in `pkg/migrations/postgres/` are append-only: add a new numbered file, never
  edit an applied one.
- `pkg/` is importable by distributions: prefer additive API changes.
- Every API call acts in the caller's team; new queries filter by `org_id`, and other
  teams' resources are `not_found`. Add a case to the isolation integration test.
- The agent skill (`pkg/setup/SKILL.md`, copied to `skills/prova/SKILL.md` and
  `plugins/prova/skills/prova/SKILL.md`) describes only
  behaviour that exists. Update it in the same pull request as the behaviour.
- Dependencies: pin exact versions released at least two weeks earlier.

## Trunk-based development

`main` is the only long-lived branch and must always be releasable. Work in short-lived
branches, open a pull request early, and merge once CI is green. CI runs again on every
commit to `main`; when it passes, `.github/workflows/downstream.yml` can notify a distribution
so it can pin and deploy that commit (set `DOWNSTREAM_REPOSITORY`, plus a GitHub App installed
there in `DOWNSTREAM_APP_ID` and `DOWNSTREAM_APP_PRIVATE_KEY`).

## Sign-off (DCO)

Contributions are accepted under the project's licenses (FSL-1.1-ALv2, see `LICENSE.md`;
Apache-2.0 for `plugins/prova` and `skills/`) with a
[Developer Certificate of Origin](https://developercertificate.org/) sign-off. Sign every
commit with `git commit -s`; CI checks it.
