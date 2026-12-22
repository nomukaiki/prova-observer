# Deployment

Prova needs Postgres 15+ and an object store (a directory, or Google Cloud Storage or a
GCS-compatible server). Images are built from `deploy/docker/Dockerfile`, one target per
service: `api`, `mcp`, `worker`, `migrate`, `seed`, `cli`.

## Pick a release

Deploy a tagged release rather than a commit of `main`. Releases are listed at
https://github.com/nomukaiki/prova-observer/releases with upgrade notes; tags follow
semantic versioning (`vMAJOR.MINOR.PATCH`, still `v0.x` while APIs may change).

```bash
git clone --branch v0.1.55 https://github.com/nomukaiki/prova-observer   # or: git checkout <tag>
export PROVA_VERSION=v0.1.55   # image tag, and the version /healthz and the UI footer show
```

To upgrade, check out the new tag, read its release notes and redeploy: migrations run on
start (the `migrate` service, or the Helm pre-upgrade hook) and only move forward, so back
up Postgres first. Distributions pin the Go module the same way:
`go get github.com/nomukaiki/prova-observer@v0.1.55`.

No images are published yet: build them from the tag (`docker compose build`, or
`docker build --target <service> --build-arg VERSION=$PROVA_VERSION -f deploy/docker/Dockerfile .`)
and push them to your registry.

## Docker Compose (evaluation)

`compose.yaml` runs Postgres, migrate, api, mcp and worker on one host with evidence on a
volume. `make up` creates `.env` with fresh secrets. Put a TLS-terminating proxy in front of
port 8080 and set `PROVA_PUBLIC_URL` to the public https origin.

## Any Linux VM (Docker Compose + Caddy)

`deploy/compose/compose.prod.yaml` is a production overlay for one host: data under
`PROVA_DATA_DIR` (put it on a persistent disk), images from a registry when
`PROVA_IMAGE_PREFIX`/`PROVA_VERSION` are set, and Caddy as the only public entry point
(HTTPS for `PROVA_DOMAIN`, Let's Encrypt certificates, everything proxied to the api).

```bash
sudo deploy/vm/install-docker.sh
PROVA_DATA_DIR=/srv/prova PROVA_DOMAIN=prova.example.com deploy/vm/init-env.sh
docker compose -f compose.yaml -f deploy/compose/compose.prod.yaml \
  --env-file /srv/prova/.env up -d --build
```

`init-env.sh` generates the secrets and an admin token. Add the OIDC client (and, if you use
it, the GitHub App) to the `.env` afterwards and run `up -d` again.

## Kubernetes (Helm)

```bash
helm install prova deploy/helm/prova \
  --set publicURL=https://prova.example.com \
  --set existingSecret=prova-secrets \
  --set storage.gcs.bucket=my-prova-evidence \
  --set ingress.enabled=true --set ingress.host=prova.example.com
```

The chart runs migrations as a pre-install/pre-upgrade hook and exposes only the api. Use
`storage.type=gcs` for more than one api replica (with Workload Identity via
`serviceAccount.annotations`), or `storage.type=local` with a volume.

## Required settings for a reachable deployment

| Variable | Why |
|---|---|
| `PROVA_PUBLIC_URL` | OAuth issuer, MCP resource URL, links in PR comments |
| `PROVA_SIGNING_KEY` | Signs evidence links; same value on every api replica |
| `PROVA_MCP_CLIENT_SECRET` | Token exchange between mcp and api |
| `PROVA_OIDC_CLIENT_ID`, `PROVA_OIDC_CLIENT_SECRET` | Browser sign-in (redirect URI `<origin>/auth/callback`) |
| `PROVA_ALLOWED_DOMAINS` | E-mail domains whose people join without an invitation (empty: admins invite everyone after the first person) |

To take team and application roles from your identity provider instead of inviting people, set
`PROVA_OIDC_ROLES_CLAIM` and `PROVA_OIDC_ROLE_MAP` ([auth.md](auth.md#roles-from-the-identity-provider)).
A mistake in them stops the api at startup with a message that names the setting.

Without sign-in and without `PROVA_ADMIN_TOKEN` the api only starts on localhost.

`PROVA_EVIDENCE_EMBEDS=false` turns off embed links (ADR 0016): long-lived links to
synthetic screenshots and videos that agents put in pull request descriptions. GitHub only
shows those images when it can reach the deployment.

Optional: the GitHub App ([github-app.md](github-app.md)) and MCP usage monitoring with
Sancho (`SANCHO_TOKEN`, `SANCHO_ENDPOINT`; arguments and results are never sent, agent and
team ids are hashed). Without any configuration, team admins can also send their team's MCP
usage to their own Sancho server from Settings > Sancho (ADR 0042);
`PROVA_SANCHO_DEFAULT_ENDPOINT` changes the collector offered there.

MCP clients can subscribe to events once a team admin turns them on ([mcp-events.md](mcp-events.md)).
Webhooks are sent by the api process, which then needs outbound https.
