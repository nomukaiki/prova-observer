# 0038. PR workflow: draft pull requests and CI that follows Prova

Status: Accepted (2026-12-15)

## Context
Every round of Prova feedback makes the coding agent push commits to its pull request, and
every push reruns GitHub Actions. Joao asked for a setting that lets agents iterate on draft
pull requests that run no Actions, with full CI only once the owner marks the pull request
ready, and optionally a merge on its own once checks pass. The reference is a repository that
already does this with a repository variable `PR_WORKFLOW` and an `automerge.yml` reusable
workflow. Agents can't read repository variables (cloud agent sessions are blocked from the
Actions API), so the mode has to reach them through Prova.

## Decision
- **Modes.** `ready` (default, today's behaviour), `draft` (agents open drafts and never mark
  them ready or merge them; drafts run no Actions jobs; the owner marks it ready, which runs
  full CI, and merges) and `draft-automerge` (as `draft`, and the pull request merges itself
  once every check on its latest commit passed).
- **Where it lives.** `apps.pr_workflow` (default `ready`) and `repositories.pr_workflow`
  (`''` follows the app), migration 0017. The mode in effect is the repository's own, else its
  app's, else `ready`. `ApplicationService.SetPullRequestWorkflow` sets the app's mode and some
  repositories' own modes in one call (editors of the app; admin scope, so people only).
  Applications → the app → **PR workflow** shows "All repositories" and one row per
  repository ("Same as all" or its own mode).
- **Agents ask Prova.** `RepositoryService.GetPullRequestWorkflow(repository)` (proofs:read)
  and the MCP tool `get_workflow` return the mode, its source (`repository`, `application`,
  `default`) and the app; `get_workflow` adds what to do. A repository Prova doesn't know gets
  `ready`, and other teams' repositories look unknown. `list_repositories` carries each
  repository's mode. The skill, the setup prompt, the MCP server instructions, the plugin's
  session-start hook and the rule block say: before opening a pull request, ask Prova for the
  PR workflow; under draft modes, open a draft, never mark it ready or merge it yourself, and
  push feedback rounds to the draft. The rule block changes, so `prova init` and the setup
  prompt replace older blocks.
- **CI follows the same setting, when the team asks.** Prova never changes a repository's
  Actions setup on its own (Joao: no changes to workflows or variables already set on a
  repository without the user wanting it). Writing is opt-in per application
  (`apps.pr_workflow_variable`, off by default; *Set PR_WORKFLOW on GitHub* on the page).
  When on, the GitHub App writes the Actions repository variable `PR_WORKFLOW`
  (`PATCH /repos/{owner}/{repo}/actions/variables/PR_WORKFLOW`, `POST` when it doesn't
  exist) synchronously after a change, on every repository of the app; when a repository
  joins the app (create with repositories, move, connect, merge); and on `installation` /
  `installation_repositories` events (new repositories, or new permissions accepted). It
  first reads the variable and only replaces a value it wrote itself: a `PR_WORKFLOW` someone
  else set (or changed since) stays, shown as *set on GitHub, kept* with a **Replace** button
  (`replace_variable`). A repository that leaves the app, or an app that turns writing off,
  is left as it is. Prova never writes workflow files: the template below is applied by a
  coding agent only when a person asks. The outcome is recorded per repository
  (`pr_workflow_variable`, `pr_workflow_error`: `no_app`, `no_permission`, `kept` with
  `pr_workflow_found`, or GitHub's message) and shown on the page; a failure never undoes
  the setting. Writing needs the App's **Variables: Read and write** permission, which the
  App owner adds and each installation accepts.
- **Agent setup.** The application's setup prompt names the app's current mode, tells the
  agent to ask `get_workflow` before each pull request since it can change, and says setting
  Prova up never touches `.github/workflows` or repository variables unless the person asks.
- **Workflow template.** `pkg/setup/pr-workflow.md`, served at `/setup/pr-workflow.md`, holds
  the pattern: pull request workflows on `[opened, synchronize, reopened, ready_for_review]`,
  every job gated on `PR_WORKFLOW` and the draft flag, `concurrency` with
  `cancel-in-progress`, path filters, and an `auto-merge` job calling a reusable
  `automerge.yml` that merges through the REST API when every other check run on the head SHA
  completed and passed (skipped counts), skipping drafts, newer commits, failures and the
  `no-auto-merge` label, then dispatches an optional post-merge workflow (a merge made with the
  workflow token starts no push workflows). The workflow token can't merge changes to
  `.github/workflows`, so it comments for a manual merge. The page offers a prompt that asks a
  coding agent to apply the template.

### Team workflows

Joao asked to build workflows and reuse them in the dropdowns. Steps can't be reordered
freely (a merge needs a pull request, a review needs a proof), so a team workflow is a name
and three choices on the fixed flow: open as draft or ready; who marks a draft ready (a user,
or the agent once its proof is approved); who merges (a user, or auto-merge). Team admins
build them (`pr_workflows`, migration 0017; Save/List/DeletePullRequestWorkflow); apps and
repositories store a built-in key or the workflow's id. `PR_WORKFLOW` carries
`open_as[-automerge]`, so CI needs only `startsWith(…, 'draft')` and `endsWith(…, '-automerge')`;
`get_workflow` returns the choices and instructions built from them
(`setup.WorkflowInstructions`). Editing one rewrites `PR_WORKFLOW` where it is used; one in
use can't be deleted.

## Consequences
- Prova can change a repository's CI behaviour only after an editor of the app turns it on,
  and never over someone else's value; the audit log records `app.pr_workflow`.
- Saving writes to GitHub inside the request (15 s per repository at most); apps have a
  handful of repositories, so a job queue isn't worth the delay before the page can show the
  outcome. "Save again" retries. Each write reads the variable first (one more request).
- Repositories without the App still get the mode through MCP; CI there needs the variable
  set by hand.
