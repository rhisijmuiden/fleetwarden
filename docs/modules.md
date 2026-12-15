# Modules

*Nederlands: [modules.nl.md](modules.nl.md)*

FleetWarden is built from modules. Under **Administration > Modules** you
switch each one on or off, so the interface only shows what you use. A
server used only for remote support, for example, can run with just
*Remote control* and *Manage without takeover*.

## What happens when a module is off

- Its pages disappear from the menu, device tabs, buttons and dashboard tiles.
- Its API answers `404 module_disabled`; MCP tools of the module are no longer
  offered to AI assistants.
- The server stops its background work (scans, schedules, catalog syncs) and
  sends agents no jobs for it. Agents also get the list of modules that are
  on and ignore jobs for the others.
- **Its data is kept**: policies, history, packages, keys and settings. Switch
  the module on again and everything is back.

Specific effects:

| Module | When switched off |
| --- | --- |
| Windows Update | Windows devices get Windows Update back in their own hands (as without a patch policy). |
| Linux updates | Linux devices are no longer scanned or patched. |
| Software deployment | No new installs or uninstalls; open deployments wait. The list of installed software stays (it is inventory). |
| Remote control | Open remote sessions and terminals end at once; chat stops. |
| Manage without takeover | Processes, services, logs and files cannot be opened. |
| Configuration management | Agents pause enforcing; what was applied stays. |
| Endpoint Management | The policy wizards disappear; configurations of existing policies stay and keep being enforced (they need Configuration management). |
| Browser management | Browser profiles are no longer sent; agents remove the Edge and Chrome policies FleetWarden set. Profiles are kept. |
| Drivers and firmware | No driver or BIOS installs in patch windows; catalog syncs stop. |
| Security | CVE matching, fixes and security scans stop; BitLocker keys are kept but hidden. |
| OS deployment | Boot media stop answering (installs in progress fail), the page disappears; sources, profiles and registrations are kept. |
| Power management | Power schedules stop; wake and restart buttons disappear. |
| Asset management | Asset register, licences and warranty alerts disappear. |
| Self-service and tickets | The tray app no longer offers the catalog or help requests; ticket sync stops. |
| AI assistants (MCP) | Assistants lose access at once; tokens are kept. |
| Microsoft Intune | Off by default. Intune sync stops; Intune columns and the device tab disappear. Settings and imported data are kept. |

Every module is on after installation except *Microsoft Intune*, which you switch on yourself.

Patch management stays in the menu while *Windows Update* or *Linux updates*
is on.

## The module bar

Every module that is on has a tab in the bar at the top of the screen. A tab
opens a menu with the module's **start page** and its pages. The start page
explains the process step by step (for example *create a patch policy*,
*assign it to groups*, *let devices scan*, *approve updates*, *follow the
results*); each step links to where you do it. Steps that need another role
say that an administrator does them. Tabs that do not fit go under **More**.

The menu on the left keeps the dashboard, devices, groups, reports, alerts
and administration.

## Always on

Devices and inventory, groups, agents and agent updates, users and sign-in,
reports and alerts, mail server, backup, gateways, distribution servers,
reverse proxy and the audit log form the core and cannot be switched off.

## Profiles

At the top of the Modules page a profile sets all switches at once:
*Everything*, *Remote control only*, *Patching and security* or *Custom*
(your own choice). Switching modules off always asks for confirmation and
lists what will happen. Every change is in the audit log
(`settings.modules`). Only administrators (permission *settings*) can change
modules; every signed-in user can see which ones are on.

After an upgrade every module is on, so nothing changes until you switch
something off.

## For developers

A module has one key, used everywhere:

- **Server**: `internal/modules` lists the keys. Check with
  `s.mods.On(key)`; guard new routes with `s.module(key, handler)`; routes
  from before the module framework are mapped centrally in
  `internal/server/modules.go` (`moduleRules`). Background work returns early
  when its module is off. The state is the setting `modules` (only modules
  that are off are stored).
- **Module bar**: areas, their pages and the steps of the start page are in
  `web/src/moduleNav.ts`; texts under `areas.<id>` in the translations.
- **Web**: `web/src/modules.tsx` exports `useModules()` with `on(key)`; menu
  items (`nav.ts`) and routes (`App.tsx`) take a `module` field. Names and
  descriptions are under `modules.names.<key>` and
  `modules.descriptions.<key>` in the translations.
- **Agent**: the `agent.config` message carries `modules`; the agent checks
  `moduleOn(key)` (`AgentConfig.ModuleOn` in `agentproto`) before it runs a
  job. Without a list (older server) every module is on.

A module whose code is not merged yet is marked `Planned` in
`internal/modules/modules.go`: code can already ask `On(key)` (always true),
but it is not shown on the Modules page until it is built.
