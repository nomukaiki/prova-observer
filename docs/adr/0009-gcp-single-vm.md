# 0009. GCP deployment: one VM running the Compose stack

Status: Accepted (2026-12-05)

## Context
The first production deployment needs to be cheap, simple to operate and close to what
self-hosters run. Prova has one stateful dependency (Postgres) plus evidence objects.

## Decision
`deploy/gcp/` follows Sancho's layout: Terraform creates one Compute Engine VM that runs the
portable Compose stack (`deploy/compose/compose.prod.yaml`) behind Caddy. Images are built by
Cloud Build into Artifact Registry; a deployer agent on the VM rolls out the version set in
instance metadata. Secrets are generated on the VM and kept in Secret Manager, never in
Terraform state. Evidence goes to a GCS bucket through the VM's service account; Postgres
lives on a persistent disk with daily snapshots.

## Consequences
One VM is a single point of failure; restore from a disk snapshot. Moving to Cloud SQL or
Kubernetes (the Helm chart) later only changes where Postgres and the services run, since
evidence is already in GCS.
