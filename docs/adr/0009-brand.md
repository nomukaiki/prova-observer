# 0009. Brand identity

Status: Superseded by [0013](0013-brand-refresh.md) for the mark and colour (2026-12-08); type and voice still stand

## Context
Prova is a sibling of Sancho (same maker, same open-core shape). The scaffold shipped with a
placeholder teal and a generic checkmark tile.

## Decision
- **Sibling of Sancho**: the same token structure, layout conventions and text fonts; Prova has
  its own colour and mark.
- **Type**: IBM Plex Sans for headings and text, JetBrains Mono for code. No display face:
  the audience is developers and product people, so readability comes first.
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
