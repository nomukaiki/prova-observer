# 0028. Schrödinger's proof: pages for deleted proofs and 404s, and Prova's cat

Status: Proposed (2026-12-12)

## Context
Proof links live on in pull request descriptions and comments long after the proof. A link
to a proof in the trash showed the proof with a banner; a link to a proof deleted for good
(after 30 days in the trash, or with Delete forever) showed "Something went wrong. proof not
found", the same as a typo. Unknown paths showed the Applications page. Nothing said who
deleted the proof or when, because that was not recorded (ADR 0022).

## Decision
- **Theme.** Schrödinger's cat, since Prova is an observer: a proof in the trash is in
  superposition until someone restores it or the trash empties; a deleted proof did not
  survive observation; a page nobody has observed may never have existed. A simple
  line-drawn cat and a cardboard box (`web/src/components/Quantum.tsx`), in the text colour
  with the tick in iris; no gradients or glows. The cat is an illustration, not the logo:
  the tick tile stays the mark (docs/brand.md).
- **Who deleted it.** `proofs.deleter_{kind,id,name}` record who moved a proof to the trash;
  `Proof.deleted_by` returns it.
- **What is left.** Deleting a proof for good (worker or `DeleteProof{permanent}`) writes a
  row to `deleted_proofs` in the same transaction: id, title, application, who moved it to
  the trash and when, who deleted it for good (empty when the trash emptied itself) and the
  repositories and pull requests it was linked to. No steps, summary or evidence. The row
  goes when the team does.
- **`GetDeletedProof`** (scope `proofs:read`) returns that record. It is `not_found` for
  another team's proofs, for ids the team never had, for proofs still in `GetProof`, and for
  proofs of applications the caller can't see (ADR 0018), like `GetProof`.
- **Pages.**
  - A proof in the trash opened from a link (not from a list in the app) shows "This proof
    is both here and gone" with Restore and "Open the box", which shows the proof as before.
  - A proof deleted for good shows "Someone opened the box" (410 Gone): its title, who
    deleted it and when, its pull requests and its application.
  - Anything else not found (proofs, applications, unknown paths) shows "Nobody has
    observed this page" (404).
  The server still answers 200 with the single-page app for every path (ADR 0006); the pages
  are client-side.

## Consequences
Old proof links explain themselves instead of looking broken. A proof's title and its pull
request numbers outlive the proof; titles are already in pull request descriptions, so this
keeps nothing new. Proofs deleted before this change have no record and show the 404 page;
proofs trashed before it have no deleter and say "Someone". The cat is available for other
places (empty states, loading), proposed separately.
