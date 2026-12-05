#!/usr/bin/env bash
# Creates $PROVA_DATA_DIR/.env with random secrets, if it does not exist yet.
#
#   PROVA_DATA_DIR=/srv/prova PROVA_DOMAIN=prova.example.com deploy/vm/init-env.sh
#
# The file is the only copy of the secrets on a plain VM: back it up. (The GCP deployment
# keeps it in Secret Manager instead.) Add the OIDC client (sign-in for people) and the
# GitHub App afterwards; until then sign in with PROVA_ADMIN_TOKEN.
set -euo pipefail

: "${PROVA_DATA_DIR:?set PROVA_DATA_DIR}"
: "${PROVA_DOMAIN:?set PROVA_DOMAIN (DNS name pointing at this host)}"
env_file="$PROVA_DATA_DIR/.env"

mkdir -p "$PROVA_DATA_DIR"
if [[ -s "$env_file" ]]; then
  echo "$env_file exists, keeping it"
  exit 0
fi

rand() { head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n'; }

umask 077
cat > "$env_file" <<ENV
PROVA_DOMAIN=$PROVA_DOMAIN
PROVA_DATA_DIR=$PROVA_DATA_DIR
PROVA_TEAM_NAME=${PROVA_TEAM_NAME:-Prova}
PROVA_ADMIN_TOKEN=$(rand)
PROVA_SIGNING_KEY=$(rand)
PROVA_MCP_CLIENT_SECRET=$(rand)
POSTGRES_PASSWORD=$(rand)
PROVA_OIDC_ISSUER=https://accounts.google.com
PROVA_OIDC_CLIENT_ID=
PROVA_OIDC_CLIENT_SECRET=
PROVA_ALLOWED_DOMAINS=
ENV
echo "wrote $env_file (admin token: grep PROVA_ADMIN_TOKEN $env_file)"
