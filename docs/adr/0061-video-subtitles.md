# 0061. Videos explain themselves with subtitles

Status: Proposed (2026-12-28)
Extends ADR 0041 (reviewable videos) and ADR 0045 (tagged, person-paced videos).

## Context
Step markers name what happens in a video ("Click Save"), not why, or what the reviewer should
look for. When something goes wrong in a recording nothing says so. Agents should tell the
reviewer what they are trying to achieve, what they are about to do, what to expect and, when
something is not as expected, what went wrong. That could be a voice track, subtitles drawn into
the picture, or subtitles sent beside the video.

## Decision
- **Subtitles travel beside the video, as text.** `Evidence.captions` (`VideoCaption`:
  `start_ms`, `kind`, `text`), stored as JSON in `evidence.captions` (migration 0031), at most
  200 per video of 200 characters each. One shows until the next starts. Text can be turned off,
  read without sound, read by other agents (`get_proof`) and corrected without recording again
  (`SetVideoCaptions`, MCP `set_video_captions`). Subtitles drawn into the picture could cover
  what is being proven and could not be switched off or fixed.
- **Structured, not a WebVTT file.** Agents already send markers with times, and `kind` (`goal`,
  `action`, `expect`, `problem`) lets Prova ask for each part and point at problems. A subtitle
  file has no place for it.
- **Agents must send them.** MCP `add_evidence` and `start_upload` refuse a video without a
  goal, an action and an expectation, or whose first caption is not the goal. ADR 0045 showed
  that agents skip what is optional. The API accepts videos without captions, and
  `set_proof_status` warns about them, and about a failed proof whose videos have no `problem`.
- **Time to read.** A caption replaced sooner than a person can read it (17 characters a second,
  at least 1.5 s) returns a warning. The skill's recipe pauses while each one is up.
- **Shown under the picture**, in a strip as tall as the longest caption, so nothing being
  proven is hidden, pins still land where people click, and the video does not change size while
  playing. On by default, with a switch (key C) remembered in the browser. The side panel lists
  captions and steps in order, as a script to read or click, and problems are marked on the
  timeline.

## Consequences
- Agents with an older copy of the skill get an error that says what to send. A finished
  recording can be explained afterwards.
- A video downloaded, or opened from its link in a pull request, plays without subtitles.
- Voice is not part of this. The text and its times are what a voice would read.
