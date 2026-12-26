# Endherd

**Self-hosted, agent-based endpoint management for Windows and Linux.**

[Nederlands](README.nl.md)

> **New name:** FleetWarden is now called **Endherd** ("Herd your endpoints"). The
> repository, packages, install paths and screenshots still use `fleetwarden`
> until the rename is done.

Endherd is a free, source-available alternative to tools such as Action1
and ManageEngine Endpoint Central. It runs entirely on your own Debian 13
server and manages Windows workstations, Windows servers, Debian machines and
Proxmox VE nodes through a lightweight agent.

**Website:** [rhisijmuiden.github.io/fleetwarden](https://rhisijmuiden.github.io/fleetwarden/), an overview with screenshots, status and roadmap.

<p align="center"><img src="site/assets/img/hero-en.webp" alt="Endherd dashboard in the upcoming Pulse theme" width="900"></p>

> **Status:** version **1.0.0** is on the production channel since 9 November 2026,
> tested with 2,000 simulated agents ([load test](docs/load-test.md),
> [security review](docs/hardening.md)). New work lands on the **test channel**
> first as `1.1.0-test.N` builds; see [CHANGELOG.md](CHANGELOG.md).

## Features

- **Inventory**: hardware, software, disks, logged-on users, warranty and
  owner; device groups and role-based access limited to groups
- **Patch management**: Windows Update and Debian/Proxmox (apt) with policies,
  approvals, maintenance windows and user notifications with deferral
- **Drivers and firmware** from Windows Update, Dell, HP and Lenovo and fwupd,
  through your own approved repository
- **Software deployment** from winget and your own MSI/EXE/DEB packages,
  uninstalls and forced browser updates
- **Configuration management**: browser policies, drive and printer mappings,
  registry, firewall, power and other Windows settings, scripts
- **Remote control** in the browser, a remote terminal, and management
  without taking over (processes, services, event logs, files)
- **Security status** (BitLocker keys, Defender, firewall, local admins) and
  **vulnerabilities** (CVEs from NVD, CISA KEV, Microsoft and Debian) with a
  fix rollout
- **Power management**: Wake-on-LAN, scheduled restarts and shutdowns
- **Self-service** from the tray app: software catalog, updates, help requests
- **Reports, alerts and asset management** (licences, warranty)
- **Secure gateway** for agents on the internet, **Entra ID** sign-in,
  **backups** (FTP, FTPS, SCP, OneDrive; full and incremental) with restore
- Server and agent **updates from the UI** with a production and a test channel
- English and Dutch user interface, fully white-label (logo, colours)

### Latest changes (test channel)

- AI assistants through the built-in MCP server (tokens, OAuth for claude.ai, audit log)
- One-line installer for Debian 13, a Proxmox LXC template and an appliance installer ISO (Debian 13 with FleetWarden, settings asked during the installation)
- Agents follow the server version automatically
- Chat with the signed-on user and unattended takeover
- Tickets from the tray app and service desk integrations
- Sites with subnets and satellite servers for branch offices (relay, cache, roaming)
- Direct WebRTC path for remote desktop sessions

### Screenshots

| | | |
|---|---|---|
| <img src="site/assets/img/terminal.webp" alt="Remote terminal" width="400"> | <img src="site/assets/img/manage.webp" alt="Manage without taking over" width="400"> | <img src="site/assets/img/vulnerabilities.webp" alt="Vulnerabilities (CVEs)" width="400"> |
| Remote terminal | Manage without taking over | Vulnerabilities (CVEs) |
| <img src="site/assets/img/drivers.webp" alt="Drivers and firmware" width="400"> | <img src="site/assets/img/power.webp" alt="Power schedules" width="400"> | <img src="site/assets/img/assets.webp" alt="Asset management" width="400"> |
| Drivers and firmware | Power schedules | Asset management |
| <img src="site/assets/img/integrations.webp" alt="Service desk integrations" width="400"> | <img src="site/assets/img/mcp.webp" alt="AI assistants (MCP)" width="400"> | <img src="site/assets/img/agent-updates.webp" alt="Agents follow the server version" width="400"> |
| Service desk integrations | AI assistants (MCP) | Agents follow the server version |

## Roadmap

Being built now or designed. Each part becomes a module that you can switch on
or off.

| Status | What |
|---|---|
| In progress | **Modular Endherd**: switch each part on or off; menus, agent jobs and workers follow |
| In progress | **Security**: second security review, optional two-factor sign-in that an admin can require |
| In progress | **Browser management**: policies, extensions and settings for Edge and Chrome |
| In progress | **Device management**: BIOS passwords per group (none, unique, shared) on Dell, HP and Lenovo, lock/open, BIOS settings and flashing |
| In progress | **Endpoint Management policies**: wizards that turn goals such as BitLocker or hardening into policies |
| In progress | **OS deployment**: Windows and Windows Server from a WinPE ISO with profiles and approval |
| Designed | **Windows Update takeover** from WSUS/Intune, pause per group, server cache per site |
| Designed | **Software templates and Microsoft 365** Apps through the Office Deployment Tool |
| Designed | **macOS**: signed agent first, built-in MDM later |
| Designed | **Windows Server**: roles and features, watched services, server policies, maintenance windows |
| In progress | **Pulse**: a fresh default theme (the screenshot above); IJmond360 stays available |


## Requirements

- Debian 13 (amd64) with 4 vCPU and 8 GB RAM for up to 1,000 endpoints (see
  [sizing](docs/load-test.md#sizing))
- A reverse proxy with TLS (Zoraxy, nginx, Caddy, Traefik, ...)
- Agents: Windows 10/11 and Windows Server 2016 or newer; Debian,
  Ubuntu and Proxmox VE

## Installation

On a clean Debian 13 (amd64) virtual machine or physical server:

```sh
curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/fleetwarden/main/installer/install.sh | sudo bash
```

Add `-s -- --channel test` to install the latest test build. On Proxmox you can
also download the ready-made LXC container template under **CT Templates >
Download from URL**. Both are described in [docs/install.md](docs/install.md). Then put the server
behind your reverse proxy, see [docs/reverse-proxy.md](docs/reverse-proxy.md).

The installer prints a one-time password for the `admin` account; you choose
your own password at the first sign-in. Lost it? Run
`sudo fleetwarden-server reset-admin`.

## Documentation

Every page also exists in Dutch (`.nl.md`).

- Installation (appliance ISO, install.sh and Proxmox LXC template): [docs/install.md](docs/install.md)
- Modules (switch parts of FleetWarden on or off): [docs/modules.md](docs/modules.md)
- Reverse proxy: [docs/reverse-proxy.md](docs/reverse-proxy.md)
- Security and hardening checklist: [docs/hardening.md](docs/hardening.md)
- Optional Microsoft Entra ID sign-in: [docs/entra-sso.md](docs/entra-sso.md)
- Updates and channels: [docs/updates.md](docs/updates.md)
- Appliance (OS updates and CVEs of the server itself): [docs/appliance.md](docs/appliance.md)
- Backup and restore: [docs/backup.md](docs/backup.md)
- Agents, Add client and enrollment: [docs/agents.md](docs/agents.md)
- Device groups (static and dynamic), endpoint list filters and bulk actions: [docs/groups.md](docs/groups.md)
- Patch management: [docs/patching.md](docs/patching.md)
- Drivers and firmware (own repository): [docs/drivers.md](docs/drivers.md)
- Configurations (policies, mappings, Windows settings, scripts): [docs/configurations.md](docs/configurations.md)
- Browsers (Edge and Chrome policies): [docs/browsers.md](docs/browsers.md)
- Security status and BitLocker recovery keys: [docs/security.md](docs/security.md)
- Device management (BIOS passwords): [docs/device-management.md](docs/device-management.md)
- Vulnerabilities (CVEs): [docs/vulnerabilities.md](docs/vulnerabilities.md)
- Software deployment: [docs/software.md](docs/software.md)
- Self-service from the tray app: [docs/selfservice.md](docs/selfservice.md)
- Remote control and terminal: [docs/remote.md](docs/remote.md)
- Power management (Wake-on-LAN, scheduled restarts and shutdowns): [docs/power.md](docs/power.md)
- Management without taking over (processes, services, event logs, files): [docs/manage.md](docs/manage.md)
- Reports and scheduled report mails: [docs/reports.md](docs/reports.md)
- Alerts: [docs/alerts.md](docs/alerts.md)
- Asset management (owner, location, warranty, software licences): [docs/assets.md](docs/assets.md)
- Secure gateway in the DMZ for agents outside the network: [docs/gateway.md](docs/gateway.md)
- Integrations with service desks (TOPdesk, Freshservice, Jira Service Management, ServiceNow, Zendesk, HaloITSM, Zammad, GLPI) and custom APIs: [docs/integrations.md](docs/integrations.md)
- AI assistants such as Claude through the built-in MCP server: [docs/mcp.md](docs/mcp.md)
- Sites and satellite servers in branch offices (contact point and cache for installers, drivers and agent updates): [docs/distribution.md](docs/distribution.md)
- Load test and sizing: [docs/load-test.md](docs/load-test.md)
- What changed: [CHANGELOG.md](CHANGELOG.md)

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md) for the branch model (`test` and `main`),
CI and local development.

## License

Endherd is licensed under the **GNU AGPL v3.0 with the Commons Clause**.
You may use, modify and self-host it for free, including inside your company.
Changes must stay open under the same terms. You may **not** sell Endherd
or offer a paid product or service whose value derives substantially from it.
See [LICENSE](LICENSE). Because of the Commons Clause this is a
*source-available* license, not an OSI-approved open source license.

Contributions require agreeing to the [CLA](CLA.md).
