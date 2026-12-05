# 0006. One public origin

Status: Accepted (2026-12-05)

## Context
MCP clients discover OAuth from the MCP endpoint's origin; browsers need cookies and signed
links on the UI's origin; the hosted service gives each team its own host.

## Decision
The api serves the UI, API, uploads, downloads, OAuth, sign-in and onboarding, and proxies
`/mcp` to the mcp process, preserving `Host`. The MCP endpoint is always `<origin>/mcp`.

## Consequences
Only one service is exposed. The mcp process can scale separately behind the proxy.
