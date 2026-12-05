# Deployment

Prova needs Postgres 15+ and an object store (a directory, or Google Cloud Storage or a
GCS-compatible server). Images are built from `deploy/docker/Dockerfile`, one target per
service: `api`, `mcp`, `worker`, `migrate`, `seed`, `cli`.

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

## GCP (automated)

`deploy/gcp/` runs the same Compose stack on one Compute Engine VM in a dedicated project:

| Piece | What |
|---|---|
| `terraform/` | VM (Debian 12, shielded), static IP, VPC and firewall (80/443; SSH through IAP only), data disk with daily snapshots, Artifact Registry, releases bucket, evidence bucket (`PROVA_STORAGE=gcs` with the VM's service account), Secret Manager secret for the `.env` |
| `cloudbuild.yaml` | Builds the images and uploads the release bundle (compose files + `deploy/vm`) |
| `vm/prova-deployer.sh` | Agent on the VM: rolls out the version set in instance metadata, generates the `.env` on first run and keeps it in Secret Manager |
| `deploy.sh` | Builds the current commit with Cloud Build and rolls the VM to it |

```bash
PROJECT_ID=prova-prod-xxxx REGION=europe-west1 deploy/gcp/bootstrap-project.sh
# optional: domain = "prova.example.com" in deploy/gcp/terraform/terraform.tfvars, with an
# A record to the public_ip output (default <ip>.sslip.io)
terraform -chdir=deploy/gcp/terraform apply
deploy/gcp/deploy.sh
eval "$(terraform -chdir=deploy/gcp/terraform output -raw admin_token_command)"   # admin token
```

To change settings (OIDC client, GitHub App, Sancho token), add a new version of the
`env_secret` secret with the full `.env` and run `deploy/gcp/deploy.sh` again. Roll back with
`SKIP_BUILD=1 VERSION=<earlier version> deploy/gcp/deploy.sh`. To adopt a static IP reserved
earlier, set `address_name` (and `address_description` to its current description) and `terraform import google_compute_address.public
projects/<project>/regions/<region>/addresses/<name>` before the first apply.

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
| `PROVA_ALLOWED_DOMAINS` | Recommended: limit sign-in to your company domain |

Without sign-in and without `PROVA_ADMIN_TOKEN` the api only starts on localhost.

Optional: the GitHub App ([github-app.md](github-app.md)) and MCP usage monitoring with
Sancho (`SANCHO_TOKEN`, `SANCHO_ENDPOINT`; arguments and results are never sent, agent and
team ids are hashed).
