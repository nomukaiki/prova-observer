# 0058. Approved proofs become regression checks

Status: Proposed (2026-12-28)
Extends ADR 0024 (reviews and superseding), ADR 0043 (agent roles), ADR 0046 (proof page) and
ADR 0055 (applications without a repository).

## Context
An approved proof says how a behaviour should work, with steps, an expected result and
screenshots a person accepted. Nothing used that afterwards. An agent building the next feature
could search for approved proofs, but nothing told it to, nothing recorded that an earlier
scenario was gone through again, and a reviewer could not see what a change had put at risk.

## Decision
- **An approved proof is a regression check** of its application. It must have passed, and its
  behaviour must have shipped: one of its pull requests is merged, or it has none. A proof in
  the trash, or closed by a person, is not a check.
- **Which proofs are checks is worked out when read**, never copied, so undoing an approval or
  restoring a proof needs no repair.
- **A check stays until approved work replaces it.** That is a proof that supersedes it,
  directly or through rounds that were sent back, or one that records it as changed on purpose.
  In both cases the newer proof must itself be approved and shipped. A replacement nobody has
  approved never removes a check.
- **People can take a check out** (`SetRegressionCheck`, `proofs.regression_excluded`), for a
  one-off that later work need not keep. Agents cannot.
- **The agent judges which checks its change could affect.** It reads them before building
  (`ListRegressionChecks`, MCP `list_regression_checks`, by repository or application), goes
  through the relevant ones again, and records a result for each on the new proof
  (`RecordRegressionResults`, MCP `record_regression`, `proof_regressions`):
  - `holds`: same outcome as approved;
  - `broken`: the change broke it. A note is required;
  - `changed`: the change replaces that behaviour on purpose. A note is required.
  A result can name evidence of the new proof. Results lock with the proof when it is reviewed,
  and do not carry over to a proof that supersedes it: that one is a new run.
- **The reviewer sees what was left out.** `Proof.regression` carries the results and
  `not_checked`: the checks that existed when the proof was created and have no result. This is
  what keeps the agent's judgement honest.
- **Prova warns and a person decides.** `SetProofStatus` returns warnings for broken checks and
  checks without a result. Neither blocks an approval.
- **Web UI**: a Regression tab on the proof, with each approved screenshot next to the new one,
  and a label in the header when something broke. A proof reviewed without any result shows no
  tab, so proofs from before this change look as they did.
- **Differences are highlighted** on both screenshots, with a switch and a choice of five colours
  kept in the browser. The browser compares the pixels (`web/src/imageDiff.ts`). It lines up
  matching rows first, so content that only moved down is not marked. Screenshots of different
  widths are not compared, and videos are not either.

## Alternatives
- **Match by changed files.** The GitHub App can list the files of both pull requests. It does
  not depend on the agent, but needs the App, cannot serve applications without a repository,
  and shared files match nearly everything. It can be added later to order the list.
- **Name screens or journeys on each proof.** Precise, but someone has to keep the names up to
  date, and proofs that exist already have none.
- **Block approval on a broken or missing check.** Left out until teams have used the warnings.

## Consequences
- Proofs approved before this change become checks at once.
- Prova does not run scenarios. A result is what the agent says it saw, with its evidence.
- A highlight says pixels differ, not that something is wrong: a clock or a random name is
  marked too. The result stays the agent's and the verdict the reviewer's.
- The list grows with every approved proof. An application with hundreds of them will need
  ordering or paging.
