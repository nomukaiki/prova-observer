# 0024. Reviewing and closing proofs; new proofs supersede reviewed ones

Status: Accepted (2026-12-11, revised 2026-12-12); agents with the reviewer role review too since ADR 0042

## Context
A reviewer reading a proof had its actions only in the top right corner, and nothing to say
"this is fine" or "this needs work". Review comments (ADR 0023) tell an agent what to change,
but the proof itself had no verdict, so lists could not show what still needs a look and
agents could not tell a sent-back proof from an accepted one. Changing a proof after it was
reviewed would also make the verdict meaningless: the reviewer judged what they saw. Joao
asked for review to feel like a pull request review, with closing as a separate action.

## Decision
- **Review** is a person's verdict on a proof, as on a pull request:
  - `approved`: nothing to change.
  - `changes_requested`: the change itself needs work; change the code and prove it again.
  - `rejected`: the proof does not show the change works (wrong scenario, missing or
    unconvincing evidence); prove it again.
  It carries the reviewer, the time and an optional note (at most 4000 bytes), stored on the
  proof (`proofs.review`, `reviewed_at`, `reviewer_*`, `review_note`, migration 0010).
  `ProofService.ReviewProof` sets it, or clears it (Undo) with an unspecified verdict.
- **People only.** Agents, CI and API tokens act for someone and never review their own work:
  `ReviewProof` is `permission_denied` for them. In a restricted app (ADR 0018) its editors
  review; viewers read and comment. A proof in the trash is restored before review.
- **A reviewed proof never changes.** `UpdateProof`, `SetProofStatus`, `AddEvidence`,
  `CreateUpload` and `DeleteEvidence` are `failed_precondition`, with a message that tells the
  agent to create a new proof. Closing, moving, linking pull requests, comments and deleting
  still work: they organise the proof without changing what was reviewed. Undo makes it
  changeable again.
- **Supersedes.** An agent answers changes requested or a rejection with a new proof:
  `CreateProofRequest.supersedes` names the earlier proof (`proofs.supersedes_id`,
  `ON DELETE SET NULL`). Without its own app or links, the new proof takes the earlier proof's
  app and pull requests. `Proof.supersedes` and `Proof.superseded_by` link the two both ways,
  in `GetProof` and in lists; proofs of apps the caller cannot see are left out.
- **Closing is separate from review.** `ProofService.CloseProof` (people only, editors of a
  restricted app) puts a proof in the Closed folder whatever its pull requests say, and
  records who and when (`proofs.closed_at`, `closer_*`); `reopen` takes it back to the folder
  its pull requests give it. Closed proofs appear under Archived.
- **Lists** show approved, changes requested, rejected, closed, "replaced" and "new version"
  badges, and filter with `ListProofsRequest.review` (not reviewed, approved, changes
  requested, rejected). The pull request's Proof section and Prova's PR comment say who
  reviewed a proof and which proof replaced it.
- **MCP**: `get_proof` and `list_proofs` carry `review`, `closed`, `supersedes` and
  `superseded_by`; `list_proofs` filters by `review`; `create_proof` takes `supersedes`; the
  `address_rejection` prompt walks an agent through verdict, note, comments, fix and new proof.
- **Web UI**: an action bar at the top of the proof and again at its end. Approve, Request
  changes and Reject on the left (the last two ask for the note); Close (or Reopen), Move and
  Delete as icons on the right (Restore and Delete forever, in words, in the trash). Under it,
  an agent box lists what the prompt for the coding agent carries (the review and its note,
  the open comments, "publish a new proof that replaces this one") with the prompt and a Copy
  button. Deleting a proof returns to the list it was opened from.

## Consequences
- A sent-back proof keeps its comments and verdict as a record; the history of an answer is
  the chain of proofs that supersede each other.
- Reviews are not per pull request revision: a proof is about the scenario it ran, so a new
  run is a new proof.
- Approving is a flag, not a merge gate. A future check could require approved proofs.
