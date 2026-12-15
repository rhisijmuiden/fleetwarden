# Intune integration: API contract (part 1)

Shared agreement between the backend and the web interface for the optional
Microsoft Intune integration. Module key `intune`. Migration `0057_intune`.

## Module

- New module key `intune` in `internal/modules`. It is **off by default**:
  add `DefaultOff bool` to `modules.Def`; a default-off module is on only when
  the stored `modules` setting has `"intune": true`. Other modules keep their
  current behaviour (on unless stored false).
- Routes `/api/v1/intune/**` and `/api/v1/devices/*/intune` are gated by the
  module (`moduleRules`), answering `404 module_disabled` while off.
- Web: `useModules().on("intune")` hides the nav item, the device-list columns
  and the device tab while off.

## Permissions

- `intune.view` (admin, technician, viewer): read status, devices, mapping.
- `intune.manage` (admin): settings, test, sync now.
- Device-group scope: a user with a limited scope sees in the Intune list (and
  in the counts of GET settings) only rows matched to a FleetWarden device in
  one of their groups. Rows without a FleetWarden device (Intune or Autopilot
  only) belong to no group and are shown to users with full scope only, so for
  a scoped user `intuneOnlyCount` is 0. `GET /api/v1/devices/{id}/intune`
  answers 404 `not_found` for a device out of scope, like the other device routes.
(Part 2 adds `intune.register`, part 3 `intune.actions`.)

## Settings

`GET /api/v1/intune/settings` (intune.view) →
```json
{
  "enabled": false,
  "tenantId": "",
  "clientId": "",
  "authMethod": "secret",          // "secret" | "certificate"
  "clientSecretSet": false,
  "certificateSet": false,
  "certificateThumbprint": "",     // SHA-1 hex of the uploaded cert, for Entra
  "certificateNotAfter": null,     // RFC 3339 or null
  "certificatePem": "",            // public certificate (PEM) or empty, to download the .cer again
  "syncIntervalMinutes": 15,       // 5..1440
  "lastSync": null,                // RFC 3339 or null
  "lastSyncError": "",
  "deviceCount": 0,                // rows in intune_devices
  "matchedCount": 0,               // rows linked to a FleetWarden device
  "intuneOnlyCount": 0,            // rows without a FleetWarden device (filter intune-only)
  "autopilotOnlyCount": 0          // Autopilot records without an Intune managedDevice
}
```

`PUT /api/v1/intune/settings` (intune.manage), body like the GET minus the
read-only fields, plus write-only `clientSecret`, `certificatePem`,
`privateKeyPem` (empty = keep the stored value). Secrets are sealed with
`s.box` like the SSO secret. Validation: tenantId and clientId are GUIDs when
enabled; one credential must be set when enabled. Errors: `400
{"error":"invalid_tenant_id" | "invalid_client_id" | "credential_required" |
"invalid_certificate" | "invalid_interval"}`. Audited `intune.settings`.

`POST /api/v1/intune/settings/generate-certificate` (intune.manage): server
makes a self-signed RSA 2048 certificate valid 2 years, stores the key sealed,
returns `{"certificatePem": "...", "thumbprint": "...", "notAfter": "..."}`
so the admin can upload the .cer to the Entra app registration. The private
key never leaves the server.

`POST /api/v1/intune/test` (intune.manage) → checks a token can be fetched,
then probes each permission with a cheap Graph call (`$top=1`):
```json
{
  "ok": true,
  "error": "",                       // token error in plain words, e.g. "invalid_client"
  "permissions": [
    {"key": "DeviceManagementManagedDevices.Read.All", "granted": true,  "feature": "import"},
    {"key": "DeviceManagementServiceConfig.Read.All",  "granted": true,  "feature": "autopilot-read"},
    {"key": "DeviceManagementServiceConfig.ReadWrite.All", "granted": null, "feature": "autopilot-register"},
    {"key": "DeviceManagementManagedDevices.PrivilegedOperations.All", "granted": null, "feature": "actions"}
  ]
}
```
`granted: null` = cannot be probed without writing; part 1 only probes the two
read permissions (via 200 vs 403 on the list calls).

`POST /api/v1/intune/sync` (intune.manage) → starts a sync now, `202`.
`409 {"error":"sync_running"}` when one runs, `409 {"error":"not_configured"}`.

## Devices

`GET /api/v1/intune/devices?filter=all|matched|intune-only|autopilot-only&q=&limit=&offset=`
(intune.view) →
```json
{
  "devices": [
    {
      "id": 12,                         // intune_devices row id
      "serial": "5CG1234XYZ",
      "intuneId": "guid or empty",      // managedDevice id
      "autopilotId": "guid or empty",   // windowsAutopilotDeviceIdentity id
      "azureAdDeviceId": "guid or empty",
      "deviceName": "PC-01",
      "manufacturer": "HP", "model": "EliteBook 840 G8",
      "osVersion": "10.0.22631.4602",
      "complianceState": "compliant",   // compliant|noncompliant|inGracePeriod|unknown|...
      "managementAgent": "mdm",
      "userPrincipalName": "a@b.nl",
      "lastSyncDateTime": "RFC 3339 or null",
      "enrolledDateTime": "RFC 3339 or null",
      "groupTag": "",
      "enrollmentState": "enrolled",    // Autopilot enrollmentState
      "fleetDeviceId": "uuid or empty"  // matched FleetWarden device (computed live, see Matching)
    }
  ],
  "total": 142                          // rows matching filter and q, before paging
}
```
Paging is optional: `limit` 1..1000 and `offset` (≥ 0). Without `limit` every
row is returned. The web interface asks for 100 rows per page.
Filters: `matched` = fleetDeviceId set; `intune-only` = in Intune/Autopilot but
no FleetWarden agent; `autopilot-only` = Autopilot record without Intune
managedDevice.

`GET /api/v1/devices/{id}/intune` (intune.view) → the same object for the
matched row, or `404 {"error":"not_in_intune"}`.

## Device list

The existing device list items get an optional field, only while the module
is on and a match exists:
```json
"intune": {"enrolled": true, "complianceState": "compliant", "lastSync": "...", "autopilot": true, "groupTag": "Sales"}
```

## Matching

Serial number (case-insensitive, trimmed; ignore empty, "0", "Default
string", "To be filled by O.E.M.", "System Serial Number"), then Entra device
ID when the agent reports one (not yet in part 1). One FleetWarden device per
Intune row; on duplicates the most recently seen FleetWarden device wins.

The link is not stored: it is made live with a join on the serial number at
every read, so a new or renamed agent is linked at once without a sync.
`fleetDeviceId` stays in the responses as the result of that join. Rows with a
placeholder serial number are listed but never linked.

## Sync

Background loop while module on and enabled: every `syncIntervalMinutes`,
page through `GET /deviceManagement/managedDevices?$filter=operatingSystem eq 'Windows'`
(select only needed fields) and `GET /deviceManagement/windowsAutopilotDeviceIdentities`,
following `@odata.nextLink`, honouring `429`/`503` `Retry-After`. Upsert by
serial into `intune_devices`, delete rows no longer in either list. Graph base
URL and login URL are overridable for tests.

---

# Part 2: Autopilot registration

Migration `0058_intune_autopilot`. Base: part 1 (PR #82).

## Settings

`GET/PUT /api/v1/intune/settings` gains `autopilotRegistration: bool`
(default false). While false, every part-2 write route answers
`409 {"error":"autopilot_disabled"}` and auto-registration does nothing.

## Permission

`intune.register` (admin, technician): register, deregister, change group
tag, export CSV, edit group tags per group (group tags: admin only via
`intune.manage`). Scope applies: a restricted user can only act on devices in
scope.

Identifier conflict: the link between a device and an Intune/Autopilot row
rests on the serial number and Entra device ID the agent reports. For a
restricted user, register, export, properties and delete answer
`409 {"error":"identifier_conflict"}` when a FleetWarden device outside the
user's scope reports the same serial number (`intune_serial_key`) or Entra
device ID as a device acted on (register, export) or as the Autopilot row
(properties, delete). Users with full scope are never refused. The refusal is
audited (`success: false`, `error: identifier_conflict`).

## Agent

- Windows 10/11 agent reads the hardware hash as SYSTEM from WMI
  `root\cimv2\mdm\dmmap`, class `MDM_DevDetail_Ext01`
  (`InstanceID='Ext' AND ParentID='./DevDetail'`), property
  `DeviceHardwareData` (base64 string), plus the Windows product ID
  (`Win32_OperatingSystem.SerialNumber`) and the Entra device ID
  (`dsregcmd /status` → `DeviceId`, or registry
  `HKLM\SYSTEM\CurrentControlSet\Control\CloudDomainJoin\JoinInfo\*` thumbprint
  subkey; empty when not joined).
- Only while the module `intune` is on (`a.moduleOn("intune")`), at most
  once per 24 h, or when the server asks (job kind `autopilot.request`).
- `POST /api/v1/devices/{id}/intune/autopilot-hash` (intune.register) asks the
  agent to read the hash now → `202`; `409 {"error":"device_offline" |
  "not_windows" | "autopilot_disabled"}`; `429 {"error":"too_soon"}` when the
  device was asked less than a minute ago (by this route or by a register
  that skipped it as `no_hash`, which asks the agent at most once a minute
  per device too; a request to an offline agent does not count). Audited
  `intune.autopilot.collect`.
  The web UI shows "requested"; the hash arrives with the next inventory.
- Sent in the inventory as `autopilot: {hash, productId, entraDeviceId,
  collectedAt, error}`; `error` in plain words (e.g. "not available on a
  virtual machine", "MDM bridge unavailable").

## Device

`GET /api/v1/devices/{id}/intune` gains, also when the device is not in
Intune (then answer 200 with `inIntune: false` instead of 404):
```json
{"inIntune": false, "hashPresent": true, "hashCollectedAt": "...", "hashError": "",
 "entraDeviceId": "", "lastImport": { ...import object or null... }}
```
The hash itself is never returned by any JSON API.

The Intune device object (list and device) also gains `assignedUser`: the
user assigned in Autopilot (UPN), empty without one. The web UI prefills the
user field of "change group tag" with it.

## Register

`POST /api/v1/intune/autopilot/register` (intune.register)
```json
{"deviceIds": ["uuid"], "groupTag": "Sales", "assignedUser": "a@b.nl"}
```
→ `202 {"imports": [import, ...], "skipped": [{"deviceId": "...", "reason": "no_hash|already_registered|not_windows|out_of_scope"}]}`.
Max 500 devices per call (`400 too_many`). `409 identifier_conflict` for a
restricted user when a device to be imported clashes (see Permission); nothing
is imported then. `groupTag` ≤ 128 chars, no
control characters (`400 invalid_group_tag`); `assignedUser` empty or a UPN
(`400 invalid_assigned_user`). `createdBy` is the username, or `auto` for
auto-registration by a group rule.

Import object:
```json
{"id": 3, "deviceId": "uuid", "serial": "...", "groupTag": "Sales", "assignedUser": "",
 "status": "pending|complete|error", "error": "", "errorCode": "ZtdDeviceAssignedToOtherTenant",
 "createdBy": "admin", "createdAt": "...", "updatedAt": "..."}
```
`GET /api/v1/intune/autopilot/imports?deviceId=&status=&limit=&offset=` (intune.view) → `{"imports": [...], "total": n}`.

Server posts to `importedWindowsAutopilotDeviceIdentities`, then polls each
pending import every minute until `deviceImportStatus` is `complete` or
`error` (give up after 24 h → error `timeout`), then triggers a sync. Graph
error codes are shown in plain words (EN + NL in the web UI by `errorCode`).
Besides Graph's `Ztd…` codes, `errorCode` can be `timeout`, `forbidden`
(write permission missing), `bad_hash` (hash rejected) or `import_gone` (the
import no longer exists at Microsoft).

## Change and remove

- `POST /api/v1/intune/autopilot/{autopilotId}/properties` `{"groupTag": "...", "assignedUser": "..."}` → `updateDeviceProperties`; 204.
  A field left out is kept; an empty string clears it. Audited
  `intune.autopilot.properties`.
- `DELETE /api/v1/intune/autopilot/{autopilotId}` → 204. Audited
  `intune.autopilot.delete`.
- Both answer `502 {"error": "graph_error" | "graph_forbidden", "message": "..."}`
  when Graph refuses; `graph_forbidden` = the write permission is missing.
  When Graph cannot be reached (network, DNS, TLS) the message is the generic
  "could not reach Microsoft Graph"; the detail is only logged on the server.
  Same `400` validation errors as register. `409 identifier_conflict` for a
  restricted user (see Permission).

## CSV export

`POST /api/v1/intune/autopilot/export` `{"deviceIds": [...], "groupTag": ""}` →
`text/csv` attachment in Microsoft's format:
`Device Serial Number,Windows Product ID,Hardware Hash,Group Tag,Assigned User`.
Audited (who exported how many). Only devices with a hash. Max 10,000
devices per call (`400 too_many`). `409 identifier_conflict` for a restricted
user when a requested device in scope clashes (see Permission).

## Group tags per FleetWarden group

`GET /api/v1/intune/autopilot/group-rules` (intune.view) /
`PUT` (intune.manage):
```json
{"rules": [{"groupId": 4, "groupTag": "Sales", "autoRegister": true}]}
```
`400 invalid_group` for an unknown, duplicate or out-of-scope group, `400
invalid_group_tag` as above.

Auto-register: when a device in such a group has a hash and is not in
Autopilot and has no import yet (pending, complete or error: a failed import
is not retried automatically; register it by hand after fixing the cause),
the server registers it with that group tag (checked every sync). A device is
in exactly one FleetWarden group.

## Matching

Part 1 matched on serial. Part 2 adds: a row also matches a device whose
`entraDeviceId` equals the row's `azureAdDeviceId`, when the serial gives no
match.

---

# Part 3: Enrollment, Intune actions and policy ownership

Migration `0060_intune_enroll`. Base: parts 1 and 2. Merge `origin/test`
first: osdeploy (profile migration, PR #80) and endpoint-management policies
(#81) changed recently.

## Settings

`GET/PUT /api/v1/intune/settings` gains:
```json
"enrollment": false,          // feature switch for the enroll routes
"actions": false,             // feature switch for Intune remote actions
"ownership": {                // per policy area: "report" (default) | "fleetwarden" | "intune"
  "windowsUpdate": "report", "bitlocker": "report", "defender": "report",
  "firewall": "report", "configurations": "report", "browsers": "report"
}
```
Feature off → `409 {"error":"enrollment_disabled" | "actions_disabled"}`.

## Permission

`intune.actions` (admin only): Intune remote actions, enrollment and the
"reset for Autopilot" action. Scope and the part-2 identifier-conflict guard
apply.

## Enrollment methods

`POST /api/v1/intune/enroll` (intune.actions)
```json
{"deviceIds": ["uuid"], "method": "mdm" | "autopilot-reset" | "reinstall"}
```
→ `202 {"jobs": [job...], "skipped": [{"deviceId","reason"}]}`; max 100 devices.
Reasons: `not_windows`, `already_enrolled`, `not_entra_joined` (mdm),
`not_in_autopilot` (autopilot-reset, reinstall), `offline`, `out_of_scope`,
`identifier_conflict`.

1. **mdm** (device is Entra joined, not MDM-enrolled): the agent sets the
   MDM auto-enrollment policy (`HKLM\SOFTWARE\Policies\Microsoft\Windows\CurrentVersion\MDM`
   `AutoEnrollMDM=1`, `UseAADCredentialType=1`) and starts
   `%SystemRoot%\System32\deviceenroller.exe /c /AutoEnrollMDM` the way the
   Group Policy does (scheduled task in the context Windows needs; verify on
   learn.microsoft.com). Needs a signed-in user with an Intune licence; the
   agent reports progress from the Enrollments registry
   (`HKLM\SOFTWARE\Microsoft\Enrollments\*` with `ProviderID = MS DM Server`)
   and the `DeviceManagement-Enterprise-Diagnostics-Provider/Admin` event log.
2. **autopilot-reset** (registered in Autopilot, not in Intune): the agent
   starts a Windows reset through the MDM WMI bridge
   (`MDM_RemoteWipe.doWipeMethod`, keep nothing). The device boots into OOBE
   and Autopilot takes over. The FleetWarden agent is removed by the reset.
   Destructive: the request must carry `"confirm": "<hostname>"` for a single
   device or `"confirm": "<count> devices"` for bulk, else `400 confirm_required`.
3. **reinstall** (registered in Autopilot): queues an OS deployment for the
   device with the new osdeploy profile option `autopilotHandover: true`:
   unattend does not skip OOBE and creates no local account; the FleetWarden
   agent is still installed in the specialize pass, so the agent survives and
   OOBE runs Autopilot. Uses the existing osdeploy queue API internally;
   `409 osdeploy_off` when that module is off.

Job object:
```json
{"id": 1, "deviceId": "uuid", "method": "mdm", "status": "queued|running|enrolled|error",
 "step": "policy-set|enrolling|enrolled|wiping|reinstalling", "error": "", "createdBy": "admin",
 "createdAt": "...", "updatedAt": "..."}
```
`GET /api/v1/intune/enroll/jobs?deviceId=&status=&limit=&offset=` (intune.view)
→ `{"jobs": [...], "total": n}`. A job becomes `enrolled` when the device
appears in Intune at a sync (match), or the agent reports MDM enrollment.
Timeout 24 h → `error: timeout`.

## Agent reports

Inventory gains `mdm: {enrolled: bool, provider: "MS DM Server", upn: "", enrolledAt: "",
policyAreas: ["windowsUpdate", "bitlocker", ...]}` — the areas where MDM
policies are present (PolicyManager `current\device\<Area>` providers).
The device tab shows it; the device list `intune` field gains `mdmEnrolled`.

## Intune remote actions

`POST /api/v1/devices/{id}/intune/actions` (intune.actions, `actions` on)
```json
{"action": "sync" | "reboot" | "autopilotReset" | "retire" | "wipe", "confirm": "<hostname>"}
```
`confirm` required for `autopilotReset`, `retire`, `wipe`. Calls Graph on the
matched managedDevice (`syncDevice`, `rebootNow`, `wipe` with
`keepEnrollmentData:true, keepUserData:false` for Autopilot reset — verify on
learn.microsoft.com, `retire`, `wipe`). `404 not_in_intune`; `502` like part 2.
Audited with the action and the result.

## Policy ownership

Agent config gains `intuneOwned: ["bitlocker", ...]` = the areas set to
`intune`, sent only to devices that report `mdm.enrolled`. The agent pauses
enforcing those areas (keeps reporting). Areas set to `fleetwarden` are
enforced as today. `report` (default) changes nothing in enforcement; the
server shows a conflict when FleetWarden enforces an area for which the
device also reports MDM policies.

`GET /api/v1/intune/conflicts?limit=&offset=` (intune.view) →
`{"conflicts": [{"deviceId","hostname","area","owner":"report"}], "total": n}`
(scope applies). The device tab lists the conflicts of the device.

## Part 3 as built (deviations from the text above)

1. **Skip reason `job_running`**: a device that already has a queued or
   running enrollment job is skipped with `job_running`.
2. **Reinstall profile**: `POST /intune/enroll` takes an optional
   `"profileId": n` (reinstall only): an OS deployment profile with
   `autopilotHandover: true` in the caller's scope. Without it the server uses
   the only such profile; none or more than one → `400 profile_required`; a
   profile without hand-over or out of scope → `400 invalid_profile`.
3. **`already_enrolled`** applies to every method (not only mdm); `offline`
   applies to mdm and autopilot-reset only (a reinstall needs no agent).
4. **Settings**: an unknown area or owner in `ownership` → `400 invalid_ownership`;
   a malformed body → `400 bad_request`.
5. **Remote actions** answer `204 No Content`.
6. **Conflicts** are shown for every area not set to `intune`, so `owner` is
   `"report"` or `"fleetwarden"`. Each conflict has `deviceId` and `hostname`.
   `GET /intune/conflicts` also takes `?deviceId=`.
7. **Extra fields**: `mdm.reportedAt` (when the agent last reported MDM
   state); enrollment jobs carry `hostname`; `GET /devices/{id}/intune` gains
   `mdm` (null without a report) and `conflicts`; the device list sends
   `intune.mdmEnrolled` also for devices without an Intune match (`intune`
   is then present with `enrolled: false`).
8. **`mdm.enforced` is internal**: the agent reports the areas FleetWarden
   enforces on the device (`enforced`); the server uses it to find conflicts
   and does not show it in the API.
9. **Paused configurations**: a configuration in an area Intune owns reports
   the existing state `waiting` with a note ("paused: Microsoft Intune
   manages … on this device"); there is no new `paused` state.
10. **osdeploy profile `autopilotHandover`**: `null` or absent in a profile
    PUT keeps the stored value. It cannot be combined with `joinType: "domain"`
    → `400 invalid_join_type`. With the hand-over the admin-account fields
    are ignored (no local account is created).
11. **Timeouts**: an mdm or autopilot-reset job that has not become
    `enrolled` after 24 h ends as `error` with `errorCode: "timeout"`; a
    reinstall job gets 7 days.
12. **`errorCode` on jobs**: next to the free-text `error` a job carries a
    stable `errorCode` ("" while there is none) that the web UI translates;
    it falls back to `error` for an unknown code.
    - From the agent: `unsupported_platform`, `job_running`, `unknown_method`,
      `not_entra_joined`, `policy_failed`, `start_failed`, `enroll_timeout`,
      `no_user` (no Entra user signed in), `user_scope` (MDM user scope or
      UPN), `enrollment_restricted`, `other_mdm`, `mdm_blocked`,
      `enroll_failed`, `wipe_access_denied`, `wipe_unavailable`, `wipe_failed`.
    - From the server: `offline` (the device went offline before the job
      reached it), `timeout`, `no_serial`, `invalid_hostname`,
      `osd_registration_exists`, `osd_registration_failed` (reinstall).
13. **`code` on configuration and browser-profile status**: the device
    states of configurations (`GET /devices/{id}/configurations`, the
    configuration's device list) and browser profiles carry `code` next to
    `message`: `paused_intune:<area>` (the item is left out because Intune
    owns the area; state `waiting`) or `partly_paused_intune:<area>` (some
    settings of the item are left out); "" otherwise. `<area>` is one of the
    ownership areas. The web UI translates the code and falls back to
    `message`.
14. **`intuneOwned` needs Intune's word, not only the PC's**: the areas
    go only to devices that report `mdm.enrolled` **and** that the sync
    matches to a managed device (an Intune row with a non-empty managed
    device ID, by the device-side matching rule; an Autopilot-only row does
    not count). An enrollment reported by the PC alone can be faked by a
    local administrator (a made-up `Enrollments` key) and pauses nothing.
    `GET /devices/{id}/intune` gains `mdm.inIntune` (bool; false for such a
    device, the web UI shows a warning; false too when `enrolled` is false).
    The server keeps the set in memory, reloads it after every sync (one
    statement over the MDM-enrolled devices) and pushes the agent config to
    online agents that entered or left it while an area is set to `intune`;
    an MDM report of a device not in the set looks it up at once.
15. **Enrollment task cleanup (agent)**: besides removing the task once
    enrolled, the agent removes the task `\FleetWarden\Intune MDM enrollment`
    **and** the policy values `AutoEnrollMDM` / `UseAADCredentialType` when
    an mdm job ends in an error (policy or start failure, 24 h without
    enrollment), and at an inventory when the task exists without a running
    job and is older than 24 h (age = modification time of the task file in
    `%SystemRoot%\System32\Tasks`; unknown age → left alone). Where a real
    Group Policy sets those values, its next refresh writes them again.
