# 0019. Connect MCP clients with OAuth first

Status: Proposed (2026-12-11)

## Context
The Add MCP client dialog asked for a coding agent and always created an agent token, then
showed the token and a prompt that read it from `PROVA_TOKEN`. Prova already runs the MCP
authorization spec (OAuth 2.1, protected-resource metadata, client registration, ADR 0003),
so MCP clients can sign in with the person's browser instead, with no secret to copy.
Claude, ChatGPT, Cursor and VS Code can also take the server from a link.

The Claude Code plugin set `Authorization: Bearer ${PROVA_TOKEN:-}` on its server.
Claude Code turns OAuth off for a server with a configured `Authorization` header, and
an empty variable still counts, so plugin users could not sign in without a token. A
`headersHelper` cannot replace it: Claude Code does not pass secret-looking variables such
as `PROVA_TOKEN` to a plugin's helper (checked with Claude Code 2.1.345).

## Decision
- **One dialog in two panes.** On the left the client: Claude, ChatGPT, Claude Code, Codex,
  Cursor, GitHub Copilot, Gemini CLI and Other agent. On the right three steps: add Prova
  to the client, sign in, check it works. The first run's welcome uses the same panes.
- **OAuth is the default.** Step 2 says where the client asks for approval; the agent it
  creates is sponsored by the person, as before.
- **One-click links only where the client documents one:** Claude's custom connector
  install link (`claude.ai/customize/connectors?modal=add-custom-connector&…`), Cursor's
  `cursor://anysphere.cursor-deeplink/mcp/install` and VS Code's `vscode:mcp/install`.
  ChatGPT has none, so it gets the URL and where to paste it.
- **Tokens stay for CI and headless use**, behind "Use a token instead" for coding agents.
  The person names the token; the prompt and commands switch to their `PROVA_TOKEN`
  variants. Neither ever contains the token.
- **Check it works** polls the team's MCP clients and shows the first one whose last request
  moves after the dialog opened (or the new token's agent).
- **The plugin's server sends no `Authorization` header** and signs in with OAuth. Headless
  Claude Code adds its own server with `--header 'Authorization: Bearer ${PROVA_TOKEN}'`.
- `GetSetupPrompt(client, token)` renders the prompt for the dialog; `CreateAgent` takes an
  optional `client` because a token's name no longer has to name its client.

## Consequences
- Existing plugin users who relied on `PROVA_TOKEN` must sign in once with OAuth, or add
  the token server as above (plugin 0.3.0).
- Agents record their last request at most once a minute, so an agent that was already
  used in the last minute is only seen on its next request after that.
- The links can change on the clients' side; they are each in one function in
  `web/src/components/AddClient.tsx`.
