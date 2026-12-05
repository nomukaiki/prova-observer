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

"Prova" set in **Bricolage Grotesque 700**, tracking −2%, beside the mark at the mark's height
and with a gap of about a third of the mark's width. Where the domain matters (website header,
social), add ".observer" in IBM Plex Sans 400 in the muted colour. Always write the name
as **Prova** (capital P), never PROVA or prova in prose.

## Colour

Notary violet, the ink of an official stamp, with Sancho's wheat gold for "proven" moments.

| Token | Light | Dark | Use |
| --- | --- | --- | --- |
| `--bg` | `#f6f6f9` | `#100f1a` | Page ground |
| `--surface` | `#ffffff` | `#181726` | Cards, panels |
| `--surface-2` | `#ecebf3` | `#1f1e30` | Bands, hover |
| `--border` | `#dad8e6` | `#2f2d45` | Lines |
| `--text` | `#1a1830` | `#ecebf5` | Ink; the mark's frame |
| `--text-2` | `#4d4a63` | `#b3b0c9` | Secondary text |
| `--muted` | `#6e6a85` | `#9693ad` | Labels, metadata |
| `--accent` | `#463a8f` | `#a99cf0` | Primary actions, links, the mark's tick |
| `--accent-soft` | `#e9e6f6` | `#262245` | Selected states |
| `--gold` / `--proof` | `#e7b04a` / text `#7a5512` | `#e7b04a` | "Proven": highlights, the app icon's tick |
| `--good` | `#2f7a3b` | `#7dcf8a` | Passed (always with a label) |
| `--bad` | `#a9471a` | `#f0a07a` | Failed (burnt orange, never red; always with a label) |
| `--warn` | `#7d5600` | `#f2cf7a` | Blocked, sensitive |

All text pairs meet WCAG AA (4.5:1). Violet is the brand; use it for one thing per view (the
primary action, the active item), not for decoration. Gold is rare: one "proven" moment per
screen at most.

## Type

Shared with Sancho:
- **Bricolage Grotesque 700**: headings and the wordmark only.
- **IBM Plex Sans 400 / 600**: everything else.
- **JetBrains Mono 400 / 600**: code, ids, HTTP methods, hashes.

The web UI ships them through `@fontsource`; the website loads the same families.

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
