# Identities, tokens and scopes

Every request resolves to one principal acting in one team.

| Principal | How it signs in | Scopes |
|---|---|---|
| **Person** | Browser sign-in with OIDC (Google by default). The first person to sign in becomes owner (team admin); later people need an invitation from an admin or an e-mail domain in `PROVA_ALLOWED_DOMAINS` (ADR 0012). Session cookie `__Host-prova_session`; unsafe requests echo the `prova_csrf` cookie in `X-Prova-CSRF`. | all |
| **Agent** (MCP client) | OAuth sign-in from an MCP client (Settings → *Add MCP client*, the default), or a named agent token `prova_agt_…` from the same dialog for CI and headless use. | `proofs:read`, `proofs:write`, `evidence:write` |
| **CI workload** | A GitHub Actions OIDC token matched against a trust policy (issuer, audience, repositories, ref pattern). | the policy's scopes |
| **API token** | `prova_tok_…`, optionally limited to repositories, expires (default 90 days). | the token's scopes |
| **Operator** | `PROVA_ADMIN_TOKEN`, or every request in open local mode. | all |

Agents never get `admin`: they cannot create tokens or manage the team.

## People and admins

Settings → People lists the team. Admins (role `owner`) invite people by e-mail address,
remove them and make others admins; members can only leave. An invitation is for one
verified address and one team and lasts 14 days. Removing someone signs them out of the
team at once and revokes the MCP clients and API tokens they created. The last admin
cannot be removed or demoted. Every check runs on the server (`pkg/api/members.go`,
`store.Admit`).

## People never act through MCP

When someone connects an MCP client with OAuth, the consent screen explains that the
client will act as its own agent, sponsored by them. The authorization code and tokens are
issued to that agent (one per person and client), not to the person. Proofs show the
agent's name and its sponsor. An agent stops working when it is revoked or its sponsor
leaves the team.

## Token exchange

The MCP server is a confidential OAuth client (`prova-mcp`, secret
`PROVA_MCP_CLIENT_SECRET`). For each MCP client token (a `pat_` access token bound to the
`/mcp` resource, or a `prova_agt_` token) it calls the token endpoint with the RFC 8693
token-exchange grant and receives a 15-minute `pat_` token bound to `<origin>/api` for the
same agent. It caches that token and never forwards the client's token. Access tokens for
`/mcp` are rejected by the API and vice versa (RFC 8707 resource binding).

## OAuth for MCP clients

Follows the MCP authorization spec: protected-resource metadata (RFC 9728), authorization
server metadata (RFC 8414), authorization code with PKCE S256, Client ID Metadata Documents
and dynamic client registration (RFC 7591), refresh-token rotation with reuse detection,
revocation (RFC 7009).

## Token formats

`prova_<kind>_<public id>_<secret>` where kind is `agt` (agent), `tok` (API token) or `upl`
(upload). Only a SHA-256 of the secret is stored; the public id finds the row. OAuth uses
`pac_` (codes), `pat_` (access) and `prt_` (refresh), also stored hashed.

## CI with GitHub Actions

Create a trust policy in Settings → GitHub Actions for the repositories (and optionally a
ref pattern such as `refs/heads/main`). The workflow requests an OIDC token with
`permissions: id-token: write` and audience `PROVA_PUBLIC_URL`; `prova login --github-oidc`
does this. The token is verified against GitHub's keys on every request.
