# 0043. A full team storage keeps agents working

Status: Accepted (2026-12-16)

## Context
A distribution that limits a team's storage (ADR 0019, 0029) refused new evidence past the
limit with `resource_exhausted`. Agents then stopped in the middle of a proof, retried, or
reported an error to the person they work for, who usually cannot free storage. The project
owner decided (2026-12-16) that at the limit the team's admins are told by e-mail and new
uploads are silently ignored.

## Decision
- **`api.Options.StorageFull(ctx, team, addBytes)`** tells the engine that evidence of that
  size would not fit. The engine still answers `AddEvidence` and `CreateUpload` with
  success, so agents carry on, but keeps nothing: the evidence row is created in a new state,
  `not_stored` (`EVIDENCE_STATE_NOT_STORED`), with no text, HTTP exchange, blob or URL, and
  size 0.
- **Uploads** to such evidence work like any other tus upload: offsets advance and the last
  part completes it, but the bytes are read and discarded. `GetUpload` reports
  `NOT_STORED`.
- **Reviewers** see the item in the proof with its title and "Not stored: the team's storage
  was full when this was added". It never appears in the gallery, the PR description's
  embeds or the storage numbers.
- **Telling the team** (who, how, how often) is the distribution's, from the same hook.
- Without the hook, or if it fails, evidence is stored as before.

## Consequences
- An agent is not told that its evidence was dropped; the proof page and the e-mail are
  where people find out. Evidence is not stored later when space frees up: the agent adds it
  again.
- Distributions that refused evidence in an interceptor should move to this hook.
