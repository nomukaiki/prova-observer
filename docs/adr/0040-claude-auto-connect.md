# 0040. Claude auto-connect (trusted identity issuers)

Status: Accepted (2026-12-15)

## Context
Claude Team and Enterprise organizations can connect all their members to a connector at
once ("auto-connect", Anthropic's Enterprise Managed Auth). Claude signs an identity
assertion (an ID-JAG JWT) for the member under an issuer URL that belongs to the Claude
organization, `https://identity.anthropic.com/issuers/<issuer-id>`, and presents it at the
connector's token endpoint with the JWT bearer grant (RFC 7523). The connector must be told to
trust that issuer: Claude's setup asks an admin to "add this URL in Prova as a trusted
issuer", with an optional tenant ID. Prova already registers Claude through its Client ID
Metadata Document (ADR 0033), which auto-connect requires. The owner asked (2026-12-15) to
allow this from the settings page where Claude is added.

Spec: https://claude.com/docs/connectors/building/enterprise-managed-auth and the MCP
enterprise-managed authorization extension.

## Decision
- **Settings > MCP clients > Claude auto-connect.** Team admins add and remove trusted issuer
  URLs (`AccessService.Add/Remove/ListTrustedIssuers`, table `oauth_trusted_issuers`); members
  see whether it is on. Only Claude issuer URLs are accepted (https, exact host
  `identity.anthropic.com`, path `/issuers/<id>`), at most 20 per team. Having at least one
  issuer is what turns it on. The Claude pane of Add MCP client links to it.
- **No tenant ID.** Each team has its own authorization server issuer (its own origin, the
  `aud` of the assertion), so the audience already picks the team; `aud_tenant` is ignored and
  admins leave Claude's Tenant ID field empty. Several teams may trust the same Claude
  organization.
- **Token endpoint.** `oauth.Options.Organization` (the team of the request) turns the grant
  on and adds `urn:ietf:params:oauth:grant-type:jwt-bearer` to `grant_types_supported`. Checks,
  in the guide's order: issuer is an exact match for one the team trusts (before any key is
  fetched); keys only from `<iss>/.well-known/openid-configuration` (its `issuer` must equal
  `iss`; `jwks_uri` https on the issuer's host; cached per Cache-Control, refetched for an
  unknown kid at most once a minute; header keys ignored); ES256 or RS256 signature; `typ`
  `oauth-id-jag+jwt`; `aud` exactly the team's issuer, alone; `client_id` equals the request's;
  `sub` present; `exp`/`iat`/`nbf` with 60 s skew and at most 10 minutes of life; `jti`
  accepted once (`oauth_assertion_jtis`, kept until expiry); every `resource` value and the
  `resource` parameter name the team's `/mcp` (trailing slash, host case and default port
  ignored). Failures are `invalid_grant` (`invalid_target` for the parameter), with a
  description Claude shows the admin when they test the connection.
- **Who it signs in.** Claude's `sub` is opaque, so the member is found by the assertion's
  `email` (whole address, case ignored) among the team's members, and only when Prova has
  verified that address itself (an issuer URL is not a secret). Otherwise `access_denied`.
  Nobody is created or added to the team.
- **What it issues.** Like the consent flow, the token goes to the member's OAuth agent for
  that client (created if needed, sponsored by them) — people never act through MCP. Only an
  access token (an hour); no refresh token: Claude asks for a new assertion. Scopes are the
  request's, else the assertion's, else all agent scopes.

## Consequences
- Removing an issuer, removing a member or revoking the agent stops new tokens at once;
  tokens already issued last at most an hour.
- Not done: identity provider-issued assertions (Okta Cross App Access; would match `iss` +
  `sub`), express admin setup (`ema_issuer:manage` scope and setup endpoint), and the setup
  guide Anthropic links from a directory listing.
