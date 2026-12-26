# Appliance: updates of the server itself

**Administration > Appliance** keeps the Debian system that FleetWarden runs on
up to date and shows which known CVEs affect its own packages. It is about the
server's operating system, not about managed devices. Dutch version:
[appliance.nl.md](appliance.nl.md).

The page works on Debian (12 or 13) with the `fleetwarden-server` package,
which installs the helper. Elsewhere it shows why it is not available.

## What you see

- **Updates**: the packages apt can upgrade, with the ones from the Debian
  security archive marked. **Check now** refreshes the package lists
  (`apt-get update`).
- **CVEs**: known vulnerabilities of the installed packages, from the Debian
  security tracker, with CVSS and "known exploited" (CISA KEV) when the NVD
  and KEV sources are on (**Vulnerabilities > Sources & settings**). "Fix
  available" means an upgrade on offer fixes it. The tracker data is
  refreshed with the daily CVE sync; the page shows how old it is.
- **Restart required**: after a kernel or core library update.
- **History**: the last 20 runs with their apt log.

## Installing updates

- **Install all updates** installs every upgrade, including new dependencies.
  It never removes packages.
- **Security updates only** installs only upgrades from the Debian security
  archive.
- **Restart** reboots the server (not available in a container: restart the
  container from its host).

FleetWarden itself keeps running during the update. When PostgreSQL is
upgraded it restarts, and the web interface may be unavailable for a few
seconds. The `fleetwarden-server` package is never touched here; it is
updated under **Administration > Settings > Updates** (see
[updates.md](updates.md)).

## Automatic security updates

Turn on **Automatic security updates** and choose a time (server time). Once a
day at that time, if nothing else is running, FleetWarden installs the
security updates. With **Restart automatically** on it also reboots the
server afterwards when an update needs it (never in a container). A run that
fails is mailed to the administrators.

## How it works

The web server runs as the unprivileged `fleetwarden` user. It writes a request
to `/var/lib/fleetwarden/os-update/request.json`; `fleetwarden-os-update.path`
then starts `fleetwarden-os-update.service` (root), which runs apt. The request
only selects one of a fixed set of actions (check, upgrade all or security,
restart). Progress, the last check, the history and the logs are in
`/var/lib/fleetwarden-os-update/`, and in `journalctl -u fleetwarden-os-update`.

Only administrators (permission `system.update`) can use the page; every action
is in the audit log.
