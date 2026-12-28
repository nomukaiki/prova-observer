# 0059. Usage analytics only where the host turns them on

Status: Proposed (2026-12-28)

## Context
The hosted service wants to know which parts of the web UI people use, with Lupa
(https://github.com/nomukaiki/lupa-observer). The web UI is this repository's, and other people
host it themselves: their use is nobody else's business. The UI's addresses also hold team
names, proof ids and repository names, and Lupa records addresses unless told otherwise.

## Decision
- `api.Options.Lupa` (origin and write key) adds Lupa's script to the page. It is nil by
  default and the engine's own binaries never set it, so a self-hosted Prova has no analytics
  script and sends nothing. There is no environment variable for it.
- The UI names every page itself (`usePage` in `web/src/analytics.ts`) with a fixed name such as
  "Proof" or "Settings: People". Lupa's automatic page views, which send the address, are off.
- A few actions are counted where the API call succeeds, with counts and fixed words only:
  `proof_reviewed`, `review_requested`, `comment_added`, `application_created`, `person_invited`.
- Clicks are recorded as a position on a named page, for heatmaps. Nothing is stored in the
  browser (`data-persistence="memory"`), and people are not identified.
- With Lupa on, the page's Content-Security-Policy also allows Lupa's origin for scripts and
  connections, and its Referrer-Policy is `same-origin`, so the next site is not told the team's
  address. The pages for signing in an MCP client keep their strict policy and have no analytics.

## Consequences
- Lupa's script runs in the signed-in UI, so whoever controls Lupa's origin controls that page.
  A host should turn it on only for a Lupa it runs itself.
- It loads after the UI's own script: when Lupa is slow, blocked or down, Prova works the same.
- Each page load counts as a new visitor, because nothing is remembered between loads.
- A browser still tells Lupa's server the origin it sends from, which has the team's address in
  it, as it does for any request to another site. Lupa checks it and does not store it.
