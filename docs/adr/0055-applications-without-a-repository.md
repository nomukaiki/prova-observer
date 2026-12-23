# 0055. Applications without a repository

Status: Proposed (2026-12-23)
Extends ADR 0015 (folders), ADR 0017 (applications), ADR 0020 (setup prompt) and ADR 0024
(reviews).

## Context
Some work has no git repository: a website built in a conversation, a prototype in a design
tool. Prova accepted such proofs, but nothing around them worked. The setup card asked for a
repository, the agent was told to put a Proof section in a pull request, set_proof_status
warned that no pull request was linked, and approved proofs stayed in Ready for ever because
only a merge archived them.

## Decision
- An application says where its work lives: a GitHub repository or none
  (`Application.without_repository`). The person picks it on the setup card or on its
  Repositories page. The New application dialog does not ask, because it can change over time.
- The review takes the place of the merge. In such an application a proof without a pull
  request is finished once it is approved, or once a newer proof replaces it. Both move it
  to Archived; undoing the approval brings it back to Ready. A proof sent back stays in Ready
  until its replacement arrives. A proof with a pull request always follows the pull request.
- A version takes the place of the commit: `Proof.version`, one line such as "Homepage,
  second draft". The environment's URL is where the reviewer opens it. The proof page shows
  the version as a link to that URL.
- The setup prompt is for a conversation and does not assume a folder. It carries the
  application's id and a rule to keep in the project's instructions or the agent's memory.
- The agent learns the verdict from Prova: `wait_for_review` in the same conversation,
  `list_proofs` with the review filter in a later one. `list_applications` lets an agent
  without a git remote find its application. Tool results say what to do next, and leave out
  the Proof section and the pull request warning.
- Lists show replaced proofs as a tree under the newest proof that replaces them, which can be
  collapsed. This applies to every application. A replaced proof whose replacement is not in
  the same list keeps its own row.
- Adding a repository needs no migration. New proofs then follow its pull requests and the
  setup text changes. The setting stays on, so proofs finished by review stay archived.

## Consequences
- Applications with repositories, and existing applications, behave as before: the setting
  is off by default.
- After a repository is added, a proof with no pull request in that application is still
  archived when approved.
- Prova does not store or compare the work itself. The version is what the agent says it is,
  and the link may later show something newer, so the screenshots are the record.
- Nothing notifies a conversation that has ended. The person returns to it, or the next one
  checks for proofs that were sent back.
