# Kudde

The default house style (December 2026). *Kudde* is Dutch for herd: the
product watches over a herd of devices, and the interface should feel like
looking at one. Light, alive and technical. A calm, neutral canvas; colour is
used for meaning, almost never for decoration.

## Principles

- **One memorable thing per screen.** On the dashboard that is the herd: one
  mark per device. Everything around it stays quiet.
- **Colour carries state.** Mint means healthy and online, violet means
  "needs an update" and is also the action colour, orange means vulnerable,
  a grey ring means offline. Nothing else gets a colour of its own.
- **One menu at a time.** The top bar holds the areas as a floating dock; the
  light menu on the left holds only the pages of the area you are in, plus the
  administration pages.
- **Mono for machines.** Geist Mono for numbers, versions, host names, CVE ids
  and the small-caps menu headings.

## Colours

| Role | Light | Dark | Use |
| --- | --- | --- | --- |
| Background | `#F7F8FB` | `#101115` | Page and left menu |
| Surface | `#FFFFFF` | `#17181D` | Cards, dock, active menu item |
| Border | `#E4E7EF` | `#2A2B34` | Hairlines |
| Ink (text) | `#0B1020` | `#ECEDF3` | Text; ink is also the active dock pill and the one dark tile |
| Muted text | `#5A6178` | `#9A9FB2` | Secondary text (AA on background and surface) |
| Primary (violet) | `#6D4AFF` (hover `#5A36F0`) | `#A28FFF` with ink text | One main action per screen, focus ring |
| Violet text | `#4B32E0` | `#B5A6FF` | Links and active text on white |
| Soft violet | `#F0EEFF` / border `#DCD5FF` | `#221D3D` / `#3A3168` | Calm highlight (next patch round) |
| Mint | `#12B886` | `#2EE6A8` | Healthy, online, live. Marks only on light; bright mint only on dark |
| Vulnerable | `#F2542D` (marks), `#C93A14` (text) | `#FF7A57` | Exploitable, needs action now |
| Offline | ring `#8E95AB` | ring `#6B7186` | Device not reachable |
| Success / Warning / Danger / Info (text) | `#08805C` / `#A15A00` / `#C93A14` / `#2563C9` | `#2EE6A8` / `#F5B14C` / `#FF7A57` / `#6CA8FF` | Status text and badges, AA on white |

The sketch named `#B9BFD0` for the offline ring and `#D43D17` for orange text.
Both were darkened slightly (`#8E95AB`, `#C93A14`) so they keep WCAG AA
contrast as a graphic (3:1) and as text (4.5:1) on every surface they appear
on. Mint `#12B886` is never used as text on white (2.5:1); use `--fw-success`.

Dark mode is graphite, not navy: neutral greys with a faint warmth, the violet
lifted to `#A28FFF` (with ink text on violet buttons, 7:1) and the bright mint.

## Module colours

Every module keeps a tint (`--fw-module-<key>`), but muted, and it is only used
on the module's start page. Each tint keeps 4.5:1 with white text. Never use a
tint as a decorative tile behind every card.

## Type

- **Geist** (variable) for everything. Page titles 24–28 px semibold with
  -0.02em tracking; body 14 px; small text 12–13 px.
- **Geist Mono** for numbers in KPI tiles, versions (`v1.4.2 · test`), host
  names, CVE ids and the small-caps menu headings (11 px, +0.08em tracking).
- Use tabular numbers for anything that updates live.

## Shape

- Radius 6 / 10 / 14 / 20 px. Pills (fully round) for the dock, its items and
  status chips.
- Shadows are barely there: a 1 px lift on cards, a soft float under the dock
  and the active menu item, a deeper one for menus and dialogs only.

## Logo

A rounded violet tile (rx 9 on 32) with a grid of white dots: the herd. One
dot is light violet (`#B6A6FF`) and one, mint (`#2EE6A8`), has stepped out of
the grid: the device that needs you. `logo.svg` is the full mark, `favicon.svg`
has larger dots for 16 px. The product name next to it comes from the
branding settings.

## Shell

```
[logo] Name   ( Fleet | Updates | Software | … | More )   search  v1.4.2 · test  ◐  EN  (RH)
───────────────────────────────────────────────────────────────────────────────
FLEET          │
  Dashboard    │   page
  Devices      │
ADMINISTRATION │
  Users …      │
```

- Top bar: logo and name, the areas as a white pill dock (active area is an
  ink pill), then search, version/channel (opens About and updates), theme,
  language and the account menu.
- Left menu: light, the pages of the current area and the administration
  block. Headings in mono small caps; the active page is a white card with a
  hairline shadow. The menu can be hidden; on phones it is a drawer that also
  lists the areas.
