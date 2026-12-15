# Microsoft Intune

[Nederlands](intune.nl.md)

The Intune integration is **optional** and **off by default**. When you turn it
on, FleetWarden reads the Windows devices that Microsoft Intune manages and the
Windows Autopilot records of your tenant through Microsoft Graph, and links
each of them to a FleetWarden device with the same serial number. You then see
in one place:

- which devices are in Intune, in Autopilot, in FleetWarden, or in several;
- the Intune compliance state, last Intune check-in, primary user and
  Autopilot group tag, as a column in the device list and a tab on the device;
- devices that are in Intune or Autopilot but have no FleetWarden agent yet.

By default FleetWarden **only reads**: nothing changes in Intune or Autopilot.
Registering Autopilot devices, enrolling devices in Intune and Intune device
actions are separate switches that are off until you turn them on; they need
the extra permissions listed below.

You need: a Global Administrator, Application Administrator or Cloud
Application Administrator role in Entra ID to register the app, and a Global
Administrator or Privileged Role Administrator to grant admin consent.

## 1. Turn the module on

In FleetWarden, open **Administration > Modules** and switch on
**Microsoft Intune**. The **Intune** page appears in the menu. Only
administrators can change its settings; technicians and read-only users can
view it. A user limited to some device groups sees only the Intune devices
that are linked to a FleetWarden device in those groups; devices that exist
only in Intune or Autopilot are shown to users with access to all groups.

## 2. Register the application in Entra

Use a separate app registration for Intune; do not reuse the one for sign-in.

1. Go to <https://entra.microsoft.com> > **Applications > App registrations > New registration**.
2. Name: `FleetWarden Intune`.
3. Supported account types: **Accounts in this organizational directory only (Single tenant)**.
4. Redirect URI: leave empty (the app signs in as itself, not as a user).
5. Click **Register**.
6. On the overview page, copy the **Application (client) ID** and the
   **Directory (tenant) ID**.

## 3. Grant the permissions

1. **API permissions > Add a permission > Microsoft Graph > Application permissions**.
2. Add:

   | Permission | Needed for |
   | --- | --- |
   | `DeviceManagementManagedDevices.Read.All` | Reading the Intune managed devices (required). |
   | `DeviceManagementServiceConfig.Read.All` | Reading the Windows Autopilot records (recommended). |

3. Click **Grant admin consent for <your organization>** and confirm. The status
   column must show a green check for both permissions.
4. You can remove the default delegated permission `User.Read`; it is not used.

Only if you want to register devices in Autopilot from FleetWarden (see
[Autopilot registration](#autopilot-registration)), also add
`DeviceManagementServiceConfig.ReadWrite.All`. The test in FleetWarden shows it
as "not checked": it cannot be checked without writing. Only if you want to
run Intune device actions from FleetWarden (see [Intune actions](#intune-actions)),
add `DeviceManagementManagedDevices.PrivilegedOperations.All`.

Without `DeviceManagementServiceConfig.Read.All` the sync still imports the
Intune devices and shows a warning; Autopilot records are then left out.

## 4. Choose a credential: certificate or client secret

A **certificate** is recommended: the private key never leaves the FleetWarden
server and cannot be copied from a screen or a password manager.

### Option A (recommended): certificate made by FleetWarden

1. In FleetWarden, open the **Intune** page settings, pick **Certificate** and
   click **Generate certificate**. FleetWarden makes a certificate valid for
   two years and keeps the private key encrypted on the server. Download the
   certificate (`.cer`).
2. In Entra: **Certificates & secrets > Certificates > Upload certificate**,
   choose the downloaded file, description `FleetWarden`, **Add**.
3. Check that the **Thumbprint** in Entra is the same as the one FleetWarden shows.

You can also upload your own certificate and RSA private key (PEM) in
FleetWarden instead of generating one. Put a reminder in your calendar to renew
the certificate before the expiry date FleetWarden shows.

### Option B: client secret

1. **Certificates & secrets > Client secrets > New client secret**.
2. Description `FleetWarden Intune`, expiry e.g. 24 months. Put a reminder in
   your calendar to renew it before it expires.
3. Copy the **Value** right away (not the Secret ID); it is shown only once.

FleetWarden stores the secret and the private key encrypted and never shows
them again; the settings only say whether one is set.

## 5. Configure FleetWarden

1. On the **Intune** page settings, fill in the tenant ID and client ID, and
   either the client secret or the certificate from step 4.
2. Pick how often to sync: every 5 minutes up to once a day (default 15 minutes).
3. Click **Test connection**. FleetWarden fetches a token and checks each read
   permission with a small Graph request. A permission marked as missing usually
   means the admin consent from step 3 is missing.
4. Turn on **Enable** and click **Save**. The first sync starts within a minute;
   **Sync now** starts one right away.

## How devices are linked

- Intune devices and Autopilot records with the same serial number become one
  row. Only Windows devices are read from Intune.
- A row is linked to the FleetWarden device with the same serial number
  (case and spaces do not matter). Placeholder serial numbers such as
  `Default string`, `To be filled by O.E.M.`, `System Serial Number` and `0`
  never link (typical for virtual machines and home-built PCs).
- If several FleetWarden devices have the same serial number, the one seen most
  recently wins.
- When no FleetWarden device has the serial number, the row is linked to the
  device whose Entra device ID (reported by the agent while the module is on)
  equals the Entra device ID in Intune.
- Devices removed from Intune and Autopilot disappear from the list at the next
  sync. Nothing is removed from FleetWarden.

## Autopilot registration

FleetWarden can register Windows 10/11 devices in Windows Autopilot with the
hardware hash its agent reads, without running a script on each device.

1. Add the application permission `DeviceManagementServiceConfig.ReadWrite.All`
   and grant admin consent again (see step 3).
2. Turn on **Autopilot registration** in the Intune settings. While it is off,
   nothing can be registered, changed, removed or exported, and automatic
   registration does nothing.
3. While the Intune module is on, the agent reads the hardware hash, the
   Windows product ID and the Entra device ID once a day (as SYSTEM, from the
   MDM WMI bridge) and sends them with the inventory. The device page shows
   whether a hash is present, or why not (for example "not available on a
   virtual machine" or "MDM bridge unavailable"). You can ask the agent for a
   new reading from the device page, at most once a minute per device.
4. Select devices and choose **Register in Autopilot**, with an optional group
   tag (at most 128 characters) and assigned user (UPN). At most 500 devices
   per request. Devices without a hash, that are not Windows, that are already
   in Autopilot or have a pending registration, or that are outside your
   device groups are skipped with the reason.
5. FleetWarden sends the hash to Microsoft and checks the import every minute.
   Once Microsoft reports *complete* or *error* the temporary import record is
   deleted (as Microsoft advises) and the Intune list is synchronised. An
   import that is not finished after 24 hours ends with the error `timeout`.
   Common errors are shown in plain words, for example
   `ZtdDeviceAssignedToOtherTenant`: the device is registered by another
   organization, which (or the seller) must release it first.

For a registered device you can change the group tag and the assigned user, or
remove it from Autopilot. A field you leave out stays as it is; an empty value
clears it. Microsoft does not remove a device from Autopilot while it is still
enrolled in Intune; remove it from Intune first.

**Group tag per device group.** Under the Autopilot group rules an
administrator sets a group tag per FleetWarden device group and can turn on
*automatic registration*. After each sync, Windows devices of such a group that
have a hash, are not in Autopilot and have never been imported before are
registered with that tag. A device whose import failed is not tried again
automatically; register it by hand once the cause is solved.

> **Warning:** do not turn on automatic registration for a device group whose
> devices are enrolled with a *self-deploying* or *pre-provisioning* (white
> glove) Autopilot profile. Every device that signs in to that group with the
> FleetWarden agent is then registered in Autopilot automatically, with no
> person checking it first. Use automatic registration only for groups whose
> enrolment you control, and register other devices by hand.

**Limited scope and agent-reported identifiers.** An Intune or Autopilot row
is linked to a FleetWarden device by the serial number and Entra device ID
that the agent reports. For a user limited to some device groups FleetWarden
therefore refuses to register, export, change or remove a device or Autopilot
identity when a device outside those groups reports the same serial number or
Entra device ID (`identifier_conflict`): a device in scope must not be able to
claim another group's device. Users with access to all device groups are not
affected; ask one of them to check the duplicate.

**CSV export.** For a manual upload in the Intune portal (Devices > Windows >
Enrollment > Devices > Import), export the selected devices to a CSV file in
Microsoft's format (`Device Serial Number, Windows Product ID, Hardware Hash,
Group Tag, Assigned User`). Only devices with a hash are included.

**Privacy and rights.** The hardware hash identifies the hardware. It is never
shown in the web interface, the API, the logs or the audit log; it leaves the
server only in the import to Microsoft and in the CSV export. Registering,
changing, removing and exporting need the permission `intune.register`
(administrators and technicians) and are limited to the user's device groups;
the group rules need `intune.manage` (administrators). Everything is recorded
in the audit log (`intune.autopilot.register`, `.properties`, `.delete`,
`.export` with the number of devices, `.rules`, `.collect`).

## Enrolling devices in Intune

Under **Intune > Settings**, switch on **Enrollment**. Then select devices and
choose **Enroll in Intune** with one of three methods. Only administrators can
do this (permission `intune.actions`), only for devices in their device groups.
At most 100 devices per request.

| Method | For | What happens |
| --- | --- | --- |
| **MDM enrollment** | A Windows PC joined to Microsoft Entra ID, not yet in Intune | The agent sets the automatic MDM enrollment policy (`HKLM\SOFTWARE\Policies\Microsoft\Windows\CurrentVersion\MDM`, `AutoEnrollMDM=1`, `UseAADCredentialType=1`: user credential), as the Group Policy *Enable automatic MDM enrollment using default Microsoft Entra credentials* does, and creates a scheduled task `FleetWarden\Intune MDM enrollment` that runs `deviceenroller.exe /c /AutoEnrollMDM` as SYSTEM every five minutes. Enrollment needs a **signed-in user with an Intune licence** and MDM user scope in Entra. The agent follows the Enrollments registry and event 76 in the log *DeviceManagement-Enterprise-Diagnostics-Provider/Admin* and removes the task once the PC is enrolled. When the job ends in an error (or after 24 hours), and when the agent finds the task older than 24 hours without a job following it (for example after an agent restart), it removes the task **and** the two policy values. |
| **Autopilot reset** | A PC registered in Autopilot but not in Intune | The agent resets Windows through the MDM WMI bridge (`MDM_RemoteWipe.doWipeMethod`, nothing is kept). The PC starts in OOBE and Autopilot takes over. **The reset removes all data and the FleetWarden agent.** Confirm with the host name of the device, or with "*n* devices" (*n* = the number of devices you selected). |
| **Reinstall** | A PC registered in Autopilot | FleetWarden registers an OS deployment for the PC with a profile that has **Hand over to Windows Autopilot** on. That unattend keeps OOBE and makes no local account; the agent is still installed during setup, so it stays and Autopilot runs in OOBE. The PC must then boot the FleetWarden boot media or network boot as usual. Needs the module OS deployment. |

A device is skipped with a reason: `not_windows`, `already_enrolled` (already in
Intune or reports MDM enrollment), `not_entra_joined`, `not_in_autopilot`,
`offline` (the agent must be online for MDM enrollment and Autopilot reset),
`out_of_scope`, `identifier_conflict`, `job_running`.

Each enrollment is a job (queued, running, enrolled, error) with its step. A job
is **enrolled** when the device appears in Intune at the next sync or the agent
reports the MDM enrollment; after 24 hours without that it ends with error
`timeout`. Everything is recorded in the audit log (`intune.enroll`,
`intune.enroll.result`).

## Intune actions

Under **Intune > Settings**, switch on **Intune actions**. On a device that is in
Intune, administrators can then run:

| Action | Graph call |
| --- | --- |
| Sync | `syncDevice` |
| Restart | `rebootNow` |
| Autopilot reset | `wipe` with `keepEnrollmentData: true`, `keepUserData: false` (removes apps, settings and user data, keeps the Entra and Intune enrollment) |
| Retire | `retire` (removes company data and Intune management) |
| Wipe | `wipe` with nothing kept (factory reset) |

Autopilot reset, retire and wipe must be confirmed with the exact host name.
The actions need `DeviceManagementManagedDevices.PrivilegedOperations.All`;
without it FleetWarden answers "graph_forbidden". Every action, also a refused
one, is in the audit log (`intune.action`).

## Who manages what

When a PC is in Intune and in FleetWarden, both can enforce the same settings.
Under **Intune > Settings > Who manages what** you choose per area:
**Windows Update**, **BitLocker**, **Defender**, **Firewall**, **Configurations**
(all other configuration types: registry, scripts, drives, printers, power,
local groups, desktop, device control) and **Browser policies**.

| Choice | Effect |
| --- | --- |
| **Report** (default) | FleetWarden enforces as before. When it enforces an area for which the PC also has MDM policies, the area shows as a **conflict** (Intune page and device tab). |
| **FleetWarden** | FleetWarden enforces as before. |
| **Intune** | On PCs that report an MDM enrollment **and** that Intune lists as a managed device (see below), the agent **pauses** that area: it no longer sets or removes those settings (what it set stays until Intune changes it) and keeps reporting. Paused configurations show as *waiting* with "paused: Microsoft Intune manages …". For Windows Update the agent hands Windows Update back to Windows, as without a patch policy, and installs no updates; scans go on. |

The agent reports the MDM state with its inventory (only while the module is
on): enrolled or not, the provider, the user, and the areas with MDM policies
(the subkeys of `HKLM\SOFTWARE\Microsoft\PolicyManager\current\device` and the
MDM firewall store). Changing an area takes effect on online agents at once.

An MDM enrollment the PC reports is not enough to pause an area: a local
administrator could fake one in the registry to have the agent stop enforcing
Defender, the firewall or BitLocker. The agent pauses areas only on a PC that
the Intune sync also matches to a **managed device** (an Intune row with a
managed device ID, linked as under *How devices are linked*; an Autopilot
identity alone does not count). A PC that reports MDM but is not in Intune
keeps being enforced as with **FleetWarden**, and its device tab shows a
warning: *reports an MDM enrollment, but Intune does not list it as a managed
device* (API: `mdm.inIntune: false`). After each sync FleetWarden checks the
MDM-enrolled PCs again and sends the new setting to online agents whose state
changed, so a freshly enrolled PC is paused after the first sync that finds it.

## Turning it off

Switch off **Microsoft Intune** under **Administration > Modules**: the sync
stops and the Intune page, column and device tab disappear. The settings and
the imported list are kept, so switching it on again brings everything back.
To remove access completely, delete the app registration in Entra.

## Troubleshooting

| Message | Cause |
| --- | --- |
| `invalid_client` / AADSTS7000215 | Wrong or expired client secret, or you copied the Secret ID instead of the Value. |
| `invalid_client` / AADSTS700027 | The certificate in Entra does not match the one in FleetWarden; upload the certificate again and compare the thumbprints. |
| AADSTS700016 | The client ID is wrong or the app is in another tenant. |
| AADSTS90002 | The tenant ID is wrong. |
| A permission shows as missing | Admin consent was not granted, or the permission was added as *Delegated* instead of *Application*. Changes can take a few minutes to take effect. |
| Devices are not linked | The serial number in Intune differs from the one the FleetWarden agent reports, or it is a placeholder. Compare both on the Intune page. |
| Registration fails with `forbidden` | `DeviceManagementServiceConfig.ReadWrite.All` is missing or has no admin consent. |
| No hardware hash: "MDM bridge unavailable" | The Windows edition or version does not offer the MDM WMI bridge (for example Windows Home or Windows Server). |
| No hardware hash: "the agent must run as SYSTEM" | The agent runs as a normal user (for example started by hand); run it as the service. |
| `identifier_conflict` | A device outside your device groups reports the same serial number or Entra device ID. A user with access to all groups can act on it. |
| `too_soon` | The agent was asked for its hash less than a minute ago; wait a minute. |
| MDM enrollment stays "enrolling" with "Auto MDM Enroll: Failed" | No user with an Intune licence has signed in, the MDM user scope in Entra does not include the user, or MDM enrollment is blocked by policy (0x80180026). The task tries every five minutes for a day. |
| Autopilot reset: "MDM bridge unavailable" | The Windows edition has no remote reset (Windows Home). |
| Action fails with `graph_forbidden` | `DeviceManagementManagedDevices.PrivilegedOperations.All` is missing or has no admin consent. |
| `confirm_required` | The confirmation text must be the exact host name, or "*n* devices" for several devices. |

Changes to the settings and every manual sync are recorded in the audit log
(`intune.settings`, `intune.sync`).
