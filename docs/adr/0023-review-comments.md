# 0023. Review comments pinned to screenshots, read by agents

Status: Accepted (2026-12-11)

## Context
Reviewers look at a proof's screenshots and want to say "this button overlaps the label",
pointing at the spot, and then have the coding agent that made the change fix it. The
screenshot lightbox (PR 22) only toggled between fit and actual size, so details were hard
to read, and feedback lived outside Prova.

## Decision
- **Comments** (`CommentService`, table `proof_comments`) belong to a proof. A thread may be
  about one of the proof's screenshots and **pinned** to a point on it, stored as fractions
  of the image size (`pin.x`, `pin.y` in 0..1 from the top left), so the pin stays on the same
  spot at any zoom or display size. Replies hang under a thread (one level). Threads are
  resolved or reopened by anyone who can comment; deleting is for the author, the person whose
  agent wrote it, and team admins (ADR 0037: authors edit, and any person deletes). Deleting
  a screenshot keeps its threads as comments on the whole proof.
- **Access** follows the proof (ADR 0018): whoever can read a proof can comment, reply and
  resolve, so viewers of a restricted app take part in review. Agents act with their sponsor's
  access, API tokens with their creator's; repository-limited credentials comment only on
  proofs of their repositories. Comments on proofs the caller cannot see are `not_found`.
  `ListComments` needs `proofs:read`; adding, resolving and deleting need `proofs:write`, which
  agents have.
- **Agents** get MCP tools `list_comments` (every open thread with its screenshot's title,
  step and download link, and the pin as numbers and in words), `reply_to_comment` (optionally
  resolving), `resolve_comment` and `add_comment`, plus an `address_comments` prompt. The proof
  page has **Copy prompt for your agent**: "Use Prova to read the review comments on proof
  <id>, make the changes they ask for, and reply to each comment with what you changed." The
  skill describes the flow.
- **Viewer**: screenshots open in a full-screen viewer that fits the image (tall full-page
  screenshots fit the width instead), zooms continuously with buttons, the mouse wheel,
  trackpad or touch pinch and the keyboard (+, -, 0, 1, W), and pans by dragging or scrolling.
  A click places a pin (ADR 0027 changed the controls); pins are drawn at screen size over the image.
  Open pins also show on the gallery images and clicking one opens the viewer at it.
- `Proof.open_comment_count` counts unresolved threads for lists and the proof header.

## Consequences
- Comments are not posted to GitHub; the pull request comment and Proof section stay as they
  are. Agents read comments only through Prova.
- Pins point at a screenshot as it was. When an agent replaces a screenshot with a new one,
  old threads keep pointing at the old image until it is deleted.
- No notifications yet: reviewers and agents see new comments when they open the proof or ask.
