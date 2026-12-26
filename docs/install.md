# Installation

Dutch version: [install.nl.md](install.nl.md).

FleetWarden runs on Debian 13 (trixie, amd64). There are three ways to set it up:

| | Appliance ISO | `install.sh` | Proxmox LXC template |
|---|---|---|---|
| Where | Empty virtual machine or physical server | Any Debian 13: virtual machine, physical server or existing container | Proxmox VE |
| What you do | Boot the ISO, answer the questions | Run one command | Download the template, create a container |
| Listens on | `0.0.0.0:8080` or `127.0.0.1:8080` (asked) | `127.0.0.1:8080` (choose with `--listen`) | `0.0.0.0:8080` |

All three install the same server package, PostgreSQL and the in-app updater, so
updates, backups and channel switching under **About** work the same way.

Sizing (from [load-test.md](load-test.md#sizing)): up to 250 devices 2 vCPU,
4 GB memory, 40 GB disk; up to 1,000 devices 4 vCPU, 8 GB memory, 80 GB disk.
Disk mostly goes to software uploads, driver packages and local backups. The
installer warns below 2 GB memory or 10 GB free disk.

## Appliance ISO: Debian 13 with FleetWarden

A bootable installer (about 1 GB) that installs Debian 13 and FleetWarden in
one go. It asks the Debian questions and the FleetWarden settings, needs no
internet during the installation, and after the first start the machine is a
ready FleetWarden server. It boots on BIOS and UEFI, from a virtual CD
(Proxmox, Hyper-V, VMware) or a USB stick (write it with Rufus in DD mode,
balenaEtcher or `dd`).

### Download

| Channel | ISO |
|---|---|
| Production | `https://github.com/rhisijmuiden/fleetwarden/releases/latest/download/fleetwarden-debian-13-appliance_amd64.iso` (from the next production release) |
| Test | `https://github.com/rhisijmuiden/fleetwarden/releases/download/appliance-test/fleetwarden-debian-13-appliance_amd64.iso` |

The SHA256 checksum is in `SHA256SUMS` of the release (production) or in
`fleetwarden-debian-13-appliance_amd64.iso.sha256` (test). In Proxmox:
**local > ISO Images > Download from URL**, paste the URL and the checksum
(SHA-256).

### Install

1. Create a virtual machine (2 vCPU, 4 GB memory, 40 GB disk or more; on
   Proxmox: OS type Linux 6.x, VirtIO disk and network, tick **QEMU Agent**)
   and boot it from the ISO.
2. Choose **Install FleetWarden appliance** (graphical or text mode), or
   **... with a static IP address** when the network has no DHCP.
3. The Debian installer asks: language, country, keyboard, host name, domain,
   root password, a personal account, time zone and the disk.
4. Then the **FleetWarden settings** screen asks:

   | Question | Default |
   |---|---|
   | Password for `admin` (twice) | empty: a one-time password is made |
   | E-mail address of the administrator | empty |
   | How the web interface is reached | directly on port 8080 |
   | IP address of the reverse proxy | empty |
   | Public address, e.g. `https://fleet.example.com` | empty |
   | Update channel | the channel of the ISO |
   | Set up SMTP now? (server, security, port, user, password, sender) | no |

   Invalid answers are asked again; **Go Back** returns to the previous
   question.
5. Confirm **Write the changes to disks?**. The disk you picked is wiped.
6. The installation copies Debian and every FleetWarden package from the ISO
   and restarts. The first start takes about a minute (database, keys, admin
   account, your settings). The console then shows only:

   ```
     URL:       http://192.168.1.50:8080
     Username:  admin
   ```

   Without a chosen password a third line says where to read the one-time
   password (`cat /var/lib/fleetwarden/initial-admin-password` as root).

Good to know:

- The installer's answers are kept in a root-only file until the first start
  succeeds and are deleted (shred) once applied; passwords are not left in the installer
  logs. The SMTP password is stored encrypted like in the web interface.
- Debian updates come from `deb.debian.org` and `security.debian.org` over
  HTTPS. The first start installs the Debian updates published since the ISO
  was built, when the internet is reachable. unattended-upgrades is not
  installed, because two apt processes would block each other: keep the
  system up to date under **Administration > Appliance** ([appliance.md](appliance.md)) or with
  `apt update && apt full-upgrade`.
- The installed system is a normal Debian 13: SSH with the personal account
  (`su -` for root), and everything under [First sign-in](#first-sign-in)
  applies.
- First start log: `/var/log/fleetwarden-firstboot.log` (root only). If a
  setting could not be applied, the server still starts with a one-time
  password; set it in the web interface.
- **Expert install** under **Advanced options** asks every Debian question
  (partitioning, LVM, mirror, ...). Automated installs can answer the
  FleetWarden questions in a preseed file (`fleetwarden/admin_password`,
  `fleetwarden/public_url`, ..., see `packaging/appliance/fleetwarden.templates`).

## Debian 13 VM or physical server: install.sh

Start from a clean Debian 13 install (the "standard system utilities" are
enough; no desktop). As root, or with sudo:

```sh
curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/fleetwarden/main/installer/install.sh | sudo bash
```

Test channel instead of production:

```sh
curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/fleetwarden/test/installer/install.sh | sudo bash -s -- --channel test
```

The installer says whether it runs on a virtual machine, a physical machine or
a container, warns when memory or disk is below the recommendation, installs
PostgreSQL and the newest server package of the channel, and ends with the
URL, the username `admin` and a generated one-time password (see
[First sign-in](#first-sign-in)).

Options:

| Option | Meaning |
|---|---|
| `--channel production\|test` | Release channel (default `production`) |
| `--listen 0.0.0.0:8080` | Listen on every interface. Use it when the reverse proxy runs on another machine (default `127.0.0.1:8080`) |
| `--trusted-proxies 192.168.1.10` | IPs or CIDRs of your reverse proxy, comma-separated, so the real client IP is logged |
| `--deb PATH` | Install a downloaded package instead of the newest release |
| `--yes` | Do not ask for confirmation |

Running the installer again on an installed server is safe: it keeps the
database and configuration and only applies `--listen` / `--trusted-proxies`.

Example with Zoraxy on 192.168.1.10:

```sh
curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/fleetwarden/main/installer/install.sh \
  | sudo bash -s -- --listen 0.0.0.0:8080 --trusted-proxies 192.168.1.10 --yes
```

Then put the server behind your reverse proxy: [reverse-proxy.md](reverse-proxy.md).

## Proxmox: LXC container template

The template is a Debian 13 container with PostgreSQL and FleetWarden ready to
go. Nothing unique is baked in: SSH host keys, the database, its password and
the admin account are created at the first start of each container.

### Download URL

| Channel | URL |
|---|---|
| Test | `https://github.com/rhisijmuiden/fleetwarden/releases/download/lxc-test/fleetwarden-debian-13-lxc_amd64.tar.zst` |
| Production | `https://github.com/rhisijmuiden/fleetwarden/releases/latest/download/fleetwarden-debian-13-lxc_amd64.tar.zst` |

These URLs always point to the newest build. Every release also carries the
template under its own version (`releases/download/v<version>/...`).

### 1. Download the template into Proxmox

1. In the Proxmox web interface select your node, then a storage that holds
   container templates (usually **local**).
2. Open **CT Templates** and click **Download from URL**.
3. Paste the URL from the table and click **Query URL**.
4. Optionally give the file a name with the version, for example
   `fleetwarden-1.1.0-debian-13_amd64.tar.zst` (it must end in `.tar.zst`).
5. Click **Download**.

From the Proxmox shell instead:

```sh
wget -O /var/lib/vz/template/cache/fleetwarden-debian-13-lxc_amd64.tar.zst \
  https://github.com/rhisijmuiden/fleetwarden/releases/download/lxc-test/fleetwarden-debian-13-lxc_amd64.tar.zst
```

### 2. Create a container

Click **Create CT** (top right):

- **General**: hostname (for example `fleetwarden`), a root password and/or
  SSH key. Keep **Unprivileged container** and **Nesting** ticked (the default).
- **Template**: the storage from step 1 and the FleetWarden template.
- **Disks**: 40 GB (80 GB for 1,000 devices).
- **CPU**: 2 cores (4 for 1,000 devices). **Memory**: 4096 MB (8192 MB for
  1,000 devices), swap 512 MB.
- **Network**: your bridge, IPv4 DHCP or a static address. A static address
  (or a DHCP reservation) is easiest for the reverse proxy.
- **DNS**: use host settings, or fill in your DNS server.
- **Confirm**: tick **Start after created**.

Or from the Proxmox shell:

```sh
pct create 120 local:vztmpl/fleetwarden-debian-13-lxc_amd64.tar.zst \
  --hostname fleetwarden --cores 2 --memory 4096 --swap 512 \
  --rootfs local-lvm:40 --net0 name=eth0,bridge=vmbr0,ip=dhcp \
  --unprivileged 1 --features nesting=1 --onboot 1 --password 'choose-a-root-password' --start 1
```

### 3. First start

The first start takes about a minute. When it is done the container's
**Console** shows only:

```
  URL:       http://192.168.1.50:8080
  Username:  admin
  Password:  log in as root and run: cat /var/lib/fleetwarden/initial-admin-password
```

The password itself is not printed on the console, because every local
account can read it there. Log in as root (or run `pct exec <id> -- cat
/var/lib/fleetwarden/initial-admin-password` on the Proxmox host), open the
URL, sign in and choose your own password; the hint then disappears from the
console. Afterwards put the container behind your
reverse proxy ([reverse-proxy.md](reverse-proxy.md)) and add the proxy's IP
under **Administration > Reverse proxy > Trusted proxies**.

## First sign-in

All install paths work the same way:

1. Sign in with `admin` and the one-time password (or the password you chose
   in the appliance installer, then skip the change). You must choose your own
   password straight away; the one-time password stops working.
2. You are then offered two-factor authentication (an authenticator app).
   Choose **Set up two-factor authentication** or **Not now**. It is off by
   default, so the first set-up is not in the way, but it is strongly
   recommended: as long as it is off, every page shows a warning with a
   **Set up now** button.
3. Once the set-up is done, an administrator can require it for every local
   account under **Administration > Authentication > Two-factor
   authentication**. Accounts without it must set it up at their next
   sign-in and can no longer turn it off. Microsoft Entra ID accounts use
   the MFA of your tenant.

Lost the password or the authenticator of `admin`? Run
`sudo fleetwarden-server reset-admin` for a new one-time password.

The container listens on port 8080 on every interface, because the reverse
proxy usually runs elsewhere. Only allow port 8080 from the proxy (Proxmox
firewall on the container, or `FW_LISTEN` in `/etc/fleetwarden/server.env`).

Good to know:

- Updates, channel switching and backups work from **About** and
  **Administration > Backup & restore** just like on a VM.
- First start log: `journalctl -u fleetwarden-firstboot` or
  `/var/log/fleetwarden-firstboot.log` (root only).
- Lost the admin password: `pct enter <id>` and run
  `fleetwarden-server reset-admin`.
- Privileged containers work too. Without **Nesting** the hardened service
  units cannot start; turn it on under **Options > Features**.
- Back up the container with Proxmox (vzdump) as well as with FleetWarden's own
  backups to FTP/FTPS/SCP: the FleetWarden backup is what you restore on a
  new server.

## Building the template yourself

CI builds the template for every build (job "Proxmox LXC template"), boots it
with systemd and checks the first start. Locally, as root on Debian 13:

```sh
packaging/lxc/build-template.sh dist/fleetwarden-server_<version>_amd64.deb out/fleetwarden-debian-13-lxc_amd64.tar.zst
sudo tests/lxc-template-test.sh out/fleetwarden-debian-13-lxc_amd64.tar.zst
```

## Building the appliance ISO yourself

CI builds the ISO for every build (job "Appliance ISO"), installs an
unattended variant in a virtual machine and checks the first start. Locally,
as root on Debian 13 (downloads the current netinst ISO unless `NETINST` is
set; about 2 minutes):

```sh
packaging/appliance/build-iso.sh dist/fleetwarden-server_<version>_amd64.deb out/fleetwarden-debian-13-appliance_amd64.iso
EXTRA_PRESEED=tests/appliance-answers.preseed BOOT_TIMEOUT=10 EXTRA_KERNEL_ARGS="auto=true priority=critical" \
  packaging/appliance/build-iso.sh dist/fleetwarden-server_<version>_amd64.deb out/unattended.iso
sudo tests/appliance-iso-test.sh out/unattended.iso        # add "uefi" for UEFI (needs ovmf)
```

The boot menu and installer artwork come from `packaging/appliance/artwork/`
(made by `generate.py` from the Kudde house style).
