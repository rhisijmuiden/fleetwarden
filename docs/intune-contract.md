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
