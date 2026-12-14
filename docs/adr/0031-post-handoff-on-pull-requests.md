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
  #n* (*Post on the pull requests* for several), each button under its text. It asks first
  in a plain confirmation dialog whose "Don't ask again" turns on the app's automatic posting
  for team admins (so later send-backs post on their own and the button posts without
  asking), and for others stops the dialog in that browser (`localStorage`
  `prova.handoff.noask`). Comments Prova posted on its own read "Posted automatically", with the reason (the
  application's automation) and a link to that setting; the status also shows once a newer proof
  replaces the proof.
- **A new comment, not the summary.** Prova's summary comment is edited in place and so does
  not notify; agents and people watching a pull request react to new comments. The hand-off
  starts with `<!-- prova:handoff -->`, so it is never mistaken for the summary
  (`<!-- prova:summary -->`).
- **What it says.** Who sent which proof back (linked), how many review comments are open,
  and one line for the agent: read the review with Prova's `get_proof` for proof `<id>`.
  `get_proof` (MCP) returns `next_step` for a proof sent back that no proof replaces yet:
  read the note and the comments, fix them, create a proof that supersedes it, reply to the
  comments and refresh the Proof section. The comment never repeats the review note or the
  comments: comments on public repositories are public, while Prova requires sign-in.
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

## Update: resolve, reply only when needed

The hand-off prompt, the card, `get_proof`'s `next_step`, the MCP instructions and the skill no
longer ask agents to reply to every comment. Agents resolve the comments they addressed and reply
only when they disagree, cannot do what a comment asks, or need to ask something; replying to
each comment made reviewers read a reply per change. This also replaces the "reply to each
comment" wording of ADR 0023's prompt.

## Update: approvals are posted too (2026-12-14)

Joao asked that approving a proof can also be posted on the pull request, as a comment like
the one for requested changes, rather than as an approving review by the App. The hand-off
now covers every verdict: an approved proof shows the GitHub comment ("Prova: proof
approved", nothing to change unless it names open review comments) with *Post on PR*, and
the `pr_handoff` automation, now titled *Post the review on pull requests*, posts approvals
as well as send-backs. `Proof.handoff` is set for approved proofs; `PostHandoff` accepts
them. Prova never submits a GitHub review, so it cannot approve on anyone's behalf.
