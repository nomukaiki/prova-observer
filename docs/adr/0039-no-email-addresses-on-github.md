# 0039. No e-mail addresses on GitHub

Status: Accepted (2026-12-15)

## Context
An agent acts for the person who connected it (its sponsor), and Prova named it after both:
"Claude (for ana@example.com)". That name is stored with the proofs, comments and reviews the
agent writes, and Prova's summary comment shows it under each proof. On public repositories
the comment is public, so it published the sponsor's e-mail address on every pull request with
a proof. The owner asked (2026-12-15) that pull requests never show their address.

## Decision
- An agent is named for its sponsor by **display name**: "Claude (for Ana Lima)". When the
  sponsor has no display name (or it looks like an address), the agent is named by its client
  alone: "Claude". `auth.AgentName` builds it; the address is never part of it.
- Everything Prova posts on GitHub (the summary comment, hand-off comments) and the Proof
  section agents put in pull request descriptions passes through `github.HideEmails`: an
  agent's " (for address)" is dropped and any other address becomes "someone". This covers
  names stored before this change and people whose display name is an address.
- Migration 0018 rewrites stored names ("(for address)" becomes "(for display name)", or is
  dropped) and schedules every pull request comment to be posted again, so comments already on
  GitHub lose the address after the deploy. A comment that was deleted on GitHub is posted
  afresh.
- People still see sponsors' addresses inside Prova where it matters (team access lists); that
  is team-only.

## Consequences
- GitHub keeps the edit history of a comment, so an edited comment still shows the old text to
  anyone who opens "edited". To remove an address from the history, delete the comment (Prova
  posts it again) or delete the revision on GitHub.
- Refreshing every comment once re-runs the proof check on those pull requests too; jobs are
  spread two seconds apart.
