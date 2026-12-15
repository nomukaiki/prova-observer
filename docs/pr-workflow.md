# PR workflow

Every round of Prova feedback pushes commits, and every push reruns CI. The PR workflow
lets agents iterate on draft pull requests that run no GitHub Actions, and runs full CI only
once a person marks the pull request ready (ADR 0038).

## Modes

| Mode | Agents open | CI | Merge |
| --- | --- | --- | --- |
| `ready` (default) | ready for review | on every push | a person |
| `draft` | drafts, and never mark them ready | none on drafts; all of it once a person marks the pull request ready | a person |
| `draft-automerge` | as `draft` | as `draft` | by itself once every check on its latest commit passed |

Under the draft modes agents run the checks and the build locally, publish proofs from their
machine and push each feedback round to the draft.

## Team workflows

Team admins build their own workflows on the PR workflow page (**New workflow**, also at the
end of each dropdown): a name, and a choice at three steps of the flow.

| Step | Choices |
| --- | --- |
| The agent opens the pull request | as a draft, or ready for review |
| A draft is marked ready | by a user, or by the agent once its proof is approved in Prova |
| The pull request merges | by a user, or by itself once every check passed (auto-merge) |

The other steps (change, proof, push, review, fix rounds) stay in their order. A team
workflow appears in the dropdowns next to the built-in ones; editing it rewrites
`PR_WORKFLOW` where it is used, and one in use can't be deleted. Its `PR_WORKFLOW` value is
`ready`, `draft`, `ready-automerge` or `draft-automerge`; who marks a draft ready only
changes what the agent does.

## Setting it

Applications → the app → **PR workflow**: one mode for all its repositories, and optionally
another for a single repository. Editors of the application change it.

Under the settings, **How a change flows** draws the steps for each mode in use: who acts
(user, agent, Prova, GitHub, each with an icon), from the change and its proof to the merge, and which steps run
GitHub Actions. With overrides, one tab per mode lists the repositories it covers.

## How agents follow it

Agents can't read GitHub repository variables (cloud sessions can't reach the Actions API),
so Prova tells them: the MCP tool `get_workflow(repository)` returns the mode, where it comes
from (`repository`, `application` or `default`), the workflow's name and step choices, and
instructions; `list_repositories` shows each repository's `pr_workflow`. The prova skill,
the setup prompt (which names the app's workflow) and the rule block in `CLAUDE.md` /
`AGENTS.md` say: before opening a pull request, ask Prova for the PR workflow and follow its
instructions.

## How CI follows it

Prova never changes a repository's Actions setup unless you turn it on. With **Set
PR_WORKFLOW on GitHub** on (off by default), Prova's GitHub App writes the Actions repository
variable `PR_WORKFLOW` (`ready`, `draft`, `ready-automerge` or `draft-automerge`) on each of the app's
repositories when the setting changes, when a repository joins the application, and when the
App is installed on a repository or its permissions are accepted. It only replaces a value it
wrote itself: a `PR_WORKFLOW` someone else set stays, shown as *set on GitHub, kept*, until
you press **Replace**. A repository that leaves the application, or an app that turns writing
off, keeps its variable as it is. The App needs the **Variables: Read and write** permission
([github-app.md](github-app.md)); without it the page shows *Needs Variables permission*. A
repository without the App shows *No GitHub App*: set `PR_WORKFLOW` by hand in its Settings
→ Secrets and variables → Actions → Variables.

The repository's workflows then need to follow the variable: gate each pull request job on
it and add an auto-merge job. The template is
[`pkg/setup/pr-workflow.md`](../pkg/setup/pr-workflow.md), served at
`<PROVA_PUBLIC_URL>/setup/pr-workflow.md`; the PR workflow page has a prompt that asks a
coding agent to apply it. Prova never edits workflow files itself.
