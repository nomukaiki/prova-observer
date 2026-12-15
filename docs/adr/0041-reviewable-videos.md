# 0041. Reviewable videos: step markers and comments over a stretch of video

Status: Accepted (2026-12-15)

## Context
Agents record videos of the flows they prove, but a video was only a plain player on the
proof page: reviewers could not see where each step starts, slow down the part they need to
study, or leave a comment on what they saw. Joao asked (2026-12-15) that agents record videos
in a form where Prova knows the important steps, lists them on a timeline beside the video,
lets people change the speed and stop, and lets them pin comments to a spot on the frame like
on screenshots. A comment cannot sit on one frame, which is impossible to find again on a
timeline: its bubble should stay visible for as long as the image it refers to does not change.

## Decision
- **Step markers.** `Evidence.markers` (`VideoMarker`: `start_ms`, `title`, optional proof
  `step`), stored as JSON in `evidence.markers` (migration 0020), ordered by time, at most 100
  per video, titles up to 200 characters. Agents send them with `AddEvidence` and
  `CreateUpload` (MCP `add_evidence` and `start_upload` take `markers` with `at_seconds`), or
  later with the new `EvidenceService.SetVideoMarkers` (MCP `set_video_markers`,
  `evidence:write`). Like all evidence, markers cannot change once the proof is reviewed.
  The skill, MCP instructions and `prove_change` prompt tell agents to note the time each step
  starts while recording and send it.
- **Comments over a stretch of video.** `Comment.time_range` (`TimeRange`: `start_ms`,
  `end_ms`), in `proof_comments.time_start_ms` / `time_end_ms` (migration 0020). A thread on a
  video may have a time range; a pin on a video needs one. Replies, screenshots and comments
  without a video take none. A comment on a video without a range is about the whole video.
- **How long a comment shows** is decided in the browser when the comment is placed: a hidden
  copy of the video is sampled onto a small canvas, backwards and forwards from the clicked
  moment (up to two minutes each way, at most 150 samples), and the stretch ends where the
  area around the pin (a quarter of the frame each way) changes. The person sees the stretch
  before saving and can set its start or end to the playhead. If the frames cannot be read
  (another origin), the step marker's stretch is used. The server stores the result and does
  no video processing.
- **Viewer.** Clicking a video opens a full-screen viewer like the screenshot one: the
  current step and its expected result above the video, a timeline with step segments, comment
  bars (stacked when they overlap) and the playhead, a list of steps and the comments in the
  side panel, play and pause, frame by frame, previous and next step, speed 0.25× to 2×
  (remembered in the browser), and "Pause at each step". Clicking the frame pauses and opens a
  comment there. Bubbles show the number and the start of the text while the playhead is inside
  their stretch. Keys: Space or K, arrows (5 s, Shift 1 s), comma and period (one frame), J and
  L (steps), < and > (speed).
- **Agents read video comments** with `list_comments`: a `video` object (evidence, title, step,
  `from`/`to` as m:ss.s and in seconds, and the markers the stretch overlaps) instead of
  `image`, plus the pin. `add_comment` takes `from_seconds` / `to_seconds`.

## Consequences
- Recordings without a duration in their header (browser and Playwright WebM) are handled by
  seeking past the end once, so the timeline knows its length.
- Scene detection needs readable frames, so the video must be served from the page's origin
  (it is: signed `/blobs/` URLs on the public URL).
- Pull request Proof sections are unchanged: videos stay linked.
