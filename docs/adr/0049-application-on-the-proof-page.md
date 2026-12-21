# 0049. The application at the top of the proof page

Status: Accepted (2026-12-21)

## Context
The breadcrumb of the proof page (ADR 0046) held the application's name alone, in small type
that did not say what it was, so reviewers coming from All proofs did not see which
application a proof was in or that they could open it. A proof without an application only
showed "All proofs"; filing it was hidden in the More actions menu.

## Decision
- The breadcrumb is the list, then the application: `All proofs / storefront` when the proof
  was opened from All proofs (the link keeps that list's view and filters), otherwise
  `Applications / storefront`. The application is larger, bold, with an icon, and opens the
  application's page.
- A proof without one says **No application**, with an **Add to an application** menu beside
  it for people (not in the trash): the applications they can edit, then **New
  application…**. Picking one files the proof at once; More actions > Move changes it later.
- New application opens the same dialog as the Applications page, with the proof's
  repositories ticked when they have no application, so their next proofs are filed too.
  People who are not team admins name the new application in the Move dialog instead, as
  creating one with repositories is for admins.

## Consequences
- No API change: `MoveProofs`, `ListApplications` and `CreateApplication` already do this.
- The New application dialog moves to `web/src/components/CreateApplication.tsx`.
