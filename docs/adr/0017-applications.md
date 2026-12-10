# 0017. Applications: registered apps with repositories, automation and setup

Status: Accepted (2026-12-10)

## Context
ADR 0011 gave proofs a free-text `app` label. Teams now want each application to have a
home: its repositories, whether Prova can follow their pull requests, what Prova does on its
own when a pull request merges, and how to set agents up for a new application. Free text
cannot hold settings, and names drift ("web", "Web", "frontend").

## Decision
- **Apps are registered.** A team has `apps` (name unique case-insensitively, description,
  automation). Migration 0005 registers one app for each label in use, spelled as its earliest
  proof spelled it, and gives every proof the registered spelling.
- **The wire format does not change.** Proofs keep `app` as a name (`proofs.app` stores the
  app's name). An agent naming an unknown app creates it, so agents are never blocked;
  a known name in another case resolves to the registered one. Renaming an app renames it on
  its proofs; merging moves proofs and repositories into another app and deletes it;
  deleting keeps the proofs without an app.
- **Repositories belong to at most one app** (`repositories.app_id`). A proof without an app
  takes the app of the repository it links to; a repository without an app joins the app of
  its first proof that names one. The migration assigns repositories whose labelled proofs
  all carry one app.
- **Connection.** Each repository reports how Prova follows its pull requests:
  `github_app` (installed: state, comment, check), `public` (anonymous API, states only),
  `unreachable` (GitHub would not show its pull requests: private without the App, so its
  proofs never leave the Inbox) or `unknown`. The UI links to the App's install page, read
  once from `GET /app`.
- **Automation per app**: archive on merge and archive on close (default on: today's
  Merged / Closed folders; off keeps the proofs in the Inbox, computed in SQL with the
  folder), the pull request comment (default on), and the proof check mode used when a
  repository's `.prova.yml` sets none.
- **Setup.** `GetApplication` returns the CLAUDE.md / AGENTS.md rule block (`prova init`'s
  text) and the example Proof section (ADR 0016) from `pkg/setup`, so the UI and the CLI
  never drift. An app without proofs shows these as setup steps.
- **Who.** Reading needs `proofs:read`. Creating, changing, merging, deleting apps and
  assigning repositories needs a person (admin scope); agents only create apps by naming them.

## Consequences
- Archive is the existing Merged and Closed folders; there is no manual archive.
- An agent that keeps sending an app's old name after a rename creates that app again; merge
  it back. The rule block can name the app for repositories that hold several.
