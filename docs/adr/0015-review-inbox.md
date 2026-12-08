# 0015. Review inbox: folders by pull request state, and viewed proofs

Status: Accepted (2026-12-08)

## Context
The proofs list grows with every pull request, and proofs of merged pull requests stay on
it forever. People asked that a proof leave the main list once its pull request is merged,
and to see which proofs they have not looked at yet and what state each pull request is in.

## Decision
- **Pull request state.** `pull_requests.state` is `open`, `draft`, `merged` or `closed`
  (draft is new: GitHub's open + `draft: true`). The GitHub App's `pull_request` webhook
  keeps it current (closed, reopened, converted_to_draft, ready_for_review, …). As a
  fallback the worker re-syncs pull requests that are not merged or closed every 10 minutes
  (`PROVA_PR_REFRESH_INTERVAL`), each at most every 30 minutes: through the App when it
  covers the repository, otherwise with GitHub's anonymous API, which works for public
  repositories only and allows 60 requests an hour, so at most 8 per refresh
  (`PROVA_PR_REFRESH_PUBLIC`, `-1` turns it off). Pull requests GitHub will not show
  (private without the App) or rate limits are skipped until the next refresh.
- **Folders.** A proof is in the *Inbox* when it has no pull request or any of its pull
  requests is open, a draft or not synced yet; in *Merged* when all of them are merged or
  closed and at least one is merged; in *Closed* when all were closed without merging. The
  folder is computed in SQL from the links, not stored, so it can never drift.
  `ListProofs` takes `folder` and returns counts per folder on the first page; without a
  folder it lists everything, as before, so agents and old clients see no change.
- **Viewed.** Each person has their own viewed state per proof (`proof_views`, keyed by
  `user:<id>`; the operator has one too). Opening a proof in the web UI marks it viewed
  (`SetProofsViewed`); people can mark proofs as new again. Agents, CI and tokens have no
  viewed state. `SetProofsViewed` needs only `proofs:read` because it changes nothing others
  see; other teams' proofs are `not_found`.
- **UI.** The proofs page has Inbox, Merged and Closed tabs with counts and "N new" on the
  inbox, a "New only" filter and "Mark all as viewed". Unopened inbox proofs have an iris
  dot and a bolder title. Each pull request shows its state as an outlined label next to
  its number (open in mint, draft dashed, merged in iris, closed in grey), kept apart from
  the filled proof status badges.

## Consequences
- Viewed is "opened at least once"; a proof that changes after it was opened stays viewed.
  If people want "updated since you looked", compare `view_time` with `update_time` later.
- Self-hosted deployments without the App call api.github.com anonymously for public
  repositories they link proofs to; set `PROVA_PR_REFRESH_PUBLIC=-1` to avoid that.
