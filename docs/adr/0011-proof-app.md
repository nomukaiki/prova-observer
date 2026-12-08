# 0011. An optional app label on proofs

Status: Accepted (2026-12-07)

## Context
A proof links to repositories and pull requests, which says where the change lives but not
what was tested when a repository holds several applications (a web UI, an API, an MCP
server, a mobile app). People reading the proofs list want to see at a glance which
repository and which application a proof is about, and to filter by them.

## Decision
- Proofs get one optional free-text `app` (at most 64 bytes, one line, trimmed), set by the
  author on `CreateProof` / `UpdateProof` and the MCP `create_proof` / `update_proof` tools.
  There is no registry of apps: the names in use are whatever proofs carry, listed with
  counts by `ProofService.ListApps` (optionally for one repository).
- `ListProofs` filters by `app`, case-insensitively.
- The web UI shows the repository, pull request and app above each proof title and in the
  proof's breadcrumb; each label filters the list.

## Consequences
Names can drift ("web" and "frontend"); the agent skill asks agents to reuse the same name.
If teams need fixed app names, owners or per-app settings later, a registered `apps` table
can replace the free text without changing the wire format.
