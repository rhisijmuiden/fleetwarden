# FleetWarden house styles

Each folder in `branding/` is one complete house style. **Pulse** is the default;
an administrator can switch to another style at runtime under
*Administration > Branding > House style*, without a rebuild.

| Folder | House style |
| --- | --- |
| `pulse/` | **Pulse** (default): electric blue, a lime signal colour, an ink-blue menu and one colour per module. See [pulse/BRAND.md](pulse/BRAND.md) |
| `ijmond360/` | IJmond360, taken from the TV Station Manager project and ijmond360.nl |
| `classic/` | Classic: the original FleetWarden style, neutral greys and one blue accent |

## How styles are wired in

The web UI imports every style's `theme.css`. Pulse sets the `--fw-*` tokens on
`:root`; the other styles scope theirs to `<html data-style="ijmond360">` or
`data-style="classic"` and fall back to Pulse for tokens they do not set. The
chosen style is stored with the branding settings (`style`) and set on `<html>`
by `web/src/branding.tsx`.

| File | What it takes from the styles |
| --- | --- |
| `web/src/styles.css` | every `theme.css` (all `--fw-*` tokens) and the Tailwind colour names |
| `web/src/houseStyles.ts` | list of styles with their `tokens.json` and `logo.svg` (default logo, favicon, Branding page) |
| `internal/server/branding.go` | primary colour per style, sent to e-mails, PDF reports and agents (`Accent()`) |
| `internal/mail/templates.go`, `internal/reports/pdf.go` | neutral colours of e-mails and PDF reports (Pulse) |
| `packaging/windows/Tray/Theme.cs`, `Program.cs` | tray pop-up and tray icon (Pulse neutrals, accent from the server) |

To add a style: create a folder with the files below, scope its `theme.css` to
`:root[data-style="<name>"]`, import it in `styles.css`, and add it to
`houseStyles.ts` and `houseStyles` in `internal/server/branding.go`.

## What a style folder contains

| File | Purpose |
| --- | --- |
| `tokens.json` | Source of truth for colours, radius, fonts and shadow (light and dark) |
| `theme.css` | The same tokens as CSS custom properties (`--fw-*`), imported by the web UI |
| `logo.svg` | Square logo, used in the menu, sign-in page, Info dialog and as favicon |
| `BRAND.md` | Guidelines (optional) |

Every style defines the same `--fw-*` variables, so switching never needs UI changes.
UI code never hard-codes brand colours: use the Tailwind classes from
`web/src/styles.css` (`bg-primary`, `text-accent`, `bg-sidebar`, `bg-topbar`,
`bg-gradient-brand`, ...) and `var(--fw-module-<key>)` for module colours.

## Tokens

| Token | Tailwind | Use |
| --- | --- | --- |
| `--fw-primary`, `-hover`, `-contrast` | `bg-primary`, `text-primary-contrast` | one main action per screen, links, focus |
| `--fw-accent`, `--fw-accent-contrast` | `bg-accent`, `text-accent-contrast` | active menu item, live state, the health ring |
| `--fw-sidebar`, `-text`, `-active` | `bg-sidebar`, `text-sidebar-fg`, `bg-sidebar-active` | left menu (administration and core pages) |
| `--fw-topbar`, `-text`, `-active`, `-indicator` | `bg-topbar`, `text-topbar-fg`, `bg-topbar-active`, `bg-topbar-indicator` | top bar with the module tabs |
| `--fw-gradient-brand` (`--fw-brand-from`, `--fw-brand-to`) | `bg-gradient-brand` | logo tile, avatar, hero banners |
| `--fw-module-<key>` | `bg-tint`, `text-tint`, `bg-tint-soft` with `--tint` | one colour per module key (`web/src/modules.tsx`) |
| `--fw-shadow-card`, `--fw-shadow-pop` | `shadow-card`, `shadow-pop` | cards; menus and dialogs |

## White-label

Every colour is a CSS custom property. The *Administration > Branding* page
stores an organisation's own name, logo, favicon and colours and injects them
at runtime, so no rebuild is needed. They win over every house style; empty
fields fall back to the chosen style.

## Guidelines (all styles)

- Use `--fw-primary` for one main action per screen; everything else is neutral.
- Status colours (`success`, `warning`, `danger`, `info`) only carry status, never decoration.
- Administration menus live in the left sidebar; modules are tabs in the top bar.
- All text is available in English (default) and Dutch.
