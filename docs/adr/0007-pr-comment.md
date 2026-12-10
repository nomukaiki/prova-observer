# 0007. One PR comment through a GitHub App, without evidence

Status: Accepted (2026-12-05); amended by ADR 0016 (Proof section in PR descriptions)

## Context
Reviewers live in the pull request. Comments on public repositories are public.

## Decision
A GitHub App keeps one comment per pull request, identified by a marker, edited in place.
Updates run in the worker, debounced for 30 seconds and skipped when unchanged. The comment
lists proofs with status, environment, evidence count and data flag, and links to Prova;
it never embeds evidence. The GitHub REST API is called with `net/http` and a self-signed
App JWT instead of an SDK.

## Consequences
Evidence stays behind sign-in. The App needs Pull requests write permission.
