# 0018. Per-application access

Status: Proposed (2026-12-10)

## Context
With applications (ADR 0017), teams want some applications, and their proofs, visible only
to the people who work on them, with a list of who can read and who can edit each one.

## Decision
- An application is **open** (the whole team sees and edits it, as before) or **restricted**
  (`apps.restricted`). A restricted app has members (`app_members`), each a **viewer** (reads
  its proofs and publishes their own) or an **editor** (also changes its settings,
  repositories and access, and moves proofs in or out of it). New apps start open, so a new
  app an agent names never hides proofs without anyone choosing it.
- **Team admins** (role owner) always see and edit every app.
- **Agents act with their sponsor's access, API tokens with their creator's.** The operator,
  CI workloads and credentials without a person (created by the operator) see every app;
  limit them with repository-limited tokens as before.
- Everything about a restricted app the caller may not see is `not_found`, exactly like
  another team's resources: the app, its proofs (get, list, counts), their evidence, the
  pull requests listed with them, and app names in filters. Naming such an app on a proof is
  `not_found` too. Proofs without an app stay visible to the whole team.
- A person who restricts an app stays its editor. Members must belong to the team; removing
  someone from the team removes their memberships.
- Deleting a proof keeps its rule (author, the agent's sponsor, or a team admin).

## Consequences
- Pull request comments on GitHub still list every proof of a pull request, since anyone
  with access to the repository reads them; restrict the repository on GitHub too.
- A proof without an app on a restricted app's repository inherits that app, so a person who
  is not a member stops seeing a proof their agent just published there.
