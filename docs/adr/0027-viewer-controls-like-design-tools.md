# 0027. Screenshot viewer controls like design tools

Status: Accepted (2026-12-12)

## Context
The viewer from ADR 0023 zoomed on the mouse wheel and needed a Comment button before a click
placed a pin. Reviewers use Figma and Canva every day and expect the same hands there.

## Decision
- **Commenting is always on.** The cursor over a screenshot is a chat bubble; a click opens
  the comment box at that spot. As in Figma, a click while a comment box or a selected comment
  is open closes it, and the next click opens a new one. Dragging still pans (a click is a press
  without movement), and holding Space shows the hand for panning only. The Comment button and
  the C shortcut are gone.
- **Scrolling pans, Ctrl or Cmd + scroll zooms** at the pointer; trackpad pinch zooms
  (Chromium and Firefox send it as Ctrl + wheel, Safari as gesture events, both handled).
  Shift + wheel pans sideways. Inside the viewer Cmd or Ctrl with + - 0 zoom the screenshot
  instead of the page; + - 0 1 W keep working without a modifier. Double-click no longer zooms,
  since a click comments.
- The comments panel lists the screenshot's threads; a comment written there is about the whole
  screenshot and is labelled so. The MCP tools already return replies; `list_comments` now says
  how to read pinned, whole-screenshot and whole-proof comments and their replies.
- **First click** (follow-up): the screenshot takes the focus when the viewer opens (not the Close
  button); a click may move up to 6 px (trackpad jitter) before it counts as a drag; a new
  primary pointer forgets pointers the browser never ended, so a lost pointerup can't turn the
  next click into a two-finger gesture.
- **Default zoom per person**: screenshots open at the saved choice, else Fit (Width for tall
  pages). Pressing Fit or Width asks once whether to make it the default, with "Don't ask
  again". The choice lives in the browser's local storage, so it is per browser, not per account.
- **Step navigation in the top bar**: previous / next and the screenshot count sit at the top
  left (the arrows over the image are gone, and a click on any button in the stage never opens
  a comment box). A step picker jumps to a step's screenshot, and a strip under the bar shows
  the step's action, expected and actual result and its status.
- Screenshots in the proof page show an eyes cursor (look at it and its comments), not a
  magnifying glass.

## Consequences
- A stray click opens an empty comment box, closed by Escape or the next click.
- On touch screens a tap opens the comment box; one finger drags and two fingers pinch.
