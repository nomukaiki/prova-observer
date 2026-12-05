# 0002. Single-team engine, multi-team hosting in prova-cloud

Status: Accepted (2026-12-05)

## Context
Prova is open core. Self-hosting teams need a simple deployment; the hosted service needs
sign-up, team names and subdomains on one shared deployment.

## Decision
The engine serves one team per deployment: no sign-up, team names, subdomains or team
switching. The team is created on first start and the first person to sign in becomes
owner. `org_id` stays in every table and every query filters by it. prova-cloud resolves
teams from the host through `api.Options.ResolveOrganization` and related hooks.

## Consequences
Self-hosting has no tenancy concepts to configure. Isolation code paths are exercised in
the engine's tests, so the hosted service builds on tested code.
