# Profile migration: contract between server, agent and web interface

Part of the OS deployment module (`osdeploy`). Agent protocol: `internal/agentproto/migration.go`.
Database: `internal/db/migrations/0055_osd_migrations.sql`.

## Flow

1. A technician picks an online Windows device in **OS deployment > Profile migration > New**. The web interface
   lists the user profiles on it (`GET .../devices/{id}/profiles`, the agent answers live) with the main user
   preselected, picks an OS deployment profile and host name (default: the device's current name), and sets the
   options.
2. `POST /api/v1/osdeploy/migrations` creates the migration and a registration for the machine (serial, SMBIOS UUID
   and MAC from the device's inventory; `once` = true). An existing registration that matches the machine is reused
   and its profile/host name updated. The server sends `migration.capture` to the agent (now, or when it connects).
3. The agent copies the profile (volume shadow copy, so files of a signed-in user are consistent) and streams it to
   the server. States: `capture_queued` → `capturing` → `captured` (or `capture_failed`).
4. The technician boots the machine from a FleetWarden medium. A deployment for a registration with an open
   migration that is not `captured` gets state `pending` with message "waiting for the profile backup" and is not
   approved; approving it by hand answers 409 `migration_pending`. When the capture completes, the server approves
   waiting deployments of that registration itself (when the medium trusts registrations, as for any registered
   machine). Canceling the migration lets the technician approve without it.
5. When the new Windows' agent enrolls (`osdEnrolled`), the migration of that deployment gets the new device as
   target and state `restore_queued`; the server sends `migration.restore` (now, and again on every connect while the
   state is `restore_queued`, `restore_waiting` or `restoring`).
6. The agent restores when it can: the account resolves (domain/Entra joined, or a local account it may create) and
   the profile is not loaded. Waiting reasons are reported. States: `restore_waiting` / `restoring` → `restored`
   (or `restore_failed`).
7. Data is removed 7 days after `restored`, 30 days after `captured` when nothing restored it, at cancel or delete
   (`purged_at` set; state `expired` when time ran out before a restore).

A capture can also be restored to another device by hand ("Restore to device"), for a replaced laptop.

## Restore rules (agent)

- Hive files (`NTUSER.DAT*`, `AppData/Local/Microsoft/Windows/UsrClass.dat*`) only when the target account has the
  same SID (domain and Entra accounts; a recreated local account gets a new SID, so only files and AppData return).
- No profile yet: create it with `CreateProfile` (userenv), then fill it. A profile that exists (the user signed in
  first) is filled while the user is signed out; existing files are overwritten.
- Paths are checked (relative, no `..`, no reparse points followed); owner set to the user afterwards (an own walk that does not follow links; not `icacls /T`, which goes into junctions). Every file
  and folder the restore creates, deletes or changes is opened without following a link and must be at its path
  under the profile folder's final path (`GetFinalPathNameByHandle`), so a junction swapped in while the restore runs
  cannot redirect it.
- Local account missing and `recreateLocalAccount`: create it with the one-time password, "must change at next
  sign-in", member of Users (and Administrators when `wasAdmin` and `restoreAdmin`). Group memberships only for an
  account the migration made (its description); a local account of that name that already exists keeps its groups.
  Groups and built-in accounts (RID below 1000) are refused.

## Web API (all under the `osdeploy` module)

Permissions: list/get = `osdeploy` view (same as deployments list); create/capture/restore/cancel/delete =
`osdeploy.deploy`; password = `security.keys` (like the deployment admin password).

```
GET    /api/v1/osdeploy/devices/{id}/profiles      -> {profiles: MigrationProfile[]}   502 agent_offline / 504 agent_timeout
GET    /api/v1/osdeploy/migrations                 -> {migrations: Migration[]}         (newest first, 500 max)
GET    /api/v1/osdeploy/migrations/{id}            -> Migration
POST   /api/v1/osdeploy/migrations                 <- {deviceId, userSid?, profileId, hostname, groupId?, options}
                                                   -> 201 Migration
       400 invalid_device (not Windows / not found), invalid_profile, invalid_hostname, invalid_options
       409 migration_open (the device already has an open migration), registration_conflict
POST   /api/v1/osdeploy/migrations/{id}/capture    -> Migration  (again, from capture_failed or canceled; same source)
POST   /api/v1/osdeploy/migrations/{id}/restore    <- {deviceId?}  (default: current target) -> Migration
       409 not_captured (no data), 400 invalid_device
POST   /api/v1/osdeploy/migrations/{id}/cancel     -> Migration  (stops agents, removes data)
DELETE /api/v1/osdeploy/migrations/{id}            -> 204 (removes data and row; not while capturing/restoring: 409 busy)
GET    /api/v1/osdeploy/migrations/{id}/password   -> {userName, password}   404 when none
```

Migration (JSON):

```
{ id, sourceDeviceId, sourceHostname, targetDeviceId, targetHostname, registrationId, deploymentId,
  hostname, serial, userSid, userName, accountType, wasAdmin, options: MigrationOptions,
  state, message, size, bytesDone, files, filesDone, skipped: {cloud: n, ...}, hasPassword,
  createdBy, createdAt, updatedAt, capturedAt, restoredAt, expiresAt, purgedAt }
```

The deployment JSON (`GET /api/v1/osdeploy/deployments/{id}` and the list) gains `migrationId` and `migrationState`
when a migration belongs to it.

Audit actions: `osdeploy.migration.create`, `.capture`, `.restore`, `.cancel`, `.delete`, `.password`,
`.captured`, `.restored`, `.failed`.

## Server behaviour on the data path (addition, server)

- `POST .../data?offset=N`: 204 when stored. `offset=0` while the server already holds data starts the stream over
  (the server drops what it had). The last chunk sent again (offset+length = what the server holds) answers 204
  without storing it twice. Any other offset answers 409 with header `X-FW-Offset: <bytes the server holds>`.
  413 past the size limit, 507 when the server disk is (nearly) full (retry), 409 when the migration is not
  `capture_queued`/`capturing` (any more), 404 for a migration of another device, 401 for a bad signature.
- `GET .../data?offset=N`: 200 with the chunk, 400 for an offset that is not a multiple of TransferChunk or past
  the end, 409 when the migration is not in a restore state, 410 when the data was removed.
- On connect the server sends `migration.capture` again while the state is `capture_queued` or `capturing`, and
  `migration.restore` while it is `restore_queued`, `restore_waiting` or `restoring`.
- While `restore_waiting`, `message` holds the agent's reason code (`user_logged_on`, `account_unknown`,
  `account_missing`, `setup_in_progress`).
- Create without `groupId`: the registration gets the source device's group. The registration is found by serial
  number (MAC address only when the device has no usable serial; the inventory has no SMBIOS UUID).
- Chunk files (`<offset hex>.chunk`, AES-256-GCM) live in `DataDir/osdeploy/migrations/<id>/` with `hash.json` (the
  running SHA-256 state at the end and before the last chunk) and a checkpoint `hash-<offset hex>.json` about every
  GiB. Without a usable `hash.json` the server hashes the chunks again from the last checkpoint. A GET whose offset is
  the start of a stored chunk of the right length reads only that file. Housekeeping also removes data folders of
  migrations that are deleted or whose data was purged.
- Create stores the registration and the migration in one transaction. "Capture again" makes a used-up one-time
  registration usable again; when the registration was deleted it links the registration that now matches the
  machine (serial, else MAC), if there is one without an open migration.

## Stream details (agent)

- The zstd stream may consist of several frames (the agent compresses 4 MiB blocks in parallel); readers treat it as
  one stream. Size and SHA-256 are of the posted bytes, as before.
- An empty file entry with PAX record `FW.drop` takes back the entry just before it with the same name: the file got
  shorter (or failed) while it was read, so its content was padded with zeros. The restore removes that file again and
  counts it as locked. Without a shadow copy, files are opened deny-write, so this only happens on read errors.
- Capture reads with `SeBackupPrivilege`, restore writes with `SeRestorePrivilege`, both on a thread of their own
  (impersonation token); the rest of the agent keeps its token. OneDrive folders and files (cloud-filter reparse
  points) are walked; cloud-only files count as `cloud`; junctions and symbolic links are never followed. A restore
  that starts again leaves files with the same size and time as they are.
- The main profile excludes the local administrator of an OS deployment by its account description
  (`agentproto.OSDAdminComment`, set by unattend.xml), and `fwadmin` by name.
