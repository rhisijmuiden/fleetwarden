# Satellite servers (branch offices)

A satellite server (formerly called a distribution server) does two things
for a branch office:

1. **Cache.** Every approved installer,
driver or firmware file and agent update crosses the (slow) link to the
management server **once**; the agents in that office then download it from
the satellite server on the local network.
2. **Contact point.** The agents at its site connect to the satellite server
   instead of the management server. It keeps one outbound tunnel open to the
   management server and relays their traffic through it (the agent
   connection, remote control and terminal sessions, inventory, downloads it
   does not cache). The management server never connects to the office
   itself. See [Sites and relaying](#sites-and-relaying).

```
management server ◀══ one tunnel ══ satellite server (branch) ◀──LAN── agents
                  ──once per file──▶
```

The rest of this page still says "distribution server" where the cache is
meant; it is the same machine and the same package
(`fleetwarden-distribution`).

- The distribution server **connects out** to the management server, at the
  same address the agents use (through your reverse proxy or a secure
  gateway). Nothing has to reach it from the internet.
- It keeps every uploaded installer, the drivers and firmware in the
  repository and the agent packages. Files that are no longer offered are
  removed.
- **Who gets what is still decided by the management server.** For every
  download the distribution server forwards the agent's signed request to the
  management server and only serves the file it names; an agent without an
  open job for a file gets nothing, exactly as without a distribution server.
- **Agents check every file.** They compare the size and SHA-256 the management
  server gave them, and pin the distribution server's certificate (the
  management server passes its fingerprint), so a distribution server cannot
  hand out anything else.
- **Agents fall back** to the management server when the distribution server is
  offline, refuses, or does not have the file yet. A file an agent asked for
  is fetched first.

Windows Update files are distributed too when the Windows Update source is
the **Server cache** (see [patching](patching.md#server-cache)); progress per
distribution server shows under Updates > Server cache.

What is not cached: Windows Update content when devices download it straight
from Microsoft, apt packages for Linux and winget installers, which come from
their vendors' download sites. Only files that live on the management server
are distributed.

## Requirements

- A Debian 13 machine (amd64 or arm64) in the office: a small VM with 1 CPU,
  1 GB RAM and enough disk space for your installers and drivers. The page
  shows the total size of what is distributed.
- The machine reaches the management server at the agents' address.
- The agents in the office reach the machine on TCP **8445** (HTTPS).
- For relaying: the tunnel is a WebSocket to `/agent/v1/dist/tunnel` on the
  agents' address. It passes reverse proxies and secure gateways like the
  agent connection; the signature is in the query string as well, because
  some proxies (Zoraxy) drop custom headers on WebSocket upgrades.

## Setting one up

1. Create the **site** first (see below). Then open **Admin > Satellite
   servers** and choose **Add**. Give it a name, pick its **site** and leave
   **Contact point for agents at this site** (relay) on. For the download
   cache you can add more agents:
   - **Networks**: CIDRs such as `10.20.0.0/16`, or single addresses. An agent
     matches with one of its local addresses or with the public address the
     management server sees, so an office behind NAT can be set up with its
     public IP (`203.0.113.7`).
   - **Device groups**: devices in these groups use the server wherever they
     are.
   When several servers match, the one with the most specific network comes
   first (an agent tries up to three).
   Satellites of a device's own site always come first; the networks and
   groups add caches on top of that (they never make the server a contact
   point).
2. Optionally set a **download limit** in Mbit/s so syncing does not fill the
   office's internet connection. The limit covers every file the satellite
   downloads from the management server, together: filling its cache, a file
   an agent asked for that it does not hold yet (fetched once, however many
   agents wait for it) and files it relays without caching them. Other relayed
   agent traffic (the agent connection, remote control, small requests) is not
   limited.
3. Copy the **install command** that appears and run it as root on the
   machine. It installs the matching version, enrolls with the one-time token
   (valid for 24 hours) and starts the service. Lost it? Choose **New install
   command**.
4. The server appears as **Online** and starts downloading. The address agents
   use is filled in from the address it reports (`https://<ip>:8445`); edit it
   to use a DNS name.

```
curl -fsSL https://github.com/rhisijmuiden/fleetwarden/releases/download/v1.1.0/install-distribution.sh \
  | sudo bash -s -- --server https://fleet.example.com --token fwd_… --version 1.1.0
```

Installer options: `--listen ADDR` (default `:8445`), `--content-dir DIR` to
store the files on another disk, `--min-free-gb N` (default 2: it stops
downloading before the disk is full), `--deb FILE` for a local package.

## Sites and relaying

A **site** is a physical location with its own local subnets, for example
"Head office" `10.0.0.0/16` and "Branch Amsterdam" `10.1.0.0/16`. Manage them
under **Admin > Sites**. One site may be marked as the **server location**:
the network the management server itself is on.

- **Matching.** A device belongs to the site whose subnet holds one of its
  local addresses; the most specific subnet over all sites wins (overlapping
  subnets are allowed, the exact same subnet on two sites is not). Only when
  no local address matches does the public address the server sees count.
  No match: "Unknown site", and the device behaves as before (direct,
  gateways, group-based distribution servers). The site is updated on every
  heartbeat and for all devices when you change a site; the edit dialog shows
  live how many devices a change would move.
- **Contact point.** Every agent gets the same address list: the default
  addresses (external URL, then the secure gateways) and, per site, its
  online satellite servers that relay (most recently seen first, at most
  three) with their pinned certificates. The site that is the server location
  gets no satellites: agents there go direct.
- **Trust.** The agent accepts a satellite's (usually self-signed)
  certificate only when its SHA-256 matches the pin the management server
  sent. The agent session still proves the management server's key pinned at
  enrollment, so a satellite only relays and can never pose as the server.
- **Fallback.** When a satellite is down, or its tunnel is (it answers 503
  `server_unavailable`), the agent moves on to the next address: the other
  satellites, the external URL, the gateways, its configured address. There is
  no strict mode. It returns to the satellite once that works again.
- **Roaming laptops.** The agent chooses the closest address itself, without
  waiting for the server: before every connection it looks at its current
  local addresses and tries the satellites of the site it is at first. Every
  minute it checks whether a closer address exists (it moved to another
  office, or a satellite came back); when that address answers, it closes the
  session and reconnects there. It moves at most once per two minutes and
  never leaves a working session for an address that does not answer.
- **Who is where.** The device list and device page show the **Site** and
  **Managed by** (main server, satellite or gateway) of each device.

Older agents ignore the site routes and keep using the default addresses.

## Day to day

The page shows per server: files stored and still to go, what it is
downloading, disk space, how many agents use it, how many files it served,
requests for files it did not have yet and requests the management server
refused, the last report (every minute), and the tunnel: connected since,
agents connected through it, open sockets and relayed requests.

- **Disable** sends the agents back to the management server; the files stay.
  Switching **relay** off closes the tunnel; its agents fall back to the
  default addresses and the server stays a download cache.
- **Update to …** appears when the server runs another version than the
  management server; it installs the same release from GitHub, verifies
  `SHA256SUMS` and rolls back when the new version does not start (as for the
  gateway). You can also run the installer again.
- **Delete** forgets the server. Remove it from the machine with
  `apt purge fleetwarden-distribution`.

On the machine:

| | |
|---|---|
| Configuration | `/etc/fleetwarden-distribution/distribution.env` |
| Files | `/var/lib/fleetwarden-distribution/content/<sha256>` |
| Logs | `journalctl -u fleetwarden-distribution` |
| Enrollment | `sudo fleetwarden-distribution status` |
| Enroll again | `sudo fleetwarden-distribution enroll --server URL --token TOKEN` |

Settings in `distribution.env`: `FW_DIST_SERVER`, `FW_DIST_LISTEN`,
`FW_DIST_CONTENT_DIR`, `FW_DIST_MIN_FREE_GB`, `FW_DIST_TLS_CERT` and
`FW_DIST_TLS_KEY` (your own certificate; agents pin it as well),
`FW_DIST_CA_FILE` (an internal CA for the management server's certificate).

## Security

- The distribution server has its own Ed25519 key; every request to the
  management server is signed with it. The one-time token only works once.
- It stores no inventory, passwords or tokens: only the files and its key.
- The service runs as its own user with systemd sandboxing and can only write
  its data directory.
- A stolen distribution server can read the distributed installers (as any
  agent with a job could) but cannot get files the management server does not
  hand out, and cannot change what agents install.
- The tunnel only carries agent paths (`/agent/…`), never the distribution
  server's own requests or the web interface. Agent messages are signed end
  to end with the keys pinned at enrollment, so a relaying satellite cannot
  forge or change them.
- A satellite terminates TLS, so on its own it could read what passes.
  Agents and servers of this version therefore also **encrypt the agent
  session end to end**: the server's (signed) challenge offers an ephemeral
  X25519 key, the agent answers with its own in its signed login, and both
  derive one AES-256-GCM key per direction (HKDF-SHA256). Every message
  after the login is sealed; a changed, replayed or reordered message ends
  the session. File transfers of the file manager (to and from the device)
  are encrypted with a random key the server sends over that channel. The
  device page shows **Encrypted channel** for an online device.
- What a relaying satellite **can still see**: which device connects (the
  login message), when, how often and how large the messages and file
  transfers are, the addresses involved, and the files it distributes
  itself (installers, drivers, updates; they are checked by hash, not
  secret). What it **cannot see** on an encrypted session: inventory,
  security reports (BitLocker recovery keys), BIOS passwords, scripts and
  their output, configurations, chat and file contents.
- Older agents (or an older server) keep working in plaintext: the session
  is only encrypted when both sides support it. Update the agents to get it
  everywhere; until then a satellite can read those agents' messages. An
  agent that supports encryption but does not receive the offer (a relay
  removed it) is refused rather than continued in plaintext.
- A satellite may only name client addresses inside its own site subnets
  and extra networks; any other forwarded address is replaced by the
  satellite's own. Failed attempts through a satellite count per satellite,
  so a misbehaving satellite can only lock out its own clients.
- A satellite address may not use the host and port of the server's
  public URL or of a gateway (agents pin satellite certificates by host and
  port); agents also ignore such a pin.
