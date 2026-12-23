# 0054. All proofs is one list, newest first

Status: Proposed (2026-12-23)
Changes the grouping by app in ADR 0011 and 0013.

## Context
All proofs (`/proofs`) grouped its proofs by app, with apps in alphabetical order. The newest
work could sit far down the page, and with several pages loaded a new proof could appear in
any group.

## Decision
- All proofs is one list in the order the API returns: newest first by creation time, across
  apps and pages, in New, Ready and Archived. Each row starts with its app's name, which links
  to the app, or "No app".
- Deleted lists the last deleted proof first, since its rows show when they were deleted.
- Other rows show when the proof was created, not when it last changed, so the times agree
  with the order. Editing or moving a proof does not move it up the list.
- One "Select all" above the list replaces the checkbox per app. It selects the proofs loaded
  so far. To act on one app, pick it in the application filter.
- The application filter offers "No app", the text such rows carry, for proofs without an app
  (`ListProofsRequest.without_app`, counted in `ListAppsResponse.without_app_count`).

## Consequences
The per-app proof counts are no longer in the list; the application filter still shows them.
`ListProofs` page tokens for the Deleted folder now hold the deletion time.
