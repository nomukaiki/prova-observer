# 0013. Brand refresh: ink and iris, tick tile

Status: Accepted (2026-12-08)

## Context
The graphite-and-green brand from [ADR 0009](0009-brand.md) read as too bland. We wanted
Prova to look modern and sharp. Three directions were explored (a lynx with acid lime, a
magpie with iris violet, a notary stamp with ultramarine); the maintainer picked the iris
palette without a mascot, with a plain tick as the mark.

## Decision
- **Mark**: the tick tile, a white tick on an iris (`#5b3df5`) rounded square. The same on
  light and dark backgrounds. No mascot.
- **Colour**: ink (`#14151f`) and iris violet. Iris for the mark, primary buttons, links and
  focus (`#a99bff` for text on dark); mint (`#0b7a55` light, `#4be0a8` dark) for passed.
  Failures stay burnt orange, never red. Violet also keeps Prova clearly apart from Sancho's
  slate blue.
- **Wordmark**: IBM Plex Sans 700, tracking −3%; ".observer" in iris.
- **Unchanged from 0009**: IBM Plex Sans and JetBrains Mono, the voice, and the things to
  avoid (gradients, glows, generated-looking patterns, the clay-and-cream look, red).

## Consequences
`docs/brand.md`, `docs/brand/*.svg`, `web/src/styles.css` and `web/public/logo.svg` change
together, and the hosted website (prova-cloud) follows the same tokens.
