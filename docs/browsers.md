# Browser management

*Nederlands: [browsers.nl.md](browsers.nl.md)*

The **Browsers** module takes over the management of Microsoft Edge and
Google Chrome on Windows and Linux devices. Every policy of the vendors'
Group Policy templates can be set: start pages, home button, the favourites
(bookmarks) bar with a managed folder, quick links on the new tab page,
third-party cookies, extensions, search engine, security and everything else
you would otherwise set with a GPO. It also works on PCs that are not in a
domain. Open **Browsers** in the menu.

## Profiles

A **browser profile** holds the policies of one browser and is assigned to
device groups. Windows and Linux devices in those groups get it.

1. **Browsers > New browser profile**: pick Edge or Chrome and start from the
   *business baseline* or an empty profile.
2. **Quick setup** shows the settings most organisations need, with editors
   for start pages, favourites and quick links.
3. **All policies** shows the whole template tree (about 640 Edge and 520
   Chrome policies) with search, in English and Dutch. The ⓘ button shows the
   vendor's explanation and a link to the documentation.
4. **Settings & assignment**: name, order and device groups.

Each policy is **mandatory** (locked for users) or, where the browser
supports it, **recommended** (a default that users may change). When two
profiles set the same policy, the one with the higher *order* wins. Browser
profiles win over the older browser-policy configurations
(see [configurations.md](configurations.md)).

**Import** takes `{"PolicyName": value}` JSON, an export of `edge://policy`
or `chrome://policy`, or a file made with **Export JSON**. Policies that the
templates of this version do not know yet are sent unchanged.

## On the device

The agent writes the policies where the browser reads them and checks them
every 30 minutes; what someone changed is put back and counted.

| | Mandatory | Recommended |
|---|---|---|
| Windows Edge | `HKLM\SOFTWARE\Policies\Microsoft\Edge` | `...\Edge\Recommended` |
| Windows Chrome | `HKLM\SOFTWARE\Policies\Google\Chrome` | `...\Chrome\Recommended` |
| Linux Edge | `/etc/opt/edge/policies/managed/fleetwarden.json` | `/etc/opt/edge/policies/recommended/fleetwarden.json` |
| Linux Chrome | `/etc/opt/chrome/policies/managed/` (and `/etc/chromium/...`) | `.../recommended/` |

Lists are numbered values in a subkey, dictionaries a JSON string, as in the
vendors' templates. Check the result at `edge://policy` or `chrome://policy`.

**PCs without a domain.** Some policies (home page, start-up pages, new tab
page and a few others) are only honoured on Windows PCs that are joined to
Active Directory or Entra ID, or enrolled in device management. They are
marked *Managed PCs only*. For Chrome, enrolling in the free Chrome
Enterprise Core (policy `CloudManagementEnrollmentToken`) also works.

Recommended policies need agent version 1.1 or later; older agents apply only
the mandatory ones.

## Permissions and module switch

Viewing needs *devices.view*; making and changing profiles needs
*config.manage* (administrators). The module key is `browsers`; when the
module is switched off, the API answers `module_disabled` and devices remove
the policies.

## Updating the catalog

The catalog is generated from the official templates and ships with
FleetWarden. Refresh it with `scripts/update-browser-catalog.sh` (needs curl,
unzip, cabextract, python3 and Go).
