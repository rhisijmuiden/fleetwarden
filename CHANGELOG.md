# Changelog

All notable changes to FleetWarden. Dutch version: [CHANGELOG.nl.md](CHANGELOG.nl.md).
Versions follow [semantic versioning](https://semver.org/); test builds are
published as `X.Y.Z-test.N` before a release.

## Unreleased

### Added
- Appliance installer ISO: Debian 13 with FleetWarden in one installer
  (BIOS and UEFI, no internet needed during the installation). Next to the
  Debian questions it asks the FleetWarden settings in English or Dutch:
  administrator password and e-mail, how the web interface is reached,
  reverse proxy, public address, update channel and optionally SMTP. After
  the first start the console shows only the URL and the username. Built
  and installed in a virtual machine by CI; test builds under the fixed
  `appliance-test` release, see docs/install.md.
- Appliance updates (Administration > Appliance): FleetWarden checks the
  Debian packages of the server it runs on for updates and known CVEs (from
  the Debian security tracker, with CVSS and KEV), and installs all updates
  or only security updates from the web interface, through a new root helper
  (`fleetwarden-os-update`). Optional daily automatic security updates with
  an automatic restart when needed; failed runs are mailed to the
  administrators. See docs/appliance.md.
- Patch rules per policy (patch group): install approved updates of chosen
  kinds (for example definitions and security updates) continuously, also
  outside the window; choose what happens with updates that need a restart
  (wait for the window, install now and restart later, or restart at once);
  a weekly restart for devices that wait for one; a monthly window a number
  of days after Patch Tuesday; and exclusions (title, KB or package, with
  wildcards) that are never approved automatically. Test devices are now
  optional: a policy only waits for them with "Wait for test devices" on.
  Updates > Auto-approval shows per patch group what it approves by itself.
- Update auto-approval with test devices (Updates > Auto-approval): test
  devices (by hand or whole groups) install the automatically approved
  updates first, without the waiting days of the policy; every other device
  follows once enough test devices installed an update without errors and
  the wait time passed. A failed test install holds the update back; an
  update no test device needs follows after a fallback period.
- Catching up on missed maintenance windows: a device that was off during
  its window installs its approved updates once it is online again (on by
  default, within 72 hours).
- A full scan (inventory, installed software, missing updates and drivers,
  security status, BIOS) right after a new device enrolls, as a button on
  the device page and as a bulk command in the device list.
- Tips at the top of every module page and the main pages of the left menu,
  and a "Seeing few updates?" check on the Updates overview.
- Sites and satellite servers: a site is a location with its own subnets
  (one can be the server location). Distribution servers are now satellite
  servers: besides caching software, drivers, Windows Update and agent
  files they are the contact point for the agents at their site and relay
  all agent traffic, remote control included, over one outbound tunnel to
  the management server, with a bandwidth cap on what they download from
  it. Agents pick the closest server from their own addresses (roaming
  laptops switch by themselves) and fall back to the management server
  when a satellite is down. Devices show their site and the server that
  manages them. See docs/distribution.md.
- The agent channel is now end-to-end encrypted between agent and
  management server (X25519 + AES-256-GCM), file transfers included, so a
  satellite or reverse proxy that terminates TLS can't read it. Older
  agents keep working unencrypted; the device page shows which is which.
- Dynamic device groups: besides its one static group a device is a member of
  every dynamic group whose rules it matches (subnet, IP, platform, kind, OS
  name, version and build, host name, domain, OU, manufacturer, model, user,
  agent version; version compare, CIDR lists and regex). Memberships follow
  inventory and address changes, with a preview before saving. Everything
  that targets groups accepts dynamic groups; a dynamic group may carry a
  patch policy with a rule priority. See docs/groups.md.
- Endpoint list: filters on kind, OS name, build and version, subnet, domain
  joined, manufacturer and model with value counts, sorting on every column,
  CSV export (safe for spreadsheets) and bulk actions on up to 5,000 devices
  (refresh inventory, scan for updates, apply configurations, move, and
  assign a policy, profile or software set to the devices' groups).
- Endpoint management for PCs outside a domain: the *Local administrators*
  block is now *Local groups* (Administrators, Remote Desktop Users and the
  other built-in groups by SID, or a custom group that the agent makes), a
  *Remote Desktop* block (on or off by policy, who may sign in, firewall
  limited to chosen addresses and network profiles, NLA, redirection and
  idle limits) and a *Microsoft Defender* block (protection, scheduled scans,
  exclusions, and settings locked against local administrators). New
  starting point *Standalone PC*. See docs/endpoint-management.md.
- Windows Update cache: devices without internet (cache only or always
  offline) now install cumulative Windows and .NET updates found with the
  offline catalog. Windows Update can't stage these bundles from the cache,
  so the agent adds their cached packages with DISM.
- Browsers module: manage Microsoft Edge and Google Chrome with every policy
  of the vendors' Group Policy templates (about 640 Edge and 520 Chrome
  policies, in English and Dutch). Browser profiles per device group with a
  quick setup (start pages, favourites bar with a managed folder, quick links,
  cookies, extensions, search, security), the full template tree with search
  and help text, mandatory or recommended per policy, import of
  edge://policy / chrome://policy exports and JSON export. State per device;
  agents put back changed policies. See docs/browsers.md.
- What the user sees (patch policy): a progress screen while updates install
  (window or full screen with the current update, percentage, phase, time
  left and whether a restart follows; full screen can be locked for feature
  updates, updates that need a restart or every job), short notifications
  when FleetWarden installs or removes software, and a new restart policy
  "Let the user choose, restart by the deadline": the user picks a time up
  to a maximum (default 12 hours), gets a warning 30 minutes before and a
  countdown that stays on screen for the last 5 minutes, and can always
  restart now. All configurable per policy. See docs/patching.md.
- Device management: BIOS settings per device group (per vendor), with which
  devices differ, **Apply settings** per device and optional automatic repair
  (at most once a day per device). BIOS updates now install on locked Dell and
  HP devices with the password FleetWarden keeps. Linux devices are managed
  through /sys/class/firmware-attributes (Dell, Lenovo, HP kernel drivers).
- Offline scan with Microsoft's catalog (Updates > Server cache > Offline
  scan): devices without internet, or all devices when Microsoft can't be
  reached, find missing security updates with wsusscn2.cab, which the server
  keeps up to date and distribution servers copy. See docs/patching.md.
- Software sets (Software > Sets): bundle packages such as "Standard
  workstation", link them to groups, and devices that join get the whole set
  in order, with a completeness view per set. The library shows which packages
  fix open CVEs ("Roll out fix"), and Vulnerabilities > Sources & settings can fix
  program CVEs automatically from a chosen severity or for exploited (KEV)
  CVEs. See docs/software.md and docs/vulnerabilities.md.
- Microsoft 365 Apps (Software > Library > Add package > Microsoft 365 Apps):
  install from Microsoft's Office CDN with the Office Deployment Tool (signature
  checked by the agent), with products (also Visio and Project), apps,
  channel, languages, shared computer activation and removal of MSI Office.
  Updates either by Microsoft on the channel, or controlled by FleetWarden: a
  pinned build or the newest build after a waiting period. Four new templates.
  See docs/software.md.
- OS deployment: Windows Server roles and features from the profile are
  installed through the Windows Server module after the new server's first
  inventory.
- Software templates and package builder (Software > Library > Add package):
  20 built-in tested templates with settable options, own templates with
  import/export, and a step-by-step builder for winget, upload (MSI/EXE/ZIP),
  download URL and script packages with pre/post scripts, success and restart
  codes, detection rules (program, file, registry, MSI code, script; all must
  match), requirements (architecture, Windows build, free disk), dependencies
  and supersedes with "Update devices with an older version". See docs/software.md.
- Server policies: Endpoint Management policies can target all devices,
  only workstations or only servers, and their configurations only reach
  devices of that kind. New building block *Server hardening* (Windows
  Server module; SMB signing, NTLMv2 only, no anonymous access, SSL 3.0 and
  TLS 1.0/1.1 off, Remote Desktop with NLA, Print Spooler off) and the
  starting point *Windows Server baseline*.
- Endpoint management (Management > Endpoint management): build policies with
  a wizard from building blocks: device control (USB storage, phones and
  CD/DVD allowed, read-only, blocked or BitLocker To Go only; mice and
  keyboards are never touched; Windows and Linux), a security baseline
  (Defender, SmartScreen, firewall, LLMNR and SMBv1 off), desktop and taskbar
  (wallpaper, lock, theme, taskbar, search, Widgets, Copilot, desktop icons,
  with a live preview), power, browser, network drives, printers and local
  administrators. Blocks of modules that are off are not offered. A policy
  becomes configurations and a profile that agents enforce and repair; the
  overview shows compliance per policy and device. See
  docs/endpoint-management.md.
- Windows Server module: a Servers page and a Server tab for every Windows
  Server with its roles and features, a pending restart and watched services.
  Install or remove roles and features from the web interface (with
  management tools, optional restart); the agent watches services every
  minute, starts stopped ones again and the new alert rule *Watched service
  down* reports the ones that stay down. See docs/windows-server.md.
- Module bar at the top: a tab per module that is on, with a menu of its
  pages and a start page that explains the process step by step with a link
  to each step. The menu on the left keeps dashboard, devices, groups,
  reports, alerts and administration.
- New default house style **Pulse**: electric blue with a blue-cyan gradient,
  a lime signal colour for live state, an ink-blue menu and one colour per
  module. E-mails, PDF reports and the Windows tray pop-up use it too.
- House style picker under Administration > Branding: Pulse (default) or
  Classic (the original look), switchable without a rebuild. Your own name,
  logo and colours still win. The IJmond360 style is removed; installations
  that used it switch to Pulse.
- The dashboard is now a control panel: fleet health score, key figures with
  icons, "What do you want to do?" tiles that jump into each part of
  FleetWarden, a list of what needs your attention with a button to act on it,
  and the operating system mix.
- Windows Update takeover: new Updates tabs *Devices* (version, build,
  source, conflicts and missing critical/security/other updates per device,
  with per-update approval status) and *Takeover settings* (also update other
  Microsoft products via Microsoft Update, hide Windows Update from users,
  keep devices on one Windows version, report or override WSUS and deferral
  policies). An *Emergency stop* pauses every update install for 1-35 days.
  See docs/patching.md.
- Windows Update server cache: choose under Updates > Server cache whether
  devices download updates from Microsoft or from the FleetWarden server. The
  server fetches approved updates once (ahead of the maintenance window,
  SHA-1 checked, size/age limits, bandwidth limit, retries), distribution
  servers copy them, and the agent hands them to Windows with CopyToCache.
  Optional "only from the cache" for sites with a slow connection.
- Device management (BIOS) for Dell, HP and Lenovo business devices, through
  the vendor's WMI interface: lock (set a BIOS administrator password), change,
  unlock and take over a password set by hand. Password policy per device
  group: not managed, unique per device (optionally changed every N days), one
  shared group password, or open. Passwords are stored encrypted, showing one
  is audited (permission bios.passwords); changes need bios.manage. BIOS
  settings are shown per device. Lenovo cannot set a first password from
  Windows. See docs/device-management.md.
- Modules: switch parts of FleetWarden on or off under Administration >
  Modules (Windows Update, Linux updates, software deployment, remote
  control, manage without takeover, configurations, drivers, security,
  power, assets, self-service, AI assistants). A module that is off
  disappears from the menu and device pages, its API answers 404, background
  work stops and agents ignore its jobs; its data is kept. Profiles
  (*Everything*, *Remote control only*, *Patching and security*). After an
  upgrade everything is on. See docs/modules.md.
- OS deployment (docs/osdeploy.md): install Windows 10/11 and Windows Server
  from a FleetWarden boot medium (ISO or ZIP, also bootable over PXE with
  iPXE/wimboot) that the server builds on Linux from your own Windows ISO.
  Registered machines (MAC, serial or UUID) install unattended; other machines
  get a wizard and wait for approval. Profiles for edition, language, time
  zone, workgroup or domain join (OU), local administrator with a random
  password per machine, product key and drivers. WinPE drivers go into the
  medium, Windows drivers are matched by manufacturer and model. The agent is
  installed during setup with a one-time token and enrolls in the right group.
- Endpoint management: BitLocker block (Security module) encrypts the system
  drive with the TPM and optionally the other internal drives, recovery keys
  reach FleetWarden straight away, and never decrypts. Desktop and taskbar can
  put web and program shortcuts on every user's desktop.
- Two-factor authentication can be required for all local accounts
  (Administration > Authentication, off by default). Accounts without it must
  set it up at their next sign-in and cannot turn it off. While 2FA is off for
  your account, every page shows a prominent recommendation with a
  "Set up now" button; the first sign-in offers it now or later.
- install.sh ends with the URL, username and one-time password as the last
  lines on screen.
- MCP server for AI assistants such as Claude (`/mcp`, off by default):
  37 tools to look up and manage devices, updates, vulnerabilities, security,
  alerts, software and assets. Assistants act as a FleetWarden user (role and
  device groups apply), every call is in the audit log, access levels read /
  act / full (destructive tools need the host name as confirmation). Personal
  tokens and OAuth 2.1 sign-in for claude.ai. Administration > AI assistants
  (MCP); own tokens under Profile. See docs/mcp.md.
- Proxmox LXC container template (Debian 13, `.tar.zst`). Download it under
  CT Templates > Download from URL, create a container and FleetWarden runs:
  the first start creates the SSH keys, database and admin account, and the
  console shows only the URL, username and one-time password. Built and boot
  tested in CI; the test channel has a fixed URL (release `lxc-test`),
  production uses `releases/latest/download/`. See docs/install.md.
- install.sh: `--listen` and `--trusted-proxies` for a reverse proxy on another
  machine, and a check whether it runs on a VM, physical machine or container
  with warnings for too little memory or disk.

### Changed
- Agents follow the server version: after a server update every agent
  updates itself to the same version (in its group's update window, never
  downgraded). Approving agent versions, update rings and the agent release
  channel per group are gone; older agent versions are no longer kept.
- Every device is now scanned for missing updates, also without a patch
  policy, so the update lists and reports cover the whole fleet. Installing
  still needs a policy.
- Pages use the full width of large screens.
- The number of missing updates links to the updates of that device.
- New house style: IJmond360 (purple, pink and aubergine, Inter with Epilogue
  for page titles, the IJmond360 logo). It replaces the blue FleetWarden style in
  the web interface, e-mails, PDF reports and the Windows tray pop-up. The old
  style stays in branding/fleetwarden/. White-label colours set under
  Administration > Branding still override it.

### Security
- Security review of the whole code base (server, agent, web interface,
  Windows installer and tray, installers, CI). Dependencies updated: Go
  1.26.12, golang.org/x/crypto 0.60.0 and the other golang.org/x modules,
  web packages within their ranges; govulncheck and npm audit report nothing.
- Windows: the agent makes `C:\ProgramData\FleetWarden` owned by SYSTEM with
  access for SYSTEM and Administrators only, also when a user created the
  folder before the install. An MSI repair can no longer change the server or
  token. The tray only talks to a pipe owned by SYSTEM or Administrators, and
  remote-control consent is only accepted from the user at the console.
- Enrolling again no longer takes over a device on its machine ID alone (see
  docs/agents.md); an unproven enrollment never disconnects the real agent.
- Sign-in: a correct password no longer resets the failed two-factor
  attempts, two-factor codes have their own limit, and IPv6 addresses count
  per /64 in every rate limit.
- Stored passwords and keys (mail, integrations, backup locations) are only
  reused for the same server and account; changing the host asks for the
  secret again (SFTP keys excepted, they never leave the server).
- Technicians limited to some groups can no longer change licences, fleet-wide
  update decisions or cancel jobs outside their groups; script output is
  hidden from users who may not see script settings; apt arguments are
  limited to safe options.
- Devices can no longer rewrite shared driver catalog entries or report on
  wake-ups they were not asked to relay. MCP sign-in errors show a page
  instead of redirecting, and the consent page shows the full return address.
- Updaters refuse older versions and use HTTPS only; install.sh,
  install-gateway.sh and install-distribution.sh check SHA256SUMS. The LXC
  console no longer shows the admin password. CSV exports also escape
  `-1+...` formulas. Backup locations: key-derivation settings and object
  sizes are bounded.

### Fixed
- Remote terminal: no more flicker from progress bars and other screen
  repaints. The agent sends console output in batches, the viewer draws it
  once per frame, and PowerShell starts with progress bars off (as in
  PowerShell remoting), which also makes `Expand-Archive` much faster.
- Remote terminal: the console no longer flickers. At some window heights the
  terminal resized itself tens of times per second (and Windows redrew the
  whole console each time); it now fits once per frame and tells the agent
  only when the size has settled.
- Approved agent versions did not reach agents on 1.0.0: test builds were
  still numbered 1.0.0-test.N, which sorts below the release 1.0.0, so those
  agents counted as up to date. The version is now 1.1.0, so test builds are
  1.1.0-test.N. The approve card says how many agents a version will update
  and why others stay as they are (a newer version, or another channel).

### Added
- Agent updates by approval: Agent updates lists the 5 latest agent versions;
  approve one and every agent with an older version updates to it, without
  rollout rings. This is now the default; rolling out ring by ring stays
  available as a setting. See docs/agents.md.
- Chat with the signed-on user: a chat panel on the device page and in help
  requests, a chat window in the tray, delivery state, automatic end after an
  hour, and the transcript as a note on the linked service desk ticket.
  Unattended takeover per device group: remote control connects when nobody
  answers the consent prompt. Both are ticket link actions. See
  docs/selfservice.md and docs/remote.md.
- Tickets from the tray: the help form becomes a ticket form with a required
  description, urgency and category. A ticket goes to FleetWarden, the user's
  own Outlook (with the device report attached), the mail server or a service
  desk integration, with a device report (hardware, IP, reboot pending,
  waiting updates, catalog software, security, alerts) and a link that opens
  the device in FleetWarden with remote control, terminal or scan. Ticket
  number and state from the service desk, replies as notes, a preview in the
  settings, and deep links that survive the sign-in. See docs/selfservice.md.
- Integrations (Administration > Integrations): connectors for TOPdesk,
  Freshservice, Jira Service Management, ServiceNow, Zendesk, HaloITSM, Zammad
  and GLPI (ticket with requester lookup, priority mapping, private notes,
  status), and custom API integrations with a method, URL, authentication
  (bearer, Basic, API key, OAuth 2.0 client credentials, HMAC), headers and a
  body template with variables. New alerts and new devices can trigger them;
  test connection, test ticket and a 30-day call log. See docs/integrations.md.
- Distribution servers for branch offices (Admin > Distribution servers): a
  cache that keeps uploaded installers, drivers and firmware and agent
  packages, and serves them to the agents in its networks or device groups.
  The management server still decides per download; agents pin its
  certificate, check every file's SHA-256 and fall back to the management
  server. Installed with a one-time token, optional bandwidth limit, update
  from the web interface. New package `fleetwarden-distribution` and
  `install-distribution.sh`; see docs/distribution.md.

## 1.0.0 (2026-11)

The first production release. Everything below was built and tested on the
test channel in the 0.1 series.

### Platform
- Debian 13 installer, systemd services, updates of the server and agents from
  the web interface with a production and a test channel, automatic rollback.
- Local accounts with argon2id, TOTP, roles (administrator, technician,
  read-only) limited to device groups, emergency administrator; optional
  Microsoft Entra ID sign-in with role mapping.
- Own SMTP server settings (STARTTLS/TLS, mail log with retry), branding and
  full white-label, English and Dutch interface, audit log.
- Backups to FTP, FTPS, SCP (SFTP) and OneDrive, full and incremental,
  encrypted, with restore from the remote location.
- Reverse proxy page with generated configurations and an end-to-end test;
  secure gateway for agents on the internet.

### Endpoints
- Windows agent (MSI with wizard, silent install, tray app) and Linux agent
  (.deb, Debian/Ubuntu/Proxmox VE); Add client wizard with enrollment tokens;
  agent updates in rings with rollback; configurable scan intervals.
- Hardware and software inventory, device groups, asset management (owner,
  location, warranty, software licences).

### Management
- Patch management for Windows Update and apt with policies, approvals,
  maintenance windows and user notifications.
- Driver and firmware repository (Windows Update, Dell, HP, Lenovo, fwupd,
  own packages), only after approval.
- Software deployment from winget and own packages, uninstall, forced browser
  updates with session restore.
- Configuration management: browser policies, registry, scripts, drive and
  printer mappings, Windows settings, profiles per group.
- Remote control in the browser, remote terminal, processes, services, event
  logs and file transfer without taking over the screen.
- Power management: Wake-on-LAN, scheduled restarts and shutdowns.
- Self-service from the tray app: software catalog, updates, help requests.

### Insight
- Security status: BitLocker recovery keys, Defender, firewall, local admins.
- Vulnerabilities (NVD, CISA KEV, Microsoft, Debian) with fix rollout and
  accepted risks.
- Reports with PDF/CSV export and scheduled mails; alerts.

### Hardening for 1.0 (phase 17)
- Security review, see [docs/hardening.md](docs/hardening.md): Go 1.26.10
  (41 standard library vulnerabilities fixed), `GROUP=` on enrollment limited
  to the token creator's groups, a limit on parallel password hashing, a rate
  limit on turning off TOTP, stricter systemd sandboxing, extra security
  headers, and govulncheck and npm audit in CI.
- Load test with 2,000 simulated agents, see [docs/load-test.md](docs/load-test.md):
  fixed agents that could drop their connection when the server sent several
  messages at once, server memory with 2,000 agents down from 3.1 GB to
  0.2 GB, vulnerability pages up to seven times faster, database pool and
  index tuning.
- Documentation complete in English and Dutch.
