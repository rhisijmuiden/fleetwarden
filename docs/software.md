# Software deployment

*Nederlands: [software.nl.md](software.nl.md)*

FleetWarden installs and removes software on Windows and Linux devices. Open
**Software** in the menu for the library and the installed software, and
**Deployments** for the jobs and their results.

## The software library

**Software > Library > Add package** offers three sources:

- **winget catalog**: search the public winget catalog (the same catalog
  `winget` uses, over 15,000 applications). FleetWarden picks the best
  installer for each device (machine-wide, x64 or arm64, MSI before EXE) with
  the silent arguments from the catalog. Choose *Latest* to always install the
  newest version, or pin a version.
- **Upload installer**: your own `.msi` or `.exe` for Windows, or a `.deb` for
  Linux, up to 2 GB. FleetWarden recognises Inno Setup and NSIS installers and
  fills in their silent arguments; for other EXE installers enter the vendor's
  silent arguments (for example `/S`, `/quiet` or `/silent`).
- **apt package**: a package name such as `htop`, installed from the
  repositories the Linux device already uses.

Under *Advanced* you can set the name used to detect the program in
*Programs and Features*, an MSI product code and a timeout.

### The winget catalog

The server downloads the catalog index (about 20 MB) from
`cdn.winget.microsoft.com` once a day and keeps it in
`/var/lib/fleetwarden/catalog`. **Refresh now** on the Software page loads it
at once. The devices themselves don't need winget: the agent downloads the
installer straight from the vendor's HTTPS address and checks its SHA-256
hash against the catalog before it runs it. Some vendors (Google Chrome, for
example) replace the file behind the same link; for those packages turn on
*Allow a changed installer* under *Advanced*.

Uploaded installers are stored on the server (`/var/lib/fleetwarden/software`)
and only devices with an open job for that file can download them. They are
part of the backup (full and incremental), so a restore brings them back;
the winget catalog is not, it is downloaded again.

## Templates

Software > Library > **Add package** opens the package builder. Its first step
offers the template gallery: tested recipes for common applications (Chrome,
Firefox ESR, 7-Zip, Adobe Reader, Zoom, Teams, FortiClient VPN, Notepad++,
VLC, Visual C++ runtime, .NET Desktop 8, Temurin JRE, Git, PuTTY, WinSCP,
VS Code, KeePassXC, Greenshot, LibreOffice, PowerToys). A template holds the
installer source, silent options, detection rules, uninstall details and
options you can set (for example the Firefox language or the Zoom SSO
domain). Built-in templates ship with FleetWarden updates.

- **Use** fills the builder from the template with the options you chose.
- **Save as template** in the builder stores your own template. Saving a copy
  of a built-in template keeps the original and adds `-own` to the key.
- **Export** downloads your own templates as JSON
  (`fleetwarden-software-templates`, version 1); **Import** reads such a file.
  At most 500 own templates.

## The package builder

The builder is a step-by-step page at `/software/packages/new` (or
`/software/packages/<id>` to edit):

1. **Source**: winget, an upload (MSI, EXE, ZIP), a download URL (HTTPS, public
   addresses only) or a PowerShell script.
2. **Files**: for a ZIP, the command to run inside the unpacked folder
   (`setup.cmd`, `install.ps1`, `setup.msi /qn`, ...). Paths outside the folder
   are rejected.
3. **Install**: silent arguments, pre and post scripts (PowerShell), success
   codes and codes that mean "restart needed".
4. **Detection**: rules that must *all* match: installed program (name and
   optional minimum version), file (optional file version), registry value,
   MSI product code, or a script that exits 0. The agent checks the rules
   before installing (already installed means skipped) and after installing
   (a failed check fails the job).
5. **Requirements**: architecture (x64, x86, arm64), minimum Windows build and
   free disk space. Devices that do not meet them report "not applicable".
6. **Dependencies and supersedes**: dependencies install first, in order, and
   are skipped when their own detection already matches. Cycles are refused.
   A package can supersede older packages, optionally uninstalling them first.
   **Update devices with an older version** in the library deploys the new package to all devices that
   still have a superseded package. A package that another package depends on
   or supersedes cannot be deleted.
7. **Self-service**: offer the package in the tray app catalog.

## Microsoft 365 Apps

Pick **Microsoft 365 Apps** as the source in the package builder, or start
from one of the templates (Apps for enterprise, Apps for business, Outlook
only, Apps with Visio). Devices install straight from Microsoft's Office CDN:
the agent downloads the Office Deployment Tool (`setup.exe` from
`officecdn.microsoft.com`), checks that it carries a valid signature of
Microsoft Corporation, and runs `setup.exe /configure` with a
`configuration.xml` that FleetWarden builds. Nothing is stored on your server.

- **Products**: one suite (enterprise or business, also the EEA editions
  without Teams) plus Visio and Project.
- **Apps**: click an app to leave it out (for example only Outlook).
- **Channel, architecture, languages**: the language of Windows (with English
  as fallback) and/or fixed languages such as `nl-nl`.
- **Updates**: *Microsoft, automatically* lets Office update itself on its
  channel. *FleetWarden, controlled* turns automatic updates off and brings
  devices to a build you pin, or to the newest build of the channel once it
  has been out for a waiting period (default 7 days). FleetWarden reads
  Microsoft's list of builds every 6 hours; when the target changes, devices
  in ongoing deployments of the package get the update.
- **Options**: remove older MSI Office first, shared computer activation
  (Remote Desktop), close open Office apps.

Detection checks `ProductReleaseIds` (and in controlled mode
`VersionToReport`) under
`HKLM\SOFTWARE\Microsoft\Office\ClickToRun\Configuration`. Uninstalling
Microsoft 365 Apps from the inventory runs Office's own removal unattended.
Changing the apps or languages applies to new installs.

## Deploying

Choose **Deploy** next to a package and pick groups, devices or both:

- **Keep the groups up to date**: devices that join the groups later get the
  job as well, until you cancel the deployment.
- **Start later**: the devices start from the chosen time.
- **Expires after**: devices that haven't started (for example because they
  were offline) are marked *expired* after this many days.

Each device runs one software job at a time, and never at the same time as a
patch install. The agent first checks whether the program is already
installed (with the same or a newer version); then the job is *skipped*.
Otherwise it downloads, installs silently as SYSTEM or root, and reports the
result: exit code, the end of the installer log, the version it finds
afterwards and whether a restart is needed (exit codes 3010 and 1641). A job
that needs a restart doesn't restart the device; the next patch window or you
do that.

**Deployments** shows every deployment with its progress. Open one to see the
result per device, the installer log, and to **Retry** failed devices or
**Cancel** the rest. A device's **Software** tab shows its own jobs and has
**Install software** for one device.

## Software sets

**Software > Sets** bundles packages that belong together, such as
*Standard workstation*, and links them to groups. A set keeps one ongoing
deployment per package (named *Set: package*): devices that join a group get
the whole set, in the order of the list, and a new version of a package goes
out again. The card shows how many devices have everything and how many have
a failure.

- Taking a package or group out of a set stops the jobs that have not started
  yet. Installed software stays on the devices; use **Uninstall** for that.
- Deleting a set stops its deployments the same way. A package that is in a
  set can't be deleted, and a set's deployments can only be stopped by
  changing the set.
- A set holds at most 50 packages and 100 groups. You need the **Deploy and
  uninstall software** permission, and you can only link groups you may manage.

## Fixing vulnerabilities from the library

When an open CVE on a device is fixed by a newer version of a package in the
library (matched by winget ID or program name, and not pinned to an older
version), the library shows *Fixes N CVEs on N devices* next to the package.
**Roll out fix** installs the package on exactly those devices. Vulnerabilities
can also do this automatically; see docs/vulnerabilities.md.

## Uninstalling

You can remove any program from the inventory, also programs FleetWarden
didn't install:

- **Software > Installed software** lists every program across your devices.
  **Uninstall** selects every device that has it; deselect devices or add
  groups as you like.
- On a device's **Software** tab, the bin icon removes a program from that
  device.

On Windows the agent uses the program's quiet uninstaller when it has one,
`msiexec /x {product code} /qn /norestart` for MSI packages, and the standard
silent switches for Inno Setup and NSIS uninstallers. For other programs add
the vendor's silent arguments under *Uninstall arguments*. On Linux it runs
`apt-get remove` (or `purge` with *Remove configuration files too*). The
FleetWarden agent itself can't be removed this way.

## Browser updates

**Software > Browsers** shows the version of Google Chrome, Microsoft Edge
and Mozilla Firefox on every Windows device, next to the newest version in
the winget catalog. **Update browsers** starts a deployment for the outdated
devices; you can also start one from **Deploy** for groups (with *Keep groups
up to date*) or schedule it with *Start later*.

For each device the agent:

1. checks which browsers are installed for the whole computer and older than
   the catalog. Up-to-date or missing browsers are skipped. Firefox keeps its
   edition (ESR) and language (for example `Mozilla.Firefox.nl`).
2. downloads the installers and checks their SHA-256 hash.
3. if a browser is open, shows a pop-up: *Google Chrome will be updated. The
   browser closes in 60 seconds and your tabs come back afterwards.* The user
   can postpone with the same settings as the patch policy of the device's
   group (default 3 times, 60 minutes). The deployment shows *Waiting for the user* while
   it is postponed.
4. closes the browsers: Chrome and Edge get a normal close for all windows at
   once and start again with `--restore-last-session`; Firefox is ended and
   restores its session on the next start
   (`browser.sessionstore.resume_session_once`).
5. installs silently, opens the browsers again for the user and reports the
   versions before and after.

Browser updates need the FleetWarden tray app (installed with the agent) for
the pop-up and to reopen the browsers. Without a signed-in user the update
runs at once.

## Permissions

- **Manage the software library** (`software.manage`, administrators): add,
  change and delete packages, upload installers, refresh the catalog.
- **Deploy and uninstall software** (`software.deploy`, administrators and
  technicians): start, retry and cancel deployments.
- Read-only users see the library, the installed software and the
  deployments. Users limited to device groups only see and target their own
  groups.

## Reverse proxy

Uploads can be up to 2 GB. Set the upload limit of your reverse proxy
accordingly, for nginx `client_max_body_size 2g;` (see
[reverse-proxy.md](reverse-proxy.md)).
