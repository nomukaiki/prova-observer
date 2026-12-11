# 0022. Applications as the home page, and deleted proofs go to the trash

Status: Proposed (2026-12-11)

## Context
The web UI opened on a flat list of every proof, grouped by app, with Inbox, Merged and
Closed tabs (ADR 0015). Applications (ADR 0017) had their own page with settings only. People
work one application at a time, so they asked for applications to be the centre: the list of
applications as the home page, each app's proofs on its page, its settings in a sidebar next
to them, and lists named New, Ready, Archived and Deleted. Deleting a proof (ADR 0013) removed
it at once, so there was nothing to put under Deleted.

## Decision
- `/` lists applications. `/apps/<id>` shows the app's proofs with a sidebar: the four
  lists, status and data filters, and the settings pages Repositories, Automation, Access,
  Agent setup and Manage (`/apps/<id>/<section>`). An app without proofs shows its setup
  steps instead of an empty list.
- The lists map onto folders: New is the inbox proofs the person has not opened, Ready the
  inbox (new ones carry a dot), Archived merged or closed (`PROOF_FOLDER_ARCHIVED`, a list
  filter), Deleted the trash (`PROOF_FOLDER_DELETED`).
- All proofs (`/proofs`) keeps the cross-app list for searching and filtering, with the same
  sidebar plus an application filter. Old links (`/?folder=merged&app=web`) open it.
- `DeleteProof` moves a proof to the trash (`proofs.deleted_at`). Trashed proofs leave every
  other list, count, pull request comment and proof check, but keep their evidence;
  `GetProof` still returns them with `delete_time`. `RestoreProof` takes one out, and
  `DeleteProof` with `permanent` deletes it and its evidence objects for good. Both follow
  ADR 0013's rule. The worker deletes proofs that have been in the trash for 30 days.

## Consequences
A deleted proof can be restored for 30 days, and its evidence keeps using storage until it
is deleted for good. API clients that relied on `DeleteProof` deleting at once pass
`permanent`. Agents cannot see or empty the trash through MCP.
