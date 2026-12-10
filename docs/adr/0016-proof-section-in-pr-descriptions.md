# 0016. A Proof section in the pull request description, with embedded screenshots

Status: Accepted (2026-12-10)

## Context
Reviewers should see the proof where they review: in the pull request. The summary comment
(ADR 0007) needs the GitHub App, so on most repositories nothing from Prova shows on the
pull request, and the comment never shows evidence. Agents were told to "link the proof",
which they did inconsistently. Embedding a screenshot on GitHub needs a URL GitHub's image
proxy (camo) can fetch without credentials; Prova's download links expire after 15 minutes.
GitHub plays videos only from its own attachments, which have no API, so other videos can
only be links.

## Decision
- Agents always add a `## Proof` section to the pull request description, on every
  repository, and replace it when proofs change. The skill, the MCP server's instructions
  and prompt, the standing rule (`prova init`, setup prompt) and the plugin's hooks say so.
- Prova writes the section: `set_proof_status` returns `pull_request_section` (the whole
  section for the proof's pull request when it is linked to one), and
  `get_pull_request_section` returns it for a pull request at any time. Each proof shows its
  status and link, environment, commit and actual result; screenshots are embedded with the
  step they show; videos are links that play in the browser; everything else is counted
  with a link to Prova.
- **Embed links.** Evidence gets `embed_url`, `/embed/{id}/{sig}.{ext}`, where `sig` is an
  HMAC of the id with the signing key: long-lived, unguessable, served without sign-in.
  Only ready screenshots and videos (PNG, JPEG, GIF, WebP, MP4, WebM, MOV) flagged
  `synthetic` get one; possibly sensitive evidence stays behind sign-in. Deleting the
  evidence or the proof ends the link (GitHub may keep a cached copy).
  `PROVA_EVIDENCE_EMBEDS=false` turns embed links off for a deployment.
- The App's comment stays as it is (no evidence), for teams that have it.

## Consequences
Proofs show on any repository, with what they show visible at a glance. Synthetic
screenshots become readable by anyone who has the pull request, which on public
repositories is everyone; that is the point of the data-source flag. Rotating the signing
key breaks existing embeds. A self-hosted Prova that GitHub cannot reach shows links, not
images.
