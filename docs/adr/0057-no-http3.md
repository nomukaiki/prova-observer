# 0057. Serve Prova over HTTP/1.1 and HTTP/2, not HTTP/3

Status: Proposed (2026-12-27)

## Context
The production Compose setup had Caddy offer HTTP/3. In Safari (macOS and iOS), proof pages
sometimes showed empty grey boxes where screenshots and the video preview belong. The files were
stored and downloaded whole over HTTP/2. In the proxy's log, all the page's image requests were
open on one HTTP/3 connection and ended together, as `H3_REQUEST_CANCELLED`, when the page was
left. Reloading reused the connection, so it did not help.

Safari cancels two downloads of a video to show its preview. The stalls came on connections where
that had happened, which fits cancelled bytes never being given back to the connection's flow
control window. We have not proven which side is at fault: Safari's HTTP/3 or the one in Caddy
2.10.2 (quic-go 0.54.0).

## Decision
- Caddy serves `h1 h2` only, and the production Compose file no longer publishes UDP 443.
- It answers with `Alt-Svc: clear`, because browsers remember an HTTP/3 offer for 30 days.

## Consequences
- Images, video ranges and live updates share one HTTP/2 connection. Lossy networks lose
  HTTP/3's small advantage.
- Caddy 2.11.9 already carries a much newer quic-go (0.63.0). Whether it cures the stall is not
  known. To turn HTTP/3 back on, upgrade first and open several proofs with videos in Safari.
