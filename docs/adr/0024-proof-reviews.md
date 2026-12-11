# 0024. Approving and rejecting proofs; new proofs supersede rejected ones

Status: Accepted (2026-12-11)

## Context
A reviewer reading a proof had its actions only in the top right corner, and nothing to say
"this is fine" or "this is not". Review comments (ADR 0023) tell an agent what to change, but
the proof itself had no verdict, so lists could not show what still needs a look and agents
could not tell a rejected proof from an accepted one. Changing a proof after it was reviewed
would also make the verdict meaningless: the reviewer approved what they saw.

## Decision
- **Review** is a person's verdict on a proof: `approved` or `rejected`, with the reviewer,
  the time and an optional note (at most 4000 bytes) saying what should change. It is stored
  on the proof (`proofs.review`, `reviewed_at`, `reviewer_*`, `review_note`, migration
  0010). `ProofService.ReviewProof` sets it, or clears it with an unspecified verdict.
- **People only.** Agents, CI and API tokens act for someone and never approve their own
  work: `ReviewProof` is `permission_denied` for them. In a restricted app (ADR 0018) its
  editors review; viewers read and comment. A proof in the trash is restored before review.
- **A reviewed proof never changes.** `UpdateProof`, `SetProofStatus`, `AddEvidence`,
  `CreateUpload` and `DeleteEvidence` are `failed_precondition`, with a message that tells the
  agent to create a new proof. Moving it to another app, linking pull requests, comments and
  deleting still work: they organise the proof without changing what was reviewed. Clearing
  the review (Undo) makes it changeable again.
- **Supersedes.** An agent answers a rejection with a new proof: `CreateProofRequest.supersedes`
  names the earlier proof (`proofs.supersedes_id`, `ON DELETE SET NULL`). Without its own app
  or links, the new proof takes the earlier proof's app and pull requests. `Proof.supersedes`
  and `Proof.superseded_by` link the two both ways, in `GetProof` and in lists; references to
  proofs of apps the caller cannot see are left out.
- **Lists** show approved and rejected badges and filter with `ListProofsRequest.review`
  (not reviewed, approved, rejected). The pull request's Proof section and Prova's PR comment
  say who approved or rejected a proof, and which proof replaced it.
- **MCP**: `get_proof` and `list_proofs` carry `review`, `supersedes` and `superseded_by`;
  `list_proofs` filters by `review`; `create_proof` takes `supersedes`; the
  `address_rejection` prompt walks an agent through note, comments, fix and new proof.
- **Web UI**: an action bar at the top of the proof and again at its end. Approve and Reject on
  the left (Reject asks for the note); the agent prompt, Mark as new, Move, Delete (Restore and
  Delete forever in the trash) on the right. A rejected proof's prompt hands the note and the
  open comments to the agent. Deleting a proof returns to the list it was opened from.

## Consequences
- A rejected proof keeps its comments and verdict as a record; the history of an answer is
  the chain of proofs that supersede each other.
- Reviews are not per pull request revision: a proof is about the scenario it ran, so a new
  run is a new proof.
- Approving is a flag, not a merge gate. A future check could require approved proofs.
