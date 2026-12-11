# 0019. Usage: storage and activity

Status: Proposed (2026-12-11)

## Context
Teams want to see how much evidence each application stores, the team total, how it grows,
and who publishes proofs. Hosted plans will limit storage per tier, so the numbers must be
the ones a limit is checked against, without putting plans or tiers in the engine.

## Decision
- **One measure of storage**: the bytes of ready evidence, blobs (`size_bytes`) plus inline
  bodies kept in Postgres (notes, logs, HTTP exchanges). Unfinished uploads do not count.
- **Now is computed** from `evidence` on every request: totals and breakdowns by
  application, evidence type, repository (a proof counts for the first repository it links
  to), age (7, 30, 90, 365 days) and the largest proofs.
- **History is recorded.** Deleted evidence leaves no trace, so `usage_daily` keeps, per
  team, day (UTC), application and evidence kind, the bytes and items stored. The worker
  rewrites today's rows every hour (`worker.Options.UsageInterval`), so a day keeps its last
  run; a day without a run shows the day before it. Migration 0007 rebuilds the past from
  the evidence stored when it runs (evidence deleted earlier is missing from it). Rows have
  no foreign key to `apps`: a deleted application's rows count as proofs without an
  application, like its proofs.
- **Activity is computed** from `proofs` for the period: proofs published per day (weeks in
  the UI past 90 days) with passed and failed, per author (agents with their sponsor,
  people, CI, tokens) and per application, with the evidence those proofs store.
- **Access (ADR 0018).** Every number covers only the applications the caller may see;
  asking for a hidden application is `not_found`. The one exception is the team total next
  to a storage limit (`StorageQuota.team_bytes`), since the limit applies to the team.
- **Limits are a distribution's.** `api.Options.StorageQuota` returns a team's limit (bytes,
  a label, a link to change it); the engine sets none and shows no limit. Enforcing a limit
  is also the distribution's (`Interceptors`, `Middleware`), with
  `store.TeamStorageBytes` for the team's total.
- `GetUsage` needs `proofs:read`. The page is "Usage" in the top navigation.

## Consequences
- Storage history starts when a team first had evidence, and is exact from the day this
  version runs; earlier days miss evidence deleted before it.
- Retention (deleting evidence past an age) is not part of this decision; the age
  breakdown shows what a retention rule would remove.
