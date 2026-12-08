# 0014. Agents publish proofs without being asked

Status: Proposed (2026-12-08)

## Context
In a real project the Prova skill sat unused through a day of UI work: nothing told the
agent to use it. The skill's description triggered on the word "proof", the setup prompt
saved it to `skills/prova/SKILL.md` (which Claude Code does not load), no rule in the
repository's agent instructions said proofs were part of "done", and in cloud sessions
whose working directory was outside the repository the project's `.mcp.json` did not load,
so the agent fell back to hand-written JSON-RPC.

## Decision
Four layers, each useful on its own:

1. **Skill**: its description names the work (UI, pages, routes, screens, user-visible
   behaviour, before opening or reporting a PR as ready), and it documents an HTTP (curl)
   and CLI fallback for sessions without the MCP tools. Repositories get it at
   `.claude/skills/prova/SKILL.md` (Claude Code) or `.agents/skills/prova/SKILL.md`.
2. **Claude Code plugin** (`plugins/prova`, marketplace at the repository root), the
   preferred install: the skill, the MCP server (HTTP, `Authorization: Bearer
   ${PROVA_TOKEN}` from the environment, so it loads wherever the plugin does), a
   SessionStart hook that states the standing rule, and a PreToolUse hook on `gh pr
   create`, `gh pr ready` and MCP `create_pull_request`. The hook looks for UI paths in the
   branch's diff and for a proof at HEAD (a `/proofs/<id>` link in the PR body, or
   `ListProofs` when `PROVA_TOKEN` is set). It reminds by default and blocks when
   configured. It is a POSIX shell script so it runs without installing anything and can
   be read by reviewers; tests run it against the same cases as the Go matcher.
3. **Standing rule** in `CLAUDE.md` (and `AGENTS.md` when present), between
   `<!-- prova:rule -->` markers so adding it is idempotent: written by the setup prompt's
   agent or by `prova init` (`pkg/setup.WriteRule`).
4. **CI backstop**: the GitHub App reports a *Prova proofs* check run and comments on pull
   requests that change UI paths without a proof. It needs the Checks (write) and Contents
   (read) permissions; without them it degrades to the comment.

UI paths and the mode live in `.prova.yml` at the repository root, shared by the hook and
the App. Defaults cover common frameworks (`pkg/proofcheck/default-ui-paths.txt`). The file
format is a deliberately small YAML subset (`key: value` and lists) so the shell hook can
read it.

The token is never requested or written by any of these: it comes from `PROVA_TOKEN`.

## Consequences
- One list of default UI paths in two languages; a test keeps the hook's copy equal.
- The plugin defaults to Prova Cloud's MCP URL (`https://app.prova.observer/mcp`); self-hosted
  deployments set the plugin's option, and the setup prompt says so when its URL differs.
- A remind-mode hook cannot stop a PR without a proof; teams that need that choose `block`
  or make the check required in branch protection.
- Pull requests in installed repositories now get a check run and, when UI changed without a
  proof, a comment, even if no one has used Prova on them yet. `proof_check: off` stops both.
