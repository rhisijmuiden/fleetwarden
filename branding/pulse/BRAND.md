# Pulse

An optional house style (the default is Kudde, see `../kudde/BRAND.md`). Fresh and energetic, built
to feel like a control panel: you see the state of the fleet and what you can
do at a glance.

## Colours

| Role | Light | Dark | Use |
| --- | --- | --- | --- |
| Primary (Pulse Blue) | `#2E5BFF` | `#5B82FF` | Main action, links, focus, light top-bar indicator |
| Brand gradient | `#2E5BFF → #13C2E3` | same | Logo tile, avatar, dashboard hero |
| Accent (Volt) | `#B6F23A` | `#C4F54A` | Live state, active menu item, health ring, dark top-bar indicator |
| Sidebar (Ink) | `#0A1122` | `#050811` | Left menu |
| Background | `#F3F5FA` | `#070B14` | Page |
| Surface | `#FFFFFF` | `#0E1424` | Cards |
| Success / Warning / Danger / Info | `#0F9F6E` / `#D97706` / `#E5364B` / `#0B93D6` | `#2BD492` / `#FBB03B` / `#FF5A6E` / `#38BDF8` | Status only |

Volt is a signal colour: always on a dark surface or with dark text
(`--fw-accent-contrast`), never as text on white.

## Module colours

Each module has its own tint (`--fw-module-<key>`) for its tab icon, start page
header and charts, for example Windows Update blue, Software violet, Remote cyan,
Security rose, Configurations indigo, Assets amber. The full list is in
`tokens.json` (`module.light` / `module.dark`).

## Type and shape

- Inter (variable, optical sizes) for everything; headings are bold with tight
  letter spacing. JetBrains Mono for host names, CVE ids and code.
- Radius 6 / 10 / 14 / 20 px, soft card shadow, a glow only on live elements.

## Logo

A white shield with a lime pulse line on the blue-cyan gradient tile
(`logo.svg`, also the favicon). The tray icon uses the same shield.
