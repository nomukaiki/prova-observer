# 0047. Make replaced proofs obvious

Status: Accepted (2026-12-18)

## Context
An agent answers a review with a new proof that supersedes the reviewed one (ADR 0024). The
old proof showed this only as a pale info banner below its review actions, and in lists as a
small grey "replaced" lozenge that looked like any other metadata. A reviewer arriving from a
link, a Slack message or a list could read and even approve an old version without noticing a
newer one existed. The newer proof named the one it replaces only in its Details tab.

Atlassian's section message guidance puts a page-level message above the content it affects,
with one action that resolves it (atlassian.design/components/section-message).

## Decision
- **Old proof page.** A "Replaced by a newer proof" section message sits first, above the
  title and the review actions: iris left rule, the newest replacing proof (title, status,
  review, age) and one primary button, "Open newer proof". The status row gains a solid
  "replaced" lozenge and the title is muted. Diagonal stripes mark it as out of date at a
  glance: bold iris stripes around the message, faint ones behind the whole page. Actions stay available: the proof is kept for the
  record and can still be closed, moved or deleted.
- **New proof page.** Next to "Round n", a "← Replaces <title>" pill links back to the proof
  it replaced (still listed in Details too).
- **Lists.** A replaced row has a solid "replaced by newer proof →" lozenge that opens the
  newer proof; its title is muted, its screenshots faded and its background striped, so the
  current version stands out. The "new version" lozenge on the newer proof is unchanged.

No API change: `Proof.supersedes` and `Proof.superseded_by` already carry what the UI needs.
