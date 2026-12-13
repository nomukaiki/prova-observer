# 0033. Client ID Metadata Documents by default

Status: Proposed (2026-12-13)

## Context
The MCP authorization spec (2025-11-25) says clients and authorization servers SHOULD support
OAuth Client ID Metadata Documents (draft-ietf-oauth-client-id-metadata-document) and puts
them before dynamic client registration, which 2026-07-28 deprecates. Prova already
advertised `client_id_metadata_document_supported` and fetched documents (`pkg/oauth`), so
Claude and Claude Code, which publish documents at
`https://claude.ai/oauth/mcp-oauth-client-metadata` and
`https://claude.ai/oauth/claude-code-client-metadata`, already used them. Gaps against the
spec: documents were cached for a fixed hour whatever their HTTP cache headers said, the
consent page showed no logo and no extra warning for loopback-only redirect URIs, and a
refused document showed "Ask the application to register again".

## Decision
- Metadata documents stay the default for any client that sends an https `client_id`;
  dynamic registration stays on for the rest, and agent tokens for headless use.
- Cache documents for their `Cache-Control: max-age`, at most a day, an hour without one,
  not at all with `no-store`/`no-cache`. While the client's host is down (network error or
  5xx) a copy fetched in the last day still works; a 4xx or an invalid document does not.
- Keep `logo_uri` when it is a plain https URL and show it on the consent page, allowing
  images from that origin only. The page leads with the client's name and
  "Published by <client_id host>"; dynamically registered clients say "Name not verified".
- For loopback redirect URIs (Claude Code, other CLIs) the consent page warns that another
  program on the computer could use the client's name.
- A refused document's reason is shown to the person (which host, what was wrong).

## Consequences
- Migration 0015 adds `logo_uri` and `expires_at` to `oauth_clients`; rows without
  `expires_at` keep the one-hour lifetime.
- Loading a client's logo tells that client's host the person's IP address when they open
  the consent page; the image is loaded without a referrer.
- No allowlist of client hosts: any https client_id is accepted, as for an open server.
  A distribution can still turn off dynamic registration (`DisableDynamicRegistration`).
