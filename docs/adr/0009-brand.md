# 0009. Brand identity

Status: Accepted (2026-12-05)

## Context
Prova is a sibling of Sancho (same maker, same open-core shape). The scaffold shipped with a
placeholder teal and a generic checkmark tile.

## Decision
- **Sibling of Sancho**: the same fonts (Bricolage Grotesque, IBM Plex Sans, JetBrains Mono),
  token structure and layout conventions; Prova has its own accent colour and mark.
- **Mark**: an evidence frame, i.e. viewfinder corners whose top-right corner is replaced by a tick.
  *Prova* is Portuguese for evidence.
- **Colour**: graphite and focus green. Near-black ink (`#15191b`) with the green of a camera's
  focus-confirm light (`#2f7d4f` light, `#7fd39e` dark) for the tick, links and passed results.
  Failures use burnt orange, never red.
- **Avoid**: gradients, glows, mesh or blob backgrounds and other generated-looking patterns,
  and the warm clay-and-cream look common to AI products.

The guide, tokens and assets are in `docs/brand.md` and `docs/brand/`.

## Consequences
The web UI and the hosted website (prova-cloud) use the same tokens. Changes to the palette
or mark update `docs/brand.md`, `web/src/styles.css` and `web/public/logo.svg` together.
