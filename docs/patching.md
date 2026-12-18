# Patch management

*Nederlands: [patching.nl.md](patching.nl.md)*

FleetWarden installs Windows updates and apt updates (Debian, Ubuntu, Proxmox
VE) in maintenance windows you set per device group. Open **Patch management**
in the menu.

## How it works

1. Create a **patch policy** under **Patch management > Policies** and assign
   it to one or more groups under **Groups** (edit a group, *Patch policy*).
   Devices in a group without a policy are not patched automatically.
2. Online agents scan for missing updates at the interval under **Settings >
   Agent scans** (every 6 hours by default; a group can have its own) and
   right after a job. **Scan now** on a device's **Updates** tab
   scans at once.
3. When the window opens, the server sends each online device one job with its
   approved updates. Devices that are offline get their updates in the next
   window. A window may run past midnight; it uses the policy's time zone (or
   the server's).
4. The agent asks the logged-on user first when the policy says so, installs,
   and restarts according to the restart setting. The job and its result per
   update show in the device's patch history and under **Patch management >
   Overview**.

## Approval

Each update falls into a category: security, critical, cumulative,
definitions, feature updates or other. Drivers and firmware are not patches:
they go through your own repository, see [drivers.md](drivers.md). On Linux an update is
*security* when it comes from a security suite (for example
`trixie-security`); everything else is *other*.

Per category the policy says:

- **Approve automatically**, optionally only after a number of days (counted
  from the release date, or from when FleetWarden first saw the update). The
  default waits 7 days for cumulative updates and 3 days for other updates.
- **Approve by hand**: only installed after you approve it.
- **Never install** (the default for feature updates such as a new Windows
  version).

Under **Patch management > Updates** you see every missing update across your
devices. **Approve** or **Decline** applies to every device and always wins
over the category rule; **Follow policy** removes the decision. On a device's
**Updates** tab you can also select updates and install them right away
(outside the window), for example a fix for one machine.

### Patch groups: continuous installs, schedules and exclusions

Every patch policy is a patch group: the device groups it is assigned to
follow its rules. Besides the approval per category a policy has:

- **Schedule**: the window on chosen week days, or once a month a number of
  days after Patch Tuesday (the second Tuesday), for example servers two
  days after Patch Tuesday.
- **Install continuously**: approved updates of the kinds you pick (for
  example definitions and security updates) install as soon as a scan
  finds them, also outside the window, in the background. **Updates that
  need a restart** then wait for the window, install now and restart at
  the weekly restart (or in the next window), or install and restart at
  once under the restart rule of the policy.
- **Weekly restart**: devices that wait for a restart restart once a week
  at a fixed day and time.
- **Exclusions**: part of a title, a KB number or a package name (`*` and
  `?` are wildcards). A matching update is never approved automatically;
  it installs only once you approve it by hand.

### Test devices (optional)

Under **Patch management > Updates > Auto-approval** you see per patch group
what it approves by itself, and you can pick test devices (single devices or
whole groups). They are not required: only policies with **Wait for test
devices** on use them. Test devices get the chosen categories as soon as the
category rule approves them. The devices of a waiting policy follow only
after the update installed without errors on the number of test devices you
set, plus a waiting time (default 24 hours). When an update fails on a test
device it is held, unless you turn off *stop on failure*. An update no test
device needs is approved after the fallback period (default 7 days). The
device **Updates** tab marks test devices with a badge.

### Scanning and missed windows

Every device is scanned for updates, also without a patch policy; installing
still needs a policy. A newly enrolled device gets a full scan right away
(software, updates, security status and BIOS), and **Full scan** on a device
or in the bulk menu does the same later. When a device was offline during its
maintenance window, FleetWarden catches up within 72 hours (setting on the
auto-approval page) with the updates that were approved at the start of the
missed window. Drivers are left for the next regular window.

## Drivers and firmware

A policy also says whether devices install the drivers and firmware from the
[driver repository](drivers.md) in its window (**Install drivers from the
repository**, on by default, and **Install firmware (BIOS/UEFI) from the
repository**, off by default). They use the same window, pop-up and restart
settings as the other updates, in the same job.

## Restart and the user

- **Let the user choose, restart by the deadline** (default for new
  policies): after installing, the user picks when to restart (in 1, 2, 4 or
  8 hours, or as late as allowed), or restarts now. *Postpone at most* (1 to
  72 hours, default 12) is the deadline: after it the device restarts anyway.
  *Warning* minutes before the restart (default 30) a notification appears
  that the user can dismiss or use to postpone (within the deadline). In the
  last *Countdown* minutes (default 5) a countdown stays at the bottom right
  with only **Restart now**. The tray menu always offers **Restart now** and
  **Change restart time**. Without a logged-on user, or when the user logs
  off, the device restarts right away. The job stays open until the restart
  and shows the planned time; a restart of the agent keeps the plan. Agents
  older than this version ask with the old postpone pop-up instead.
- **Ask the user, then restart**: the user may postpone the restart (up to
  *Times the user may postpone*, each time by *Postpone by* minutes); after
  the last postpone the device restarts anyway.
- **Restart automatically**: restarts right after installing; a logged-on
  Windows user sees the pop-up with a countdown first.
- **Never restart**: the device reports *Restart pending* and you restart it
  yourself.

With **Ask the logged-on user first**, Windows shows a pop-up at the bottom
right before installing, with the same postpone rules. A restart always
shows the pop-up to a logged-on user, also when this is off. Without an
answer within the countdown the job goes ahead. Without a logged-on user
(servers) the job starts right away. The pop-up uses your branding (product
name and colour) and the user's Windows language (English or Dutch).

The pop-up comes from the FleetWarden tray app (`FleetWardenTray.exe`),
which the MSI installs next to the agent. It starts at logon, and the agent
also starts it in open sessions when it has something to ask. It needs no
extra runtime (.NET Framework 4.7.2 is part of Windows 10 and 11) and talks
to the agent service over a local named pipe only.

### What the user sees

Under **What the user sees** in the policy (Windows, through the tray app):

- **Notify the user about FleetWarden activity**: a short notification at
  the bottom right when software is installed or removed through
  FleetWarden, and when updates install without a progress screen. It
  closes by itself.
- **Progress screen while updates install**: *Off*, *Window* (bottom right:
  the current update, a bar with percentage, phase and time left, and
  whether a restart follows) or *Full screen* (the same, large, with the
  steps preparing, downloading, installing and done). The user can shrink
  the full screen to the window and keep working.
- **Lock the full screen**: *Never*, *For feature updates* (Windows
  upgrades), *For updates that need a restart* or *For every update job*. A
  locked screen covers every monitor, stays on top and cannot be closed
  until the job ends; it is released when the job finishes or fails, or when
  the agent stops. It is a notice, not a security barrier: Ctrl+Alt+Del
  still works.

The percentage comes from Windows Update itself (download and install
progress, polled every second); between reports the bar moves on by an
estimate, and the time left is calculated from the progress so far. The job
history shows the percentage while a job runs. These settings follow the
policy of the device's group; devices without a patch policy get no
activity notifications.

## Windows Update

With **Take over Windows Update** on (the default), the agent turns off
Windows' own automatic installs, so updates only arrive in your windows.
Turning it off, or removing the policy, gives control back to Windows.

If devices also get updates from Intune (Windows Update for Business) or a
WSUS server set by GPO, choose one tool to be in charge: two tools that both
install updates will get in each other's way. FleetWarden uses the update
source Windows is configured for (Microsoft Update or WSUS) and shows it on
the device.

### Takeover settings

**Updates > Takeover settings** (Windows Update module) holds the settings for
every Windows device in a group with a patch policy:

| Setting | What the agent does |
| --- | --- |
| Also update other Microsoft products | Registers the Microsoft Update service, so Office (MSI), .NET, Visual C++ and SQL Server tool updates show up too. Removed again when switched off, if FleetWarden registered it. |
| Hide Windows Update from users | Sets `SetDisableUXWUAccess`: users cannot check for, install or pause updates in Settings. |
| Keep devices on one version | Sets `TargetReleaseVersion`, `ProductVersion` and `TargetReleaseVersionInfo` (for example Windows 11 24H2). Feature updates also need approval in the policy. |
| Conflicts: report | Shows WSUS, Intune, deferral and Group Policy auto-install settings on the Devices tab. |
| Conflicts: override | Sets `UseWUServer` to 0 and removes Windows Update for Business deferral and pause policies. Intune policies are only reported. |

The agent remembers every value it replaces (in
`HKLM\SOFTWARE\FleetWarden`, value `WindowsUpdateSettings`) and puts it back
when a setting goes off, the policy is removed or the Windows Update module
is switched off. It applies the settings again before each scan, because
Group Policy may write its own values back.

### Devices tab

**Updates > Devices** lists every device with its Windows version and build,
the update source, conflicts, the number of missing critical, security and
other updates, the status and the last scan. Open a row to see each update
and whether it is approved, approved from a date, waiting for approval or
declined, and to scan again.

### Emergency stop

**Emergency stop** at the top of the Updates page stops every update install
for 1 to 35 days (default 7), for example when a cumulative update causes
trouble:

- no update jobs start, not in the window, not by hand, not from
  self-service or the vulnerability fixes; a job waiting for the user does
  not install;
- Windows' own updates are paused as well (the same pause as in Settings),
  also on devices FleetWarden does not take over;
- scans go on.

**Resume updates** ends it early; it ends by itself at the chosen date.

### Server cache

By default every device downloads its update files from Microsoft. Under
**Updates > Server cache** you can choose **Server cache** instead: the
management server downloads each approved update once and devices (and
distribution servers) get the files from there.

- Devices report the download links of their missing updates with each scan.
  The server only fetches files of approved updates, and only from Microsoft
  download hosts; each file is checked against its SHA-1 from Microsoft.
- **Fetch ahead** (0-72 hours, default 24) caches updates that become
  approved within that time, so they are ready when the maintenance window
  opens.
- A failed download is retried 3 times, then marked failed; **Retry failed**
  queues those again.
- **Maximum size** (default 200 GB) and **Remove after** (default 30 days)
  keep the cache in check; files a device still needs are never removed.
  **Download limit** caps the bandwidth to Microsoft.
- On the device, the agent downloads the files (from its distribution server
  when it has one, otherwise from the management server), checks their
  SHA-256 and hands them to Windows Update with `CopyToCache`; Windows then
  installs as usual. Updates whose files are not (all) in the cache are
  downloaded from Microsoft, unless **Only from the cache** is on: then they
  wait and the job reports them as failed with "not in cache yet".
- The cache lives in the data directory (`wucache`) and is not part of
  backups.

Some updates (for example parts of checkpoint cumulative updates) do not
publish download links; those always come from Microsoft, or wait when
**Only from the cache** is on.

### Offline scan (wsusscn2.cab)

Devices without internet can't ask Microsoft which updates they miss. Under
**Updates > Server cache > Offline scan** they scan with Microsoft's offline
scan catalog, *wsusscn2.cab*, instead:

- **As a fallback**: devices scan online, and with the catalog when Microsoft
  doesn't answer.
- **Always offline**: every device scans with the catalog only.
- **Always offline for these groups**: only devices in the chosen groups (for
  example a production network without internet).

Devices that always scan offline need the server cache as the update source,
because they can't download from Microsoft either: the settings can't be
saved otherwise. The server fetches the catalog from Microsoft (about 700 MB)
when it's turned on, checks for a new one every 12 hours (**Check now** does
it right away) and keeps it in the update cache; distribution servers copy it.
The agent fetches a new catalog once, from a distribution server or the
server, and registers it with Windows Update, which checks Microsoft's
signature on it before it scans. The **Devices** tab shows *Offline catalog*
as the source of such scans.

The catalog only holds security updates and cumulative updates: no feature
updates, drivers, Defender definitions or other Microsoft products. When
offline scanning goes off, the server and the agents delete the catalog.

Cumulative updates for Windows and .NET are bundles. The catalog doesn't
describe their files, so Windows Update can't take them from the cache
(`CopyToCache` answers 0x80248007). On devices that may not download from
Microsoft (cache only, or always offline) the agent then adds the cached
`.cab` and `.msu` packages of that update itself with
`dism /Online /Add-Package` and asks for a restart when DISM wants one.
Devices with internet still get such updates from Microsoft.

## Debian, Ubuntu and Proxmox VE

The agent runs `apt-get update` and simulates `apt-get dist-upgrade` to find
missing updates, so the list matches what Proxmox recommends (never a plain
`apt upgrade`). A job upgrades exactly the approved packages; apt pulls in new
dependencies. FleetWarden's own packages are left to the agent and server
updaters. A restart is pending when `/run/reboot-required` exists or a newer
kernel than the running one is installed.

**Proxmox VE clusters** are patched one node at a time: the next node of the
same cluster only starts when the previous node's job (including its restart)
is done. Give Proxmox nodes their own group and policy, for example with a
night window and *Restart automatically*, and make sure HA or a migration plan
covers the guests during the restart.

## Permissions

- **Manage patch policies**: administrators.
- **Approve or decline updates**: administrators and technicians.
- **Scan now / Install now** on a device: anyone who may manage devices.
