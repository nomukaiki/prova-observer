# 0020. Agents connect their repository and name the app by id

Status: Accepted (2026-12-11)

## Context
An application's setup card (ADR 0017) asked people to type each repository and paste the
rule block. Its prompt is meant to do the setup instead, so the agent needs a way to connect
the repository it works in. Proofs named their app by name, so a rename made agents create the
old app again, and a repository that belongs to one app could not easily send some proofs to
another.

## Decision
- `ConnectRepository` (MCP tool `connect_repository`, scope `proofs:write`, needs an editor of
  the app, ADR 0018) puts a repository without an app into the app. It never moves a repository
  that belongs to another app: it answers `connected: false` with that app's name, and moving
  it stays with people (`SetRepositoryApplication`, admin).
- Wherever a proof takes an app (`create_proof`, `update_proof`, `MoveProofs`), the app may be
  given by id. An id finds the app whatever it is called now, never creates one, and is
  `not_found` for hidden or other teams' apps. Names still work and still create unknown apps.
- The setup prompt and the manual block end with `Prova app for this repository: "<name>"
  (id <id>). Set app to "<id>" on proofs.`, so proofs reach the app from any repository and
  after a rename.
- The setup card leaves out "Connect your coding agent" once an agent of the team has called
  Prova, and checks the app every 10 seconds until its first proof.

## Consequences
- Agents can attach unclaimed repositories to apps their sponsor can edit; an admin can move
  one that went to the wrong app.
- Rule blocks committed before this change name the app by name and keep working.
