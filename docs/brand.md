# Prova brand

Prova is the calm, exact sibling of [Sancho](https://sancho.observer): a notary for agent
work. It doesn't promise; it shows. *Prova* is Portuguese for **evidence**.

## Mark

![Prova mark](brand/mark.svg)

The **tick tile**: a white tick on an iris rounded square. A tick is the plainest way to say
"proven", and the tile keeps it solid at 16 px and on any background. Its short arm curls
into a bowl, so the tick is also a **d** (a P turned upside down): Prova's initial, drawn
at the angle of the tick. At 16 px the bowl closes and it reads as a heavier tick.

| File | Use |
| --- | --- |
| [`brand/mark.svg`](brand/mark.svg) | Everywhere: the tile reads the same on light and dark |
| [`brand/mark-on-dark.svg`](brand/mark-on-dark.svg) | Same as `mark.svg`; kept for existing links |
| [`brand/mark-mono.svg`](brand/mark-mono.svg) | One colour (`currentColor`, tick cut out): print, embossing, stamps |
| [`brand/app-icon.svg`](brand/app-icon.svg) | App icons, avatars, social profile pictures |
| [`../web/public/logo.svg`](../web/public/logo.svg) | Favicon and UI header; first MCP `serverInfo.icons` entry |
| [`../web/public/favicon.ico`](../web/public/favicon.ico) | 16/32/48 px favicon for browsers and favicon services that skip SVG |
| [`../web/public/apple-touch-icon.png`](../web/public/apple-touch-icon.png) | 180 px full-bleed home-screen icon |
| [`../web/public/icon-512.png`](../web/public/icon-512.png) | 512 px tile for MCP clients that want a raster icon |
| [`../web/public/og-image.png`](../web/public/og-image.png) | 1200x630 link preview (Open Graph); the api fills in the team's origin |

Geometry (32-unit grid): square with corner radius 8 (7 for app icons), tick path
`M23.5 10.7L12.9 21.3l-3.3-3.3a3.5 3.5 0 0 1 4.95-4.95l3.3 3.3` (stem at 45°, the short arm
the tick's length, bowl radius 3.5), stroke 3.4, round caps and joins. Before 2026-12 the
tick was `M9 16.6l4.7 4.7L23.4 11.4`, stroke 3.6.

Rules:
- Keep clear space around the mark of at least a quarter of its width.
- Smallest size: 16 px.
- Don't rotate it, outline it, add shadows or glows, put it on a gradient or photo, or
  recolour it in anything but iris with a white tick (or one colour with `mark-mono.svg`).
- It's a drawn mark, not the ✅ emoji; never substitute the emoji for it.

## The cat

Prova has a pet: a line-drawn cat with a cardboard box, from Schrödinger's thought
experiment (Prova is an observer). It appears on pages where something is or might be gone:
a deleted proof (the cat looks into an empty box), a proof in the trash (it peeks out, the
tick half there) and 404 (asleep on a closed box). See ADR 0028 and
`web/src/components/Quantum.tsx`.

- It's an illustration, never the logo: the tick tile stays the mark.
- Lines only, 2.5 units on a 240 × 190 grid, round caps, in the secondary text colour, filled
  with the page ground. The tick inside is iris. No gradients, glows, shading or colour fills.
- Copy around it may wink at quantum mechanics (`|ψ⟩ = |deleted⟩`) but always says plainly
  what happened and what to do next.

## Wordmark

"Prova" set in **IBM Plex Sans 700**, tracking −3%, beside the mark at the mark's height
and with a gap of about a third of the mark's width. Where the domain matters (website header,
social), add ".observer" in IBM Plex Sans 500 in iris (`#5b3df5` light, `#a99bff` dark).
Always write the name as **Prova** (capital P), never PROVA or prova in prose.

## Colour

Ink and iris: near-black ink with a vivid iris violet, the colour of the mark's tile. Iris
is the brand's voice: the mark, primary buttons, links, focus and the active item. Mint means
passed.

| Token | Light | Dark | Use |
| --- | --- | --- | --- |
| `--bg` | `#f6f6fa` | `#0d0e16` | Page ground |
| `--surface` | `#ffffff` | `#15161f` | Cards, panels |
| `--surface-2` | `#ededf4` | `#1b1d29` | Bands, hover |
| `--border` | `#dcdce6` | `#2a2c3b` | Lines |
| `--text` | `#14151f` | `#ececf4` | Ink; the wordmark |
| `--text-2` | `#474959` | `#abadc0` | Secondary text |
| `--muted` | `#626475` | `#8f92a6` | Labels, metadata |
| `--accent` | `#5b3df5` | `#a99bff` | Primary buttons (white text on light, ink text on dark) |
| `--accent-ink` | `#4b2ee0` | `#b7abff` | Links, active navigation, primary hover |
| `--accent-soft` | `#ece8ff` | `#232540` | Selected states, secondary buttons |
| `--focus` | `#5b3df5` | `#a99bff` | Focus rings |
| `--good` | `#0b7a55` | `#4be0a8` | Passed / proven (always with a label) |
| `--bad` | `#a9471a` | `#f0a07a` | Failed (burnt orange, never red; always with a label) |
| `--warn` | `#7d5600` | `#f2cf7a` | Blocked, sensitive |

The mark's tile is always `#5b3df5`, also on dark backgrounds. All text pairs meet WCAG AA
(4.5:1). Pages are mostly ink and white; keep iris for the mark, actions, links and the
active item, never as a background wash. Corners are rounded: 12 px cards, 8 px controls.

## Type

Prova is read by developers and product people, so type is plain and built for reading,
not for character:
- **IBM Plex Sans 400 / 600**: headings, the wordmark and all text. Headings use 600 with
  slight negative tracking (−1%); no display face, no italics for emphasis in headlines.
- **JetBrains Mono 400 / 600**: code, ids, HTTP methods, hashes.

Both are shared with Sancho (which adds a display face for headings; Prova doesn't). The web
UI ships them through `@fontsource`; the website loads the same families.

## Voice

Calm, exact, a little dry, with a wink. Sancho is the witty one; Prova is the notary who
lets the evidence speak.
- Say what was shown, not what is claimed: "3 scenarios, 14 steps, 2 recordings", not
  "fully tested".
- Short sentences, plain words, numbers over adjectives.
- Hero line: *Your agent says it works. Prova shows you.*

## Don't

- Gradients, glows, mesh or blob backgrounds, sparkles, or anything that looks generated.
- The warm clay-and-cream look of AI products.
- Red for errors.
- Emoji as icons.
