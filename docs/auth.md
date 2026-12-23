# Identities, tokens and scopes

Every request resolves to one principal acting in one team.

| Principal | How it signs in | Scopes |
|---|---|---|
| **Person** | Browser sign-in with OIDC (Google by default). The first person to sign in becomes owner (team admin); later people need an invitation from an admin or an e-mail domain in `PROVA_ALLOWED_DOMAINS` (ADR 0012), unless [roles come from the provider](#roles-from-the-identity-provider). Session cookie `__Host-prova_session`; unsafe requests echo the `prova_csrf` cookie in `X-Prova-CSRF`. | all |
| **Agent** (MCP client) | OAuth sign-in from an MCP client (Settings → *Add MCP client*, the default), or a named agent token `prova_agt_…` from the same dialog for CI and headless use. | `proofs:read`, `proofs:write`, `evidence:write` |
| **CI workload** | A GitHub Actions OIDC token matched against a trust policy (issuer, audience, repositories, ref pattern). | the policy's scopes |
| **API token** | `prova_tok_…`, optionally limited to repositories, expires (default 90 days). | the token's scopes |
| **Operator** | `PROVA_ADMIN_TOKEN`, or every request in open local mode. | all |

Agents never get `admin`: they cannot create tokens or manage the team.

## People and admins

Settings → People lists the team. Admins (role `owner`) invite people by e-mail address,
remove them and set their [role](#what-each-role-can-do); everyone else can only leave. An invitation is for one
verified address and one team and lasts 14 days. Removing someone signs them out of the
team at once and revokes the MCP clients and API tokens they created. The last admin
cannot be removed or demoted. Every check runs on the server (`pkg/api/members.go`,
`store.Admit`).

## What each role can do

| | Viewer | Reviewer | Member | Admin (`owner`) |
|---|---|---|---|---|
| Read proofs, applications and settings; comment | yes | yes | yes | yes |
| Connect their own MCP clients, create their own API tokens | yes | yes | yes | yes |
| Approve, reject and close proofs; resolve any thread | | yes | yes | yes |
| Publish and change proofs and evidence | | | yes | yes |
| Set up applications, review lanes and their Slack messages | | | yes | yes |
| Manage everyone's MCP clients and API tokens | | | | yes |
| Manage CI trust policies | | | | yes |
| Manage people, team settings and integrations | | | | yes |

An MCP client or API token never does more than the person behind it, whatever its own roles
and scopes: a viewer's client reads and comments. A change of role applies to them at once. On
a [restricted application](adr/0018-application-access.md) a person needs both the team role and
the application role (ADR 0052).

## Roles from the identity provider

By default Prova keeps its own list of people. With these settings a claim from your OpenID
Connect provider decides instead who gets in and as what (ADR 0050):

| Setting | Meaning |
|---|---|
| `PROVA_OIDC_ROLES_CLAIM` | JSON Pointer to a string or a list of strings, for example `/groups`. Turns it on. In a key, `/` is written `~1` and `~` is written `~0`: `/https:~1~1example.com~1roles`. |
| `PROVA_OIDC_ROLE_MAP` | JSON list of what each value gives (below). Required with the claim. |
| `PROVA_OIDC_ROLES_SOURCE` | Where the claim is: `id_token` (default), `userinfo` or `access_token` (a JWT issued to this client). |
| `PROVA_OIDC_ROLES_MAX_AGE` | Optional. How long roles count without a new sign-in, such as `12h` (at least `5m`). Then the person is paused until they sign in again (below). |
| `PROVA_OIDC_SCOPES` | Scopes to request besides `openid email profile`, separated by spaces or commas. |

```json
[
  {"value": "prova-admin",    "team_role": "owner"},
  {"value": "prova-user",     "team_role": "member"},
  {"value": "checkout-team",  "team_role": "member", "app": "Checkout", "app_role": "editor"},
  {"value": "checkout-guest", "team_role": "member", "app": "Checkout", "app_role": "viewer"}
]
```

- `team_role` is `owner` (team admin), `member`, `reviewer` or `viewer`. Values match exactly, letter case included.
  A person without any `team_role` cannot sign in. Invitations, `PROVA_ALLOWED_DOMAINS` and
  "the first person becomes owner" do not apply.
- `app` and `app_role` (`viewer` or `editor`) give access to a
  [restricted application](adr/0018-application-access.md), by its name. They matter only
  while it is restricted. Applications are not created; an unknown name is logged. When you
  rename an application, change the map too.
- The highest matching role wins. People can still be given access to an application in Prova;
  the higher of the two roles applies.
- Every sign-in applies the current roles, up and down. **A member who signs in without a team
  role is removed**, and their MCP clients and API tokens are revoked for good.
- When the claim cannot be read (wrong type, a failed userinfo request, an access token that
  does not verify), sign-in is refused and nothing changes; the api log says why. A claim that
  is *missing* means no roles.
- Someone's role changes only when they sign in. To cut access at once, also remove them in
  Settings > People.
- With `PROVA_OIDC_ROLES_MAX_AGE`, a person whose roles were not confirmed for that long is
  **paused** (ADR 0053): their session, MCP clients and API tokens stop working until they sign
  in again, and then work as before. Nothing is revoked. Members who have not signed in since
  you turned roles on are paused too. An agent that runs unattended stops as well, so choose a
  duration that covers weekends, or make its client with `PROVA_ADMIN_TOKEN`: credentials
  without a person are never paused.

**Before you turn it on:** check with your provider's token preview that your own token holds a
value you map to `owner`. Then review Settings > People: members who no longer sign in, or who
came from another provider, keep their role until you remove them or set
`PROVA_OIDC_ROLES_MAX_AGE`. `PROVA_ADMIN_TOKEN` keeps
working if you lock yourself out.

### Example: Keycloak client roles

On the client `prova`, create the roles `prova-admin` and `prova-user` and assign them to
people or groups. Client roles are in the `resource_access` claim; to have it in the ID token,
turn on **Add to ID token** in the *client roles* mapper of the client scope `roles`.

```bash
PROVA_OIDC_ISSUER=https://keycloak.example.com/realms/acme
PROVA_OIDC_CLIENT_ID=prova
PROVA_OIDC_ROLES_CLAIM=/resource_access/prova/roles
PROVA_OIDC_ROLE_MAP='[{"value":"prova-admin","team_role":"owner"},{"value":"prova-user","team_role":"member"}]'
```

Without changing the mapper, set `PROVA_OIDC_ROLES_SOURCE=access_token` instead.

### Example: Okta groups

In the application's sign-on settings, add a groups claim named `groups` with a filter such as
*Starts with* `prova-`, so only the groups Prova needs are sent.

```bash
PROVA_OIDC_ISSUER=https://acme.okta.com
PROVA_OIDC_CLIENT_ID=0oa1example
PROVA_OIDC_SCOPES=groups
PROVA_OIDC_ROLES_CLAIM=/groups
PROVA_OIDC_ROLE_MAP='[{"value":"prova-admins","team_role":"owner"},{"value":"prova-users","team_role":"member"}]'
```

Google does not put groups in its tokens. Microsoft Entra ID does not send `email_verified`,
which Prova requires from every provider, so signing in with it does not work yet.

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

**Client ID Metadata Documents (CIMD) are the default** (ADR 0033). The authorization-server
metadata says `client_id_metadata_document_supported: true`, so clients that support them,
such as Claude (`https://claude.ai/oauth/mcp-oauth-client-metadata`) and Claude Code
(`https://claude.ai/oauth/claude-code-client-metadata`), send the URL of their own metadata
document as `client_id` and never register. Dynamic registration stays on
(`/oauth/register`) for clients that do not support them yet.

- **Fetching.** An `https` client_id with a path and no dot segments is fetched with a client
  that only connects to public IP addresses (checked after DNS resolution), uses no proxy,
  follows no redirects, waits at most 5 seconds and reads at most 64 KiB. The document's
  `client_id` must equal the URL.
- **Validation.** `redirect_uris` (1 to 10, https, http loopback or a private-use scheme, no
  fragments) are required; requested redirect URIs must match one exactly, except for the
  port of http loopback URIs (RFC 8252). Only public clients (`none`) are accepted; grant
  types Prova does not issue, such as Claude's `jwt-bearer`, are ignored.
  `client_uri` and `logo_uri` are kept only when they are plain https URLs.
- **Caching.** Documents are stored in `oauth_clients` and reused for their
  `Cache-Control: max-age` (at most a day; an hour without one; `no-store`/`no-cache` fetch
  on every authorization). While the client's host is unreachable or answers 5xx, a copy
  fetched in the last day is still used; a 4xx or an invalid document refuses the client.
- **Consent page.** Shows the client's logo (only images from the logo's origin are allowed
  by the page's CSP), its name, "Published by <host>" and where the browser returns to. For
  loopback redirect URIs, which any program on the computer could receive, it adds a
  warning. Dynamically registered clients are marked "Name not verified".

## Claude auto-connect

Claude Team and Enterprise organizations can connect all their members at once (ADR 0040).
A team admin copies the issuer URL from Claude's auto-connect setup
(`https://identity.anthropic.com/issuers/<id>`) into Settings → MCP clients → *Claude
auto-connect* and leaves Claude's Tenant ID empty. Claude then exchanges a signed identity
assertion for each member at `/oauth/token` with the JWT bearer grant; Prova checks it
against that issuer's published keys, finds the member by their verified e-mail address and
issues an hour-long access token to the member's Claude agent (no refresh token, no consent
screen). Assertions from issuers the team does not trust, for other teams' addresses, used
twice or for people outside the team are refused.

## Token formats

`prova_<kind>_<public id>_<secret>` where kind is `agt` (agent), `tok` (API token) or `upl`
(upload). Only a SHA-256 of the secret is stored; the public id finds the row. OAuth uses
`pac_` (codes), `pat_` (access) and `prt_` (refresh), also stored hashed.

## CI with GitHub Actions

As a team admin, create a trust policy with `AccessService.CreateTrustPolicy` for the repositories (and
optionally a ref pattern such as `refs/heads/main`); the web UI no longer offers it
(ADR 0035). The workflow requests an OIDC token with
`permissions: id-token: write` and audience `PROVA_PUBLIC_URL`; `prova login --github-oidc`
does this. The token is verified against GitHub's keys on every request.
