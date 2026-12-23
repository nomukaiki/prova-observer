# 0056. Owners, reviewers and asking someone to review

Status: Proposed (2026-12-23)
Extends ADR 0018 (access), ADR 0024 (reviews), ADR 0026 (Slack), ADR 0043 and 0044 (agents and
lanes), ADR 0052 (roles) and ADR 0055 (applications without a repository).

## Context
Anyone who may review could review any proof, so nobody in particular was expected to. A team
wants to say who looks after an application, who reviews its proofs, and sometimes to give one
proof to one person ("ask Ana to look at this"). GitHub answers this with CODEOWNERS and
requested reviewers, but both hang off file paths and pull requests. A proof is about an
application, and may have no repository at all.

## Decision
- **People of an application** (`app_people`): an **owner** looks after the application, a
  **reviewer** is asked to review every proof in it. One person can be both. When an
  application has no reviewers, its owners are asked instead. Editors of the application set
  them on its People page.
- **This is responsibility, not access.** Being an owner or a reviewer gives no permission.
  Only someone who may review the application's proofs can be named: a team role of reviewer or
  higher, and on a restricted application an editor. Someone who loses that is no longer
  waited for, so a proof never waits for a person who cannot answer.
- **Asking for one proof** (`proof_reviewers`): people and agents ask by name with
  `RequestReview`, or `reviewers` on `CreateProof`. "me" is the person behind the caller.
  Whoever is asked must be found and able to review, or the call says who can. Agents only
  ever add people. A person may take someone off a proof, including a reviewer of the
  application who is away, and that is audited.
- **What an approval needs.** Everyone asked by name must approve. Of the application's
  reviewers one is enough, or all of them if the application says so (`apps.review_rule`).
  Where one is enough, asking one of them by name means the others are not asked.
  When nobody is asked, one approval from anyone decides, as before.
- **Sending back needs one voice.** Changes requested or a rejection from anyone who may
  review settles the proof at once, so the agent can start on the next version.
- **Agents do not stand in for people.** While a person is asked, a reviewer agent's approval
  is recorded but does not settle the proof. It can still send the proof back. The same holds
  for review lanes: once they all approve, the proof still waits for the people asked.
- **Approvals before the verdict** are kept in `proof_votes`. `Proof.review` is set only when
  the proof is settled, so pull request comments, hand-offs, the PR workflow, archiving
  (ADR 0055) and `wait_for_review` need no change. The proof is locked from the first
  approval, because that person approved what they saw.
- **New versions.** A proof that supersedes another asks the same people by name, and leaves
  out those who were taken off. Approvals do not carry over.
- **Finding out.** Who is asked is worked out when read, not copied at creation, so naming a
  reviewer also covers the proofs already waiting. Drafts, archived and replaced proofs wait
  for nobody. "Waiting for you" is a list on each application and in All proofs, with a count
  in the top bar and on the home page. In Slack, the application's channels name the people,
  with a mention when their e-mail address matches a Slack account. There are still no direct
  messages (ADR 0026).
- **MCP**: `reviewers` on `create_proof`, and the tools `request_review` and `list_reviewers`.
  Proofs carry `reviewers` and `waiting_for`. Agents see names, never e-mail addresses.

## Consequences
- Teams that name nobody see no change.
- An application has owners and reviewers as a whole. Owning only part of one is not covered:
  a part that needs its own people is its own application, or a review lane.
- Prova sends no e-mail. Someone who uses neither Slack nor Prova does not hear about it.
- Merging an application into another keeps the people of the one that stays.
