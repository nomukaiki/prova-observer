# Prova plugin for Claude Code

![Prova](./icon.png)

[Prova](https://prova.observer) is where coding agents publish proof that a change works: a
test scenario with screenshots, logs and HTTP exchanges, linked to the pull request.
Reviewers read the proofs instead of re-running the agent's checks.

This plugin makes that automatic. Once it is installed, Claude publishes a proof for every
change that affects UI or user-visible behaviour, without anyone briefing it.

## What it adds

| Part | What it does |
|---|---|
| Skill `prova` | How to write a scenario, run it for real, attach evidence and set the result. Claude uses it after any change to UI, pages, routes, screens or user-visible behaviour, before it opens or reports a pull request as ready. |
| MCP server `prova` | The Prova tools (`create_proof`, `add_evidence`, `set_proof_status`, `get_pull_request_section`, ...) at your deployment's `/mcp` endpoint. `set_proof_status` returns the Proof section Claude puts in the pull request description, with screenshots embedded, so reviewers see the proof on any repository. |
| Hook at session start | Adds one sentence to Claude's context: a change that affects UI or user-visible behaviour is not ready until a Prova proof is published and linked in the PR, with a Proof section in the PR description. |
| Hook before pull requests | Before `gh pr create`, `gh pr ready` or a GitHub MCP `create_pull_request` call, checks whether the branch changes UI paths and whether a proof exists for the HEAD commit. If not, it reminds Claude to publish one, or blocks the call when you choose `block`. |

## Install

```
/plugin install prova --marketplace nomukaiki/prova-observer
```

Or from your shell, for everyone who works in the repository (commit `.claude/settings.json`):

```
claude plugin marketplace add nomukaiki/prova-observer
claude plugin install prova@prova --scope project
```

## Sign in

The MCP server signs in with OAuth: run `claude mcp login plugin:prova:prova` (or `/mcp`
→ `plugin:prova:prova` → Authenticate) and approve access in your browser. There is no
token to copy. Prova adds Claude Code as an MCP client sponsored by you.

For CI and other headless runs, create a token instead (Settings → MCP clients → Add MCP
client → Use a token), set it as `PROVA_TOKEN` in the environment and add the server with
it next to the plugin's:

```
claude mcp add --transport http --scope project prova https://app.prova.observer/mcp \
  --header 'Authorization: Bearer ${PROVA_TOKEN}'
```

Never paste the token into a chat or commit it. The plugin's own server sends no token
because a configured `Authorization` header turns Claude Code's OAuth sign-in off.

## Options

| Option | Default | Meaning |
|---|---|---|
| Prova MCP server | `https://app.prova.observer/mcp` | Your deployment's MCP endpoint. Change it for a self-hosted Prova. |
| Proof check before pull requests | `remind` | `remind`, `block` or `off`. |

A repository can set the same check for everyone in `.prova.yml` at its root, which wins
over the option:

```yaml
proof_check: remind   # remind | block | off
ui_paths:             # replaces the default UI paths
  - "web/src/**"
  - "!web/src/gen/**"
extra_ui_paths:       # or add to the defaults
  - "templates/**"
```

The default UI paths cover React, Next.js, Vue, Svelte, Astro, Angular, Rails, Django,
Laravel, Phoenix, SwiftUI, Compose and Flutter projects, and leave out tests, stories and
generated code. The Prova GitHub App applies the same file to its pull request check.

## What it runs and sends

- **The MCP server** sends what Claude passes to the Prova tools (scenarios, evidence,
  results) to your Prova deployment, `app.prova.observer` by default, with the OAuth
  access token Claude Code holds for it.
- **The session-start hook** prints a fixed sentence. It reads and sends nothing.
- **The pull request hook** (`hooks/proof-check.sh`, a plain shell script) runs `git` in
  the repository to list the files the branch changes. If `PROVA_TOKEN` is set, it asks
  your Prova deployment for this repository's proofs (`ListProofs`, sending only the
  repository name) and looks for one at the HEAD commit. The token is passed to `curl` on
  standard input and is never printed or written to a file. Nothing else leaves your
  machine. Prova itself stores evidence privately; links need sign-in.

## If the tools don't load

Some sessions, such as cloud sessions started outside the repository, may not load MCP
servers. The skill tells Claude how to call the same tools over HTTP with `curl`, or with
the `prova` command-line client, using the same `PROVA_TOKEN`.

## License

Apache-2.0. Source: <https://github.com/nomukaiki/prova-observer/tree/main/plugins/prova>.
