# 0037. Approving pull requests after approving a proof

Status: Accepted (2026-12-14)

## Context
Once a person approves a proof, the pull request it verifies is usually ready too. Joao asked
for an option to approve the pull request from the proof, like *Post on PR* (ADR 0031). Two
GitHub rules shape it: authors can never approve their own pull request, and the reviewer of
a proof is often the person who opened the pull request (an agent opened it with their
token). Prova also has no user token for GitHub, only its App.

## Decision
- **The App approves.** *Approve PR #n* (*Approve the pull requests* for several) sits next to
  the approved badge in both action bars. The GitHub App submits an `APPROVE` review on the
  proof's open pull requests in repositories with the App: "Prova: proof approved — **who**
  approved the proof [title](link) for commit `abc1234`". It never repeats the review note.
  Because the App, not the person, is the reviewer, it works on pull requests the person
  opened. GitHub refuses only pull requests the App opened itself; Prova says so.
- **Ask first**, as for Post on PR: a confirmation dialog with "Don't ask again" (bottom left,
  saved only on confirm) that turns on the app's automation `pr_approve` for team admins and
  stops the dialog in that browser for others.
- **Changed after the proof.** When a pull request's head is not the commit the proof ran on
  (`ProofPullRequestApproval.outdated`), the dialog always shows, with a warning and no "Don't
  ask again", and the automation skips that pull request.
- **Automatically.** `pr_approve` (off by default) approves on its own: approving a proof
  queues `pr_approve` for 15 seconds; the worker approves the open pull requests that do not
  have Prova's approval for this review yet and did not change after the proof.
- **Undo dismisses.** When a proof's approval is undone or changed, the same job dismisses the
  reviews Prova submitted for it ("The Prova proof is no longer approved."), so GitHub does not
  keep an approval Prova no longer stands behind. Merged or closed pull requests keep theirs.
- **Record.** `proof_pr_approvals` (migration 0016) keeps each review with the proof review it
  follows (`reviewed_at`), who asked (empty when automatic), its link and `dismissed_at`.
  `Proof.pull_request_approval` (GetProof, approved proofs only) says whether a pull request is
  left to approve, whether it is automatic, whether one changed after the proof, and links the
  approvals; the action bar shows "✓ PR #n approved ↗".
- **No merge.** Prova approves; merging stays with people and their tools.
- **Permissions.** The App already has *Pull requests: write*, which covers reviews and
  dismissals; nothing changes for existing installations.

## Consequences
- The approval shows on GitHub as the App's (`<app>[bot]`), not the person's. Whether it
  satisfies a branch protection rule that requires approvals depends on GitHub's rules for
  App reviewers and the repository's settings; repositories that require code-owner reviews
  still need a code owner.
- Dismissing a review on a protected branch may need rights the App lacks; the job then
  retries and logs the failure, and the approval stays on GitHub.
