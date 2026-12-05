# Prova brand

Prova is the calm, exact sibling of [Sancho](https://sancho.observer): a notary for agent
work. It doesn't promise; it shows. *Prova* is Portuguese for **evidence**.

## Mark

![Prova mark](brand/mark.svg)

The **evidence frame**: camera viewfinder corners around what was captured, with a tick that
replaces the top-right corner and completes the frame. The frame is the evidence; the tick is
what it proves.

| File | Use |
| --- | --- |
| [`brand/mark.svg`](brand/mark.svg) | Light backgrounds |
| [`brand/mark-on-dark.svg`](brand/mark-on-dark.svg) | Dark backgrounds |
| [`brand/mark-mono.svg`](brand/mark-mono.svg) | One colour (`currentColor`): print, embossing, stamps |
| [`brand/app-icon.svg`](brand/app-icon.svg) | App icons, avatars, social profile pictures |
| [`../web/public/logo.svg`](../web/public/logo.svg) | Favicon and UI header; follows the OS light/dark setting |

Rules:
- Keep clear space around the mark of at least a quarter of its width.
- Smallest size: 16 px. Below 24 px use the plain mark, never the app icon's inner frame.
- Don't rotate it, outline it, add shadows or glows, put it on a gradient or photo, or
  recolour the frame and tick in anything but the pairs listed here.

## Wordmark

"Prova" set in **IBM Plex Sans 600**, tracking −1%, beside the mark at the mark's height
and with a gap of about a third of the mark's width. Where the domain matters (website header,
social), add ".observer" in IBM Plex Sans 400 in the muted colour. Always write the name
as **Prova** (capital P), never PROVA or prova in prose.

## Colour

Graphite and focus green: near-black ink with the green of a camera's focus-confirm light.
The green means "in focus, captured, proven", so it marks the tick, passed results and links.

| Token | Light | Dark | Use |
| --- | --- | --- | --- |
| `--bg` | `#f5f6f6` | `#0e1112` | Page ground |
| `--surface` | `#ffffff` | `#161a1c` | Cards, panels |
| `--surface-2` | `#ebeded` | `#1c2124` | Bands, hover |
| `--border` | `#d7dbdb` | `#2c3336` | Lines |
| `--text` | `#15191b` | `#e8ecec` | Ink; the mark's frame |
| `--text-2` | `#4a5155` | `#a8b1b4` | Secondary text |
| `--muted` | `#646c70` | `#8e979a` | Labels, metadata |
| `--accent` | `#1e2427` | `#dce3e4` | Primary buttons (graphite on light, near-white on dark) |
| `--accent-ink` | `#276b43` | `#7fd39e` | Links, active navigation |
| `--accent-soft` | `#e6eaea` | `#1f2629` | Selected states |
| `--focus` | `#2f7d4f` | `#7fd39e` | Focus green: the mark's tick, focus rings |
| `--good` | `#276b43` | `#7fd39e` | Passed / proven (always with a label) |
| `--bad` | `#a9471a` | `#f0a07a` | Failed (burnt orange, never red; always with a label) |
| `--warn` | `#7d5600` | `#f2cf7a` | Blocked, sensitive |

All text pairs meet WCAG AA (4.5:1). The page is mostly graphite and white; green is the
signal, so keep it for the tick, links, the active item and passed results, never as a
background wash or decoration.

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
