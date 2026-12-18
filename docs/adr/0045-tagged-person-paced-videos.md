# 0045. Videos arrive tagged with their steps and recorded at a person's pace

Status: Accepted (2026-12-18)

## Context
ADR 0041 gave videos step markers, but sending them was optional and agents skipped them or
sent one: a proof of "Agree, then delete the account" arrived as a 5.6 s video with a single
marker, so the timeline had nothing to jump between and the flow went by too fast to follow.
Joao asked (2026-12-18) that the MCP upload path ask for tagged steps and that videos be
recorded at human interaction speed. On a phone, the viewer's keyboard hint also sat over the
video and covered it.

## Decision
- **Markers are required for videos sent through MCP.** `add_evidence` and `start_upload`
  refuse a video with fewer than two markers or a marker without a title; the error says how
  to record and send them. `set_video_markers` takes at least two (it can no longer clear a
  video's markers). The API itself still accepts videos without markers (the web UI and older
  clients), and `set_proof_status` warns about any video with fewer than two.
- **Pace.** The server instructions, the tool descriptions, the `prove_change` prompt and the
  skill tell agents to wait about 1 s before each action, click and type visibly (Playwright
  `slowMo`, typing with a delay) and keep each result on screen for 2 s or more; the skill
  has a Playwright recipe that records markers as it goes. `add_evidence`, `start_upload` and
  `set_video_markers` return a warning for each step that starts less than 1.5 s after the one
  before it.
- **Viewer hint.** The "Click the video to comment…" hint moves out of the video into a line
  under the playback controls, can be closed (remembered in the browser), and on touch screens
  says only "Tap the video to comment on that moment".

## Consequences
Agents that upload videos without markers get an error and must retry with them; the error
names the fix. Pace is only warned about: the server cannot see the video's frames when it is
uploaded.
