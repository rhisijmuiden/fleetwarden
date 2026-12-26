# Appliance updates: API contract

Developer contract for **Admin > Appliance**: the FleetWarden server keeps the
Debian system it runs on (the "appliance") up to date and shows which known
CVEs affect its own packages. This is about the server's OS, not about managed
endpoints.

## Pieces

| Piece | Runs as | What |
|---|---|---|
| `fleetwarden-server` | `fleetwarden` | reads dpkg status + helper state, matches CVEs, writes request files, schedules automatic security updates |
| `/usr/lib/fleetwarden/fleetwarden-os-update` | root | started by `fleetwarden-os-update.path` when `/var/lib/fleetwarden/os-update/request.json` appears; runs apt |
| `/var/lib/fleetwarden-os-update/` (root, 0755) | | `status.json` (progress), `state.json` (last check result), `history.json` (last 20 runs), `logs/<id>.log` |

No database migration. Settings live in the settings table under key `appliance`.

## Request file (server -> helper)

`/var/lib/fleetwarden/os-update/request.json`, written atomically (tmp + rename), 0640:

```json
{ "id": "20261226T120000Z-ab12", "action": "check|upgrade|reboot", "mode": "all|security", "requestedBy": "admin", "requestedAt": "RFC3339" }
```

- `action` and `mode` are the only inputs that change behaviour; the helper validates them against the fixed lists and ignores every other field. `id` must match `^[0-9A-Za-z-]{1,40}$`.
- `mode` only applies to `upgrade`. `security` installs only upgrades whose candidate comes from the Debian security archive (`Debian-Security` in the `apt-get -s` origin).
- The helper deletes the request file when it starts.

## Helper behaviour

- `check`: `apt-get update`, then `apt-get -s -o Debug::NoLocking=1 dist-upgrade`; parse `Inst <pkg> [<old>] (<new> <origins> [<arch>])` lines; write `state.json`.
- `upgrade`: `check` first, then
  - `all`: `apt-get -y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold upgrade --with-new-pkgs` (never removes packages),
  - `security`: `apt-get -y ... install --only-upgrade <security pkgs>`;
  - `DEBIAN_FRONTEND=noninteractive`, `NEEDRESTART_MODE=a`, waits up to 10 min for the dpkg lock (`-o DPkg::Lock::Timeout=600`);
  - afterwards runs `check` again (without `apt-get update`) so `state.json` is fresh. The server is a static Go binary and needs no restart; PostgreSQL restarts itself through its maintainer scripts, so the server must tolerate a short database outage.
- `reboot`: refused (state `failed`, message `container`) inside a container (`systemd-detect-virt -c` succeeds); otherwise writes status `rebooting` and runs `systemctl reboot`.
- Never touches `fleetwarden-server` itself (that package is not in an apt repository; the release updater owns it).
- Output of apt goes to `logs/<id>.log` (keep the 20 newest).

## status.json (helper -> server)

```json
{ "id": "...", "action": "check|upgrade|reboot", "mode": "all|security", "state": "checking|upgrading|rebooting|completed|failed",
  "message": "", "requestedBy": "admin", "startedAt": "RFC3339", "updatedAt": "RFC3339", "upgraded": 12 }
```

`upgraded` counts the packages an upgrade run upgraded or newly installed (installed versions from `dpkg-query` before and after the apt run, so also right after a partial failure and independent of the output language).

Running = state in `checking|upgrading|rebooting` and `updatedAt` younger than 150 min (longer than the 2 h service timeout).
The helper cannot report the end of a reboot, so the server shows a `rebooting`
status as `completed` once the system booted after `updatedAt` (from `/proc/uptime`).
An invalid request still gets a status (state `failed`, message `invalid request`
or `invalid mode`); when its `id` is invalid the helper makes up its own.

## state.json (helper -> server)

```json
{ "checkedAt": "RFC3339", "release": "trixie", "virtualization": "lxc|kvm|none|...", "container": true,
  "rebootRequired": false, "rebootPackages": ["linux-image-amd64"],
  "upgradable": [ { "package": "openssl", "installed": "3.5.1-1", "candidate": "3.5.1-1+deb13u1", "origin": "Debian-Security:13/stable-security", "security": true } ],
  "error": "" }
```

## Settings (key `appliance`)

```json
{ "autoSecurity": false, "autoTime": "03:30", "autoReboot": false, "lastAutoRun": "RFC3339" }
```

`autoTime` is `HH:MM` server local time. When `autoSecurity` is on, the server writes an `upgrade`/`security` request (`requestedBy: "system"`) once a day at `autoTime` (if nothing runs; it keeps trying for 60 minutes, after that the day is skipped). `autoReboot` then also requests a reboot after a successful run when `rebootRequired` (never in a container). The daily CVE-source sync already refreshes the Debian tracker data.
The stored setting also holds `lastReported` and `autoRunId` (server bookkeeping, not part of the API).
Every finished run except a successful check is audited once as `appliance.result` (system); a failed upgrade is mailed to the administrators (`appliance_failed`).

## REST API

All under `/api/v1`, permission `system.update` (administrators). Every write is audited (`appliance.check`, `appliance.upgrade`, `appliance.reboot`, `appliance.settings`).

### `GET /appliance`

```json
{
  "supported": true,                       // false when not Debian or helper not installed (unsupportedReason set)
  "unsupportedReason": "",                 // not_debian | helper_missing
  "os": { "name": "Debian GNU/Linux 13 (trixie)", "release": "trixie", "kernel": "6.12.48+deb13-amd64", "virtualization": "lxc", "container": true },
  "packages": 412,                          // installed packages from dpkg status
  "state": { ...state.json... } | null,
  "status": { ...status.json... },
  "running": false,
  "pending": false,                         // request.json present
  "settings": { ...settings... },
  "summary": { "upgradable": 14, "security": 5, "cves": 37, "cvesFixable": 21, "critical": 2, "high": 9, "kev": 1 },
  "cveSourceSyncedAt": "RFC3339" | null,    // Debian tracker data age; null = never synced (CVE list empty)
  "history": [ { ...status.json... } ]      // newest first, max 20
}
```

The dpkg parse and CVE matching behind `packages`, `summary`, `cveSourceSyncedAt` and `/appliance/cves` are cached in the server: computed again when the dpkg status file (size, mtime), the upgrade candidates in `state.json`, the release or the sync time of any vuln source changes, and at the latest after 5 minutes. Status, state, history and settings are read on every call.

### `GET /appliance/cves?fixable=1&q=openssl`

```json
{ "items": [ { "cve": "CVE-2025-1234", "package": "openssl", "sourcePackage": "openssl", "installed": "3.5.1-1",
               "fixedVersion": "3.5.1-1+deb13u1", "fixAvailable": true, "urgency": "high", "severity": "critical|high|medium|low|unknown",
               "cvss": 9.8, "kev": false, "summary": "..." } ], "total": 37 }
```

Sorted: KEV first, then CVSS desc. `severity` from NVD CVSS when known, else from Debian urgency (`unknown` when neither). Rejected CVEs are left out. `installed` is the installed source version (what the tracker's `fixedVersion` is compared with); `package` is the binary of the same name as the source, else the first binary. `total` counts the matches before the 1000 cap. Max 1000 items.

### `GET /appliance/logs/{id}`

`text/plain`, the apt log of one run (id validated, max 2 MiB tail). 400 `invalid_id`, 404 `not_found`.

### `POST /appliance/check` -> 202 + `GET /appliance` body

### `POST /appliance/upgrade` `{ "mode": "all|security" }` -> 202 + view; 400 `invalid_mode`

### `POST /appliance/reboot` -> 202 + view; 409 `container` in a container

### `PUT /appliance/settings` `{ autoSecurity, autoTime, autoReboot }` -> 200 + view; 400 `invalid_time`

Errors: 409 `appliance_busy` when a run is pending or running; 409 `not_supported` when unsupported.
