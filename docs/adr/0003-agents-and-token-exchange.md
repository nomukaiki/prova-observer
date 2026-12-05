# 0003. Agents are identities; the MCP server exchanges tokens

Status: Accepted (2026-12-05)

## Context
Agents publish proofs. If they acted as the person who connected them, a leaked MCP token
would carry the person's full rights and proofs would not say who produced them.

## Decision
- An **agent** is a principal of its own, sponsored by a person, with only proof and
  evidence scopes. People create them in the dashboard by name ("Add MCP client") and get a
  `prova_agt_` token, or MCP clients connect with OAuth and the consent creates the agent.
- The OAuth server lives in the api. The MCP server is a confidential client that uses
  RFC 8693 token exchange to swap the client's token for a short-lived API token bound to
  the API resource; it never forwards client tokens.
- CI uses GitHub Actions OIDC against trust policies, with API tokens as a fallback.

## Consequences
Revoking an agent or removing its sponsor stops it at once. Every proof records its agent.
The MCP server needs a shared secret with the api.
