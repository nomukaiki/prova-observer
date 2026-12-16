# 0043. Builder and reviewer agents

Status: Accepted (2026-12-16); review lanes extend it (ADR 0044)

## Context
Prova is meant to be the quality gate between a coding agent and a merge. Until now only
people reviewed proofs (ADR 0024): agents read verdicts but never gave them. Teams want to run
an adversarial loop instead, where one agent builds a change and proves it, and a different
agent looks at the evidence, judges the behaviour, user experience and design, and sends it
back until it is right, so a feature can be delivered with quality control and without a
person in every round.

That needs four things the MCP server did not have: a reviewer that may give verdicts (and a
builder that may not approve its own work), a way for the reviewer to see the screenshots and
video frames themselves, verdicts structured enough for the builder to know what to fix
first, and signals so the loop ends (a builder learns the verdict; the number of rounds is
visible).

We considered a second MCP server for reviewers. It would mean two endpoints, two sign-ins
and two setups per agent, and it would not separate anything, since the same account could
connect to both. Roles on the one server give the same separation, the way one GitHub API
serves authors and reviewers and nobody approves their own pull request.

## Decision
- **Roles on MCP clients.** `agents.roles` (migration 0022) holds `builder` and/or
  `reviewer`. `Agent.roles` shows them; `AccessService.SetAgentRoles` changes them (people
  only, and only the client's sponsor or a team owner: `Agent.can_edit`); `CreateAgent` takes
  `roles` for token clients. Settings > MCP clients has a Role column; giving a client the
  reviewer role asks for confirmation, because its approvals count like a person's.
- **Existing and new clients are builders.** Every client keeps exactly what it could do
  before; reviewing is opted into per client. OAuth clients join as builders and are made
  reviewers in the list.
- **The API enforces roles** on every call (`roleOfMethod` in `pkg/api/interceptor.go`):
  creating and changing proofs, evidence, links and repositories needs `builder`;
  `ReviewProof` needs `reviewer`. Reading and comments need no role. People, CI workloads,
  API tokens and the operator have no roles and are not limited by them; CI and API tokens
  still never review.
- **The MCP server shows only the client's tools.** Token exchange returns the agent's
  roles; `tools/list` and `prompts/list` leave out the other role's tools, and the server
  instructions describe only the client's job. An exchanged token is reused for at most two
  minutes, so a change of roles reaches `tools/list` within that time; the API applies it at
  once. Builder only: `create_proof`, `update_proof`, `set_proof_status`, `add_evidence`,
  `start_upload`, `set_video_markers`, `get_upload_status`, `link_pull_request`,
  `connect_repository`, `wait_for_review` and the `prove_change`, `address_comments` and
  `address_rejection` prompts. Reviewer only: `review_proof` and its prompt.
- **No self-review.** A client never reviews a proof it created, whatever its roles. Two
  agents from one MCP client app with one sign-in are one client: run the second one with an
  agent token (Add MCP client > Use a token instead).
- **Agent verdicts.** A reviewer agent approves, requests changes or rejects. It never clears
  a review, never reviews a draft, and never overrules a verdict already given; a person can
  clear any review. An agent's verdict is recorded with its name and kind (`reviewer_kind`
  in MCP) and has the same effects as a person's: the hand-off and "proof approved" comments
  and the PR workflow's "ready once the proof is approved". A team that wants people to
  approve simply gives no client the reviewer role.
- **Structured items.** Comment threads take a `severity` (`blocker`, `major`, `minor`) and
  a `category` (`flow`, `visual`, `copy`, `accessibility`, `other`). `Proof.open_blocker_count`
  counts open blockers, and `ReviewProof` refuses an approval while any is open, from anyone.
  MCP `review_proof` takes the verdict, a note and the items, adds the items as comment
  threads (pinned to a screenshot spot or video stretch when given), then gives the verdict.
  The proof page shows severity and category on threads and a blockers pill.
- **Rounds.** `proofs.round` is 1, or one more than the proof it supersedes (back-filled for
  existing chains); `Proof.round`. The proof page shows "Round N" from round 2. The reviewer
  instructions ask to stop adding rounds over minor items past round 3 and leave the call to
  a person; an enforced per-app limit comes with per-app review criteria in a later change.
- **Waiting for a verdict.** MCP `wait_for_review` polls the proof for up to 50 seconds and
  returns `reviewed` (with what to do next), `superseded` or `waiting`. It stays within one
  stateless request, so it works on every transport.
- **Seeing the pixels.** MCP `view_evidence` returns a screenshot as images: whole when it
  fits, a tall page in up to four parts top to bottom, or a zoomed `region` (fractions of the
  image, like pins), each part no longer than 1568 px a side and saying which region it shows.
  Video frames (one at `at_seconds`, or one just after each step marker, at most six) come
  from ffmpeg next to the MCP server (`PROVA_FFMPEG`, or on `PATH`). The `mcp` image carries
  a static ffmpeg build (`mwader/static-ffmpeg`, pinned by digest) on the distroless base and
  sets `PROVA_FFMPEG`; the image grows from about 20 MB to about 210 MB. ffmpeg reads the
  video from the API's signed link (with a 30-second limit per frame), never from disk.
  Without ffmpeg, as in a plain `make dev` on a machine without it, the tool returns the
  download link and a ready ffmpeg command for agents that can run one.

## Consequences
- A team can run builder and reviewer agents against each other with Prova as the gate, and
  let its PR workflow merge once a reviewer agent approves.
- An agent's approval is only as good as the reviewer agent and its instructions; per-app
  review criteria (design rules, acceptance checklists) are the next step.
- The MCP image is larger and ships ffmpeg, whose security updates come with new pins.
- People still review with no severity or category; adding them to the web composer is
  separate work.
