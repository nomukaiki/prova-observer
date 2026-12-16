# 0008. MCP server usage monitoring with Sancho

Status: Accepted (2026-12-05); teams also connect their own Sancho server in Settings (ADR 0042)

## Context
We want to know which tools agents use, which fail and which they misunderstand, without
collecting proof contents.

## Decision
The MCP server uses the Sancho Go SDK middleware. It is a no-op without `SANCHO_TOKEN`.
Payload capture is off in code, and the user and account sent are the agent and team ids,
hashed by the SDK (salt `SANCHO_IDENTITY_SALT`). The SDK is a first-party dependency pinned
to a released version.

## Consequences
Operators opt in with two environment variables. No evidence, arguments or results leave
the deployment.
