# 0037. Authors edit their comments; people delete any comment

Status: Accepted (2026-12-15)

## Context
Reviewers write a comment on a screenshot and then want to fix a typo or sharpen what they
ask, but a comment could only be deleted and written again, which loses its replies and its
number. Joao asked (2026-12-15) that the person who posted a comment can edit it, and that
anyone can delete it. ADR 0023 let only the author, the person whose agent wrote it and team
admins delete.

## Decision
- **`CommentService.EditComment`** (`proofs:write`) replaces the text of a comment or reply.
  Only its **author** may: the same person, agent or token that wrote it. Neither the person
  whose agent wrote it nor team admins edit someone else's words. The text follows the rules
  of `AddComment` (not empty, at most 10,000 characters). Comments on proofs the caller cannot
  see are `not_found`, as before.
- `proof_comments.edited_at` (migration 0016) records the last change, set only when the text
  changes. `Comment.edit_time` carries it and `Comment.can_edit` tells the UI whether to offer
  **Edit**. The UI shows "edited" next to the time, with the time of the edit on hover.
- **Deleting**: any person who can comment on the proof deletes any comment or reply (a
  thread with its replies), so whoever runs a review can tidy it. Agents and API tokens still
  delete only their own comments: they resolve a reviewer's comment instead of removing it.
  The MCP server has no delete tool.
- Agents see edits: `list_comments` returns `edited_at` on threads and replies, and its
  instructions say to follow the text as it is now. There is no MCP tool to edit; an agent that
  needs to correct itself replies again.
- Edits and deletions are audited (`comment.edit`, `comment.delete`). An edit is not announced
  in Slack; the live event stream already refreshes open pages.

## Consequences
- A comment's earlier text is not kept: an edit replaces it. The audit log records that it
  changed, not what it said.
- Anyone in review can delete a comment they did not write. Asking its author first is a team
  habit, not something the server enforces.
