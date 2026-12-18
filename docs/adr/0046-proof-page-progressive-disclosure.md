# 0046. A calmer proof page: page header, tabs and progressive disclosure

Status: Accepted (2026-12-18)

## Context
The proof page put everything up front, in small type: the breadcrumb with the repository and
the pull request's full title, the title, status and data badges, the environment, its URL,
the commit, the author, the review bar with three icon buttons, the "Hand off to your coding
agent" box (even when it had nothing to hand off), then the whole summary, preconditions and
expected/actual cards, steps and comments. On a phone a reviewer scrolled past a screen of
metadata before the first piece of evidence.

We follow Atlassian's design system, which the team likes for this kind of product:
- Page header: breadcrumbs, title, then actions; one header per page
  (atlassian.design/components/page-header).
- Tabs to group related content people use regularly, few of them, short labels, with what
  applies to every tab above the tab line (atlassian.design/components/tabs).
- Lozenges only for states that must be noticed (status), tags or plain text for metadata
  (atlassian.design/components/lozenge).
- One primary call to action per area (atlassian.design/components/button).
- Spacing on the 8 px scale, grouping by proximity (atlassian.design/foundations/spacing);
  body text at 14-16 px, 12 px only for fine print (atlassian.design/foundations/typography).

## Decision
- **Header.** Breadcrumb = the application only. Title. One row of what says where the proof
  stands: its status, closed, round, blockers, and each pull request as a compact `PR #n`
  chip with its state (the repository and the PR's title move to Details). Then the review
  actions: Approve, Request changes ("Changes…" on phones), Reject, and a "…" More actions
  menu holding Close/Reopen, Move and Delete (Restore and Delete forever stay visible in the
  trash). The bar has no frame in the header.
- **Summary** under the header, cut to three lines with Show more.
- **Tabs**: Evidence (default; the steps and evidence), Scenario (preconditions, expected,
  actual; only when the proof has them), Comments (open count), Details (pull request and
  repository, environment and URL, commit, author, created/updated, closed by, data
  sensitivity, the proof it replaces, proof id). The open tab is kept in `?tab=` (replaced, not
  pushed) so reload and shared links keep it. Links to `#comments` and `?comment=` links open
  the Comments tab. Arrow keys move between tabs.
- **Hand-off box only when there is something to hand off**: the proof was sent back
  (changes requested or rejected), it has open comments, or it was approved and the approval
  can be (or was) posted on an open pull request. Not reviewed with no comments, or approved
  with nowhere to post, shows no box. A replaced proof shows it only to say where the review
  was posted. When the proof was sent back the box no longer repeats the verdict (the banner
  above says it), and the prompt text is folded under "Show the prompt"; Copy prompt stays.
- The bottom action bar and the repeated outcome show under the Evidence tab only, where a
  reviewer finishes reading.
- Warnings that change how to handle the proof (deleted, possibly sensitive data, a newer
  proof replaces this one, review lanes) stay up front.

## Consequences
- Fewer things compete on first view, and phones show evidence much sooner.
- Metadata is one tap away instead of on screen; anyone looking for the commit or
  environment finds it under Details.
- `CloseButton` is gone from `ProofReview.tsx`; Close lives in the More actions menu.
