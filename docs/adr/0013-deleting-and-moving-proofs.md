# 0013. Who may delete proofs, and moving proofs between apps

Status: Accepted (2026-12-08)

## Context
People asked to delete proofs from the web UI and to move proofs to another app so the
list can be grouped by app (ADR 0011). `DeleteProof` already existed, but any caller with
`proofs:write` could delete any proof of the team. Since ADR 0012 teams have admins.

## Decision
- A proof may be deleted by its author (the person, agent, CI policy or API token that
  created it), by the person who sponsors the agent that created it, and by team admins
  (and the operator). Everyone else gets `permission_denied`; other teams' proofs stay
  `not_found`. Proofs carry `can_delete` so the UI only offers what will work.
- Deleting removes the proof, its steps, links and evidence rows, deletes the evidence
  objects from storage and refreshes the pull request comments.
- `ProofService.MoveProofs` sets the app label of up to 200 proofs at once; an empty app
  removes the label. Every proof must be one the caller may change (credentials limited
  to repositories only reach their proofs), otherwise none move. Moving needs
  `proofs:write`, like editing a proof.
- `ListProofs` returns up to three ready screenshots per proof (`previews`, step order,
  signed links) so the list shows what each proof is about. The web list uses the full
  width and groups proofs under their app when any proof has one.

## Consequences
A member cannot clean up proofs made by a teammate's agent; they ask an admin. Previews add
one query per list page. The MCP server has no delete tool; agents still cannot delete
through MCP.
