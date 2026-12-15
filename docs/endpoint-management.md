# Endpoint management

Dutch version: [endpoint-management.nl.md](endpoint-management.nl.md).

Endpoint management builds **policies** with a wizard. A policy answers a few
questions per building block (device control, a standard workstation, a
security baseline, ...) and FleetWarden turns the answers into ordinary
[configurations](configurations.md) plus one configuration profile that
belong to the policy. Agents apply them like every other configuration: they
check them every 30 minutes, put back what was changed and report the state.

Menu: **Management > Endpoint management**. Viewing needs `devices.view`,
making and changing policies `config.manage` (administrators).

## The wizard

1. **Start**: Windows or Linux, the type of device (*All devices*,
   *Workstations* or *Servers*) and a starting point: *Device control*,
   *Standard workstation*, *Security baseline*, *Standalone PC* (no domain:
   security baseline, Defender, local groups and Remote Desktop), *Windows
   Server baseline* or *Start from scratch*.
2. **Building blocks**: what the policy manages. A block whose module is
   switched off cannot be chosen (for example the security baseline needs the
   Security module).
3. One page per block. *Next* checks the page with the server first.
4. **Name and groups**: the device groups the policy applies to.
5. **Review**: a summary and the configurations FleetWarden will make.

Editing a policy opens the same wizard. The platform cannot change.

A policy for *Workstations* or *Servers* only reaches devices of that kind in
its groups (the kind the agent reports: Windows Server is a server, Windows
10 and 11 are workstations). Its configurations carry the kind too, so a
server policy on a mixed group leaves the workstations alone. Some blocks,
such as server hardening, are only offered for server policies.

## Building blocks

| Block | Module | Platforms | Makes |
| --- | --- | --- | --- |
| Device control | Endpoint management | Windows, Linux | `devicecontrol` |
| Security baseline | Security | Windows | `registry` |
| Microsoft Defender | Security | Windows | `registry` |
| BitLocker | Security | Windows | `bitlocker` |
| Server hardening (servers only) | Windows Server | Windows | `registry` |
| Desktop and taskbar | Endpoint management | Windows | `desktop`, `workstation` |
| Power | Endpoint management | Windows | `power` |
| Browser | Browser management | Windows, Linux | `browser` |
| Network drives | Endpoint management | Windows | `drives` |
| Printers | Endpoint management | Windows | `printers` |
| Local groups | Endpoint management | Windows | `admins` |
| Remote Desktop | Endpoint management | Windows | `registry`, `firewall`, `admins` |

### Device control

Per device type: allowed, read-only, blocked, or (USB storage on Windows)
**BitLocker only**. Only storage classes are touched: mice, keyboards,
headsets, webcams and docks always keep working.

Windows:

- USB sticks, external disks and card readers: the *Removable Storage Access*
  policies (`HKLM\SOFTWARE\Policies\Microsoft\Windows\RemovableStorageDevices`,
  class `{53f5630d-...}`). *Blocked* also sets the start type of the
  `USBSTOR` and `UASPStor` drivers to 4 (disabled), so the block holds even
  when that policy does not apply; when the policy goes away the start type
  goes back to 3, it is never deleted.
- *BitLocker only*: "Deny write access to removable drives not protected by
  BitLocker" (`RDVDenyWriteAccess`). Users can read every stick and encrypt a
  stick themselves from Explorer.
- Phones and cameras (MTP/PTP, both WPD classes) and CD/DVD.
- Optional: block programs on removable storage (`Deny_Execute`) and turn off
  AutoPlay (`NoDriveTypeAutoRun = 255`, `NoAutorun = 1`).

A device that is already plugged in keeps working until it is unplugged or the
PC restarts.

Linux: *Blocked* writes `/etc/modprobe.d/fleetwarden-devicecontrol.conf`
(`usb_storage`, `uas`, and `sr_mod` for CD/DVD) and unloads the modules when
they are not in use. *Read-only* USB storage is a udev rule
(`/etc/udev/rules.d/80-fleetwarden-devicecontrol.rules`) that sets new USB
block devices read-only before the desktop mounts them. Phones cannot be
limited on Linux.

### Security baseline

Windows policies that users cannot turn off: Defender real-time protection,
blocking potentially unwanted apps, cloud protection, SmartScreen, the
firewall on every profile, LLMNR off and SMBv1 sharing off (after a restart).

### BitLocker

Encrypts the system drive with the TPM (users notice nothing at start-up) and,
optionally, the other internal drives, which unlock automatically once Windows
has started. Choose XTS-AES 256 (default) or 128, and whether to encrypt only
the used space (much faster; fine on new PCs). The agent also sets the
encryption method policies (`EncryptionMethodWithXtsOs`/`Fdv`).

Every drive gets a recovery password; the agent sends a security report right
after a change, so the key is in FleetWarden (Security) within a minute. A
drive Windows already encrypted without protectors ("waiting for activation")
gets the TPM and a recovery password and is switched on. A PC without a ready
TPM reports an error on the configuration. Other drives follow once the system
drive is encrypted.

FleetWarden never decrypts: removing the block only stops enforcing it.

### Desktop and taskbar

Wallpaper and screen lock (policies), and the look of the desktop for every
user: light or dark theme, taskbar left or centred, the search box, Task view,
Widgets, Copilot, file extensions and the desktop icons (This PC, Recycle Bin,
the user's files, Network, Control Panel). Theme, taskbar and icons are user
preferences: the agent puts them back when a user changes them. Taskbar
changes show at the next sign-in. *Turn off Copilot* also sets
`RemoveMicrosoftCopilotApp`, which removes the app where Windows allows it.

Desktop shortcuts go on the public desktop (every user): an `.url` file for a
web address, an `.lnk` for a program (full path, `%ProgramFiles%\...` works,
with optional arguments and icon). The agent marks its shortcuts and only
removes its own when they leave the policy; a changed shortcut is put back.

### Local groups

Accounts in the local Administrators group and in other local groups:
Remote Desktop Users, Users, Remote Management Users, Backup Operators,
Network Configuration Operators, Event Log Readers, Performance Log/Monitor
Users, Distributed COM Users and Hyper-V Administrators. Built-in groups are
found by their fixed SID, so they work on every Windows language. *Other
local group* takes a name; the agent makes that group when it does not
exist (description "Managed by FleetWarden") and never removes it.

A member is `DOMAIN\name`, a local account, `AzureAD\user@domain` or a SID.
Members FleetWarden added are removed when they leave the policy; members
someone else added stay. A member someone removes is put back.

### Remote Desktop

Turns Remote Desktop on or off with the same policy as group policy
(`fDenyTSConnections`), so it also works on PCs that are not in a domain.
Windows Home has no Remote Desktop host.

- **Who may sign in**: the accounts go into the local Remote Desktop Users
  group. Administrators always may.
- **Allowed from**: the agent opens TCP and UDP 3389 with two rules in the
  FleetWarden firewall group, only from these addresses (`LocalSubnet`, a
  VPN subnet, ...) and only on the chosen network profiles. Empty means
  every address: never open Remote Desktop to the internet. The built-in
  *Remote Desktop* firewall rules of Windows (which allow every address once
  someone turned Remote Desktop on by hand) are switched off, so only these
  rules decide.
- **Network Level Authentication** over TLS with high encryption (default
  on), no drive or clipboard redirection, and a limit for idle sessions.

*Off* writes `fDenyTSConnections` = 1 and keeps it there.

### Microsoft Defender

Defender Antivirus settings as policies (`SOFTWARE\Policies\Microsoft\Windows
Defender`). Windows Security shows them as managed by your organisation and
users cannot change them. Empty fields are left alone.

- **Protection**: real-time protection, behaviour monitoring, scanning of
  downloads and scripts, potentially unwanted apps (block or audit), cloud
  protection level, network protection (block or audit).
- **Scheduled scan**: day (or every day / never), quick or full, time, an
  extra daily quick scan, CPU limit, update security intelligence first,
  catch up a missed scan, scan archives, USB drives and mailbox files, also
  scan when the PC is in use, update interval and no random delay.
- **Exclusions**: folders (`C:\...` or `%ProgramData%\...`, no network
  paths), extensions and processes, at most 50 of each. Every exclusion is a
  hole in the protection.
- **Lock**: ignore settings and exclusions that local administrators make
  (`DisableLocalAdminMerge`), hide *Virus & threat protection* in Windows
  Security, no Defender notifications.

Tamper Protection cannot be set by policy on PCs outside Intune or Defender
for Endpoint. With Tamper Protection on, Windows ignores policies that turn
protection off; FleetWarden only turns protection on, so that does not get in
the way.

### Server hardening

Protocol settings from Microsoft's security baselines for Windows Server,
written as registry values that the agent keeps in place:

- **Require SMB signing** (server and client): `RequireSecuritySignature`.
  Very old NAS devices may no longer connect.
- **Only NTLMv2**: `LmCompatibilityLevel` 5 and no LM hashes.
- **No anonymous access**: `RestrictAnonymous`, `RestrictAnonymousSAM`,
  `RestrictNullSessAccess`.
- **Turn off SSL 3.0, TLS 1.0 and 1.1** (SCHANNEL, server and client).
  Takes effect after a restart.
- **Remote Desktop only with NLA**, over TLS with high encryption.
- **Turn off Print Spooler** (start type disabled) for servers that do not
  share printers, such as domain controllers. Takes effect after a restart.

Try a hardening policy on one test server first.

## Configurations of a policy

The configurations of a policy are named `<policy> · <block>` and sit in a
profile with the policy's name and groups. They and that profile can only be
changed through the policy (the API answers `409 managed_by_policy`), cannot
be added to other profiles, and go away with the policy. When a block stays,
its configuration keeps its history and only gets a new revision when its
settings change.

When two policies set the same thing for a device, the policy with the lower
priority number applies first and the later one wins, as with
configurations.

## API

| Method | Path | |
| --- | --- | --- |
| GET | `/api/v1/endpoint/policies` | policies, the steps with `available` per module, access levels |
| POST | `/api/v1/endpoint/policies` | create: `name`, `platform`, `deviceKind` (`""`, `workstation`, `server`), `template`, `answers` (step -> answers), `groupIds`, `enabled`, `priority` |
| POST | `/api/v1/endpoint/preview` | the configurations a policy would make, without saving |
| GET | `/api/v1/endpoint/policies/{id}` | a policy with the state per device |
| PUT | `/api/v1/endpoint/policies/{id}` | change |
| DELETE | `/api/v1/endpoint/policies/{id}` | delete with its configurations and profile |
| POST | `/api/v1/endpoint/policies/{id}/apply` | apply now on the online devices |

Errors about one step carry the step in `detail`, for example
`{"error": "invalid_wallpaper", "detail": "workstation"}`. A block that is
not for the policy's type of device gives `step_wrong_kind`.

## Adding a building block (developers)

Register a step in `internal/epm` (key, English label, module, platforms,
optional device kinds, order and a `Compile` function that returns configurations of existing
types) and add the same key to `web/src/pages/endpoint/steps.tsx` with its
icon, defaults, form and summary, plus texts under `endpoint.steps.<key>` in
both languages.
