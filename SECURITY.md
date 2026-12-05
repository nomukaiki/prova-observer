# Security policy

## Supported versions

Prova is pre-1.0. Security fixes go to the latest release and `main`.

## Reporting a vulnerability

Please **do not** open a public issue, pull request or discussion.

Report it privately through GitHub:
**Security → Report a vulnerability** on this repository
([private vulnerability reporting](../../security/advisories/new)).

Include what is affected (service, version or commit), how to reproduce it, and the impact
you expect. We aim to acknowledge reports within 3 working days and to agree on a
disclosure date with you once a fix is ready.

## Scope

In scope: the api, MCP server, worker, CLI, migrations, web UI, protocols, the GitHub App
integration and the deployment configuration in this repository. Hosted services run by
third parties on top of Prova are out of scope here; report those to their operators.

## What Prova stores

Proofs often contain screenshots, videos, HTTP exchanges and logs taken from real
environments. Treat a Prova deployment like any system that may hold customer data:

- Configure sign-in (`PROVA_OIDC_*`) and serve it over TLS. Without sign-in and without
  `PROVA_ADMIN_TOKEN` the api refuses to start on anything but localhost.
- Evidence is served only through short-lived signed links (15 minutes) and never embedded
  in GitHub comments, which may be public.
- Uploaded HTML, SVG and other active content is always downloaded as an attachment with a
  sandboxing Content-Security-Policy, never rendered on Prova's origin.
- Evidence not flagged `synthetic` marks its proof "possibly sensitive" in the UI, API and
  PR comment. Redaction and retention policies are not part of v1.

See [docs/auth.md](docs/auth.md) for identities, tokens and scopes.
