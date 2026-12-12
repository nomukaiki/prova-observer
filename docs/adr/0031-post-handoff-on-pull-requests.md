# 0031. Posting the review hand-off on pull requests

Status: Accepted (2026-12-12)

## Context
When a person requests changes on a proof or rejects it, the proof page shows a hand-off for
the coding agent (ADR 0024): what the prompt carries and a Copy prompt button. Joao often has
an agent watching the pull request (an agent session subscribed to its comments, a CI bot),
and asked for an option to post that hand-off on the pull request, so the agent picks up the
review without anyone pasting a prompt.

## Decision
- **Post on PR.** A proof sent back (changes requested or rejected) with an open pull
  request shows two options side by side under the review summary: the prompt with *Copy
  prompt*, and the GitHub comment as it will read (`ProofHandoff.comment`) with *Post on PR
  #n* (*Post on the pull requests* for several), each button under its text. It opens a dialog that says where the comment goes and what it
  carries. Its checkbox, "Don't ask again", turns on the app's automatic posting for team
  admins (so later send-backs post on their own and the button posts without asking), and
  for others stops the dialog in that browser (`localStorage` `prova.handoff.noask`). `ProofService.PostHandoff`
  posts a new comment, as the GitHub App, on each linked pull request that is not merged or
  closed and whose repository has the App. People only (editors of a restricted app, as for
  reviewing). It answers `failed_precondition` when the proof was not sent back, the server
  has no App or no pull request qualifies, and `unavailable` when GitHub took none of the
  comments. Posting again posts a new comment (*Post again*).
- **A new comment, not the summary.** Prova's summary comment is edited in place and so does
  not notify; agents and people watching a pull request react to new comments. The hand-off
  starts with `<!-- prova:handoff -->`, so it is never mistaken for the summary
  (`<!-- prova:summary -->`).
- **What it says.** Who sent which proof back (linked), how many review comments are open,
  and the prompt: read the review with `get_proof` and `list_comments`, make the changes,
  publish a proof that supersedes it, reply to the comments and update the Proof section. It
  never repeats the review note or the comments: comments on public repositories are public,
  while Prova requires sign-in. The agent reads them through Prova's MCP server.
- **Automatically.** The application automation `pr_handoff` (off by default; Applications →
  Automation, or "Don't ask again" in the Post on PR dialog for team admins) posts it on its own: a review
  that sends a proof back queues `pr_handoff` for 15 seconds, like the Slack notification,
  and the worker posts on that app's pull requests unless the review was undone or changed,
  or the pull request already has a hand-off for this review.
- **Record.** `proof_handoffs` (migration 0014) keeps each comment with the review it answers
  (`reviewed_at`), who posted it (empty when automatic) and its link. `Proof.handoff` (GetProof,
  proofs sent back only) says whether it can be posted, whether it is automatic and where it
  was posted for the current review; the hand-off box lists those links.
- **Permissions.** The App already has *Pull requests: write*, which covers comments on pull
  requests; nothing changes for existing installations.

## Consequences
- An agent that watches a pull request gets a clear, self-contained instruction when a proof
  is sent back; the Prova skill names the comment so agents treat it as the request.
- Without the App (self-hosted without one, public repositories synced anonymously) only Copy
  prompt is offered, with a hint to install the App.
- A reviewer who sends back several proofs of one pull request posts one comment per proof.
