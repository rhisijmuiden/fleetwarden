# FleetWarden house styles

Each folder in `branding/` is one complete house style. **Kudde** is the default;
an administrator can switch to another style at runtime under
*Administration > Branding > House style*, without a rebuild.

| Folder | House style |
| --- | --- |
| `kudde/` | **Kudde** (default): light and calm, violet for action, mint for a healthy herd, a light menu and a module dock. See [kudde/BRAND.md](kudde/BRAND.md) |
| `pulse/` | Pulse: electric blue, a lime signal colour, an ink-blue menu and one colour per module. See [pulse/BRAND.md](pulse/BRAND.md) |
| `classic/` | Classic: the original FleetWarden style, neutral greys and one blue accent |

## How styles are wired in

The web UI imports every style's `theme.css`. Kudde sets the `--fw-*` tokens on
`:root`; Pulse and Classic scope their tokens to `<html data-style="pulse">` and
`<html data-style="classic">` and fall back to Kudde for tokens they do not set. The
chosen style is stored with the branding settings (`style`) and set on `<html>`
by `web/src/branding.tsx`.

| File | What it takes from the styles |
| --- | --- |
| `web/src/styles.css` | every `theme.css` (all `--fw-*` tokens) and the Tailwind colour names |
| `web/src/houseStyles.ts` | list of styles with their `tokens.json` and `logo.svg` (default logo, favicon, Branding page) |
| `internal/server/branding.go` | primary colour per style, sent to e-mails, PDF reports and agents (`Accent()`) |
| `internal/mail/templates.go`, `internal/reports/pdf.go` | neutral colours of e-mails and PDF reports (Kudde) |
| `packaging/windows/Tray/Theme.cs`, `Program.cs` | tray pop-up and tray icon (Kudde neutrals, accent from the server) |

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
`web/src/styles.css` (`bg-primary`, `text-primary-text`, `bg-ink`, `bg-sidebar`,
`bg-dock`, `bg-gradient-brand`, ...) and `var(--fw-module-<key>)` for module colours.

## Tokens

| Token | Tailwind | Use |
| --- | --- | --- |
| `--fw-primary`, `-hover`, `-contrast` | `bg-primary`, `text-primary-contrast` | one main action per screen, links, focus |
| `--fw-primary-text` | `text-primary-text` | links and active text on white (AA) |
| `--fw-primary-soft`, `-soft-border` | `bg-primary-soft`, `border-primary-soft-border` | calm highlight |
| `--fw-ink`, `--fw-ink-text` | `bg-ink`, `text-ink-fg` | the one dark surface: health tile, bulk bar |
| `--fw-accent`, `--fw-accent-contrast` | `bg-accent`, `text-accent-contrast` | active menu item, live state, the health ring |
| `--fw-sidebar`, `-text`, `-active`, `-active-text` | `bg-sidebar`, `text-sidebar-fg`, `bg-sidebar-active`, `text-sidebar-active-fg` | left menu (pages of the current area and administration) |
| `--fw-topbar`, `-text`, `-active`, `-indicator` | `bg-topbar`, `text-topbar-fg`, `bg-topbar-active`, `bg-topbar-indicator` | top bar |
| `--fw-dock`, `-active`, `-active-text`, `--fw-shadow-dock` | `bg-dock`, `bg-dock-active`, `text-dock-active-fg`, `shadow-dock` | the area dock in the top bar |
| `--fw-herd-healthy`, `-update`, `-vulnerable`, `-offline` | `bg-herd-*`, `text-herd-*` | one mark per device on the dashboard |
| `--fw-gradient-brand` (`--fw-brand-from`, `--fw-brand-to`) | `bg-gradient-brand` | logo tile, avatar, hero banners |
| `--fw-module-<key>` | `bg-tint`, `text-tint`, `bg-tint-soft` with `--tint` | one quiet colour per module key (`web/src/modules.tsx`), module start pages only |
| `--fw-shadow-card`, `--fw-shadow-pop` | `shadow-card`, `shadow-pop` | cards; menus and dialogs |

## White-label

Every colour is a CSS custom property. The *Administration > Branding* page
stores an organisation's own name, logo, favicon and colours and injects them
at runtime, so no rebuild is needed. They win over every house style; empty
fields fall back to the chosen style.

## Guidelines (all styles)

- Use `--fw-primary` for one main action per screen; everything else is neutral.
- Status colours (`success`, `warning`, `danger`, `info`) only carry status, never decoration.
- Administration menus live in the left sidebar; areas (Fleet and the modules) are the dock in the top bar,
  and the left menu shows the pages of the current area. Never two menus for the same thing.
- All text is available in English (default) and Dutch.
