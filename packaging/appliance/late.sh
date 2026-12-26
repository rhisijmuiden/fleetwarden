#!/bin/sh
# FleetWarden appliance installer: runs as preseed/late_command, at the end
# of the Debian installation, with the new system mounted on /target.
#
# Installs every package FleetWarden needs from the ISO (no network), puts the
# FleetWarden server package and the first boot service in place and hands
# over the answers of ask.sh. The server package itself is installed at the
# first boot (fleetwarden-firstboot), with systemd and PostgreSQL running,
# exactly like the Proxmox LXC template.
#
# Runs in the installer's busybox shell: POSIX sh only.
set -eu

SRC=/cdrom/fleetwarden
T=/target
DIR=/usr/lib/fleetwarden-template
STATE=/var/lib/fleetwarden-template
LOG=/var/log/fleetwarden-late.log

exec >>"$LOG" 2>&1
echo "fleetwarden late_command: $(date)"

# ---- dependencies from the local repository on the ISO ----
repo=/var/lib/fleetwarden-appliance/repo
mkdir -p "$T$repo"
cp -a "$SRC/repo/." "$T$repo/"
echo "deb [trusted=yes] file:$repo ./" >"$T/etc/apt/fleetwarden-local.list"
# Only the local repository: nothing is fetched from the network. (No
# --no-download: with a file: repository it makes apt look for the packages
# under a relative path.)
apt_local="-o Dir::Etc::SourceList=/etc/apt/fleetwarden-local.list -o Dir::Etc::SourceParts=/dev/null -o APT::Get::List-Cleanup=false"
# shellcheck disable=SC2086
in-target sh -c "apt-get $apt_local update"
# shellcheck disable=SC2086,SC2046
in-target sh -c "DEBIAN_FRONTEND=noninteractive apt-get $apt_local -y --install-recommends install $(tr '\n' ' ' <"$SRC/packages")"
# Bring what the ISO's base system installed up to the versions in the bundle.
# shellcheck disable=SC2086
in-target sh -c "DEBIAN_FRONTEND=noninteractive apt-get $apt_local -y upgrade" || true
rm -f "$T/etc/apt/fleetwarden-local.list"
rm -rf "$T/var/lib/fleetwarden-appliance" "$T"/var/lib/apt/lists/*_repo_* "$T"/var/cache/apt/archives/*.deb

# ---- Debian sources for updates (the appliance updater needs security) ----
rm -f "$T/etc/apt/sources.list" "$T/etc/apt/sources.list~"
cat >"$T/etc/apt/sources.list.d/debian.sources" <<'EOF'
Types: deb
URIs: https://deb.debian.org/debian
Suites: trixie trixie-updates
Components: main non-free-firmware
Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg

Types: deb
URIs: https://security.debian.org/debian-security
Suites: trixie-security
Components: main non-free-firmware
Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg
EOF

# ---- FleetWarden server package and first boot ----
install -d -m 0755 "$T$DIR" "$T$STATE"
cp "$SRC"/fleetwarden-server_*_amd64.deb "$T$DIR/"
install -m 0755 "$SRC/fleetwarden-firstboot" "$SRC/fleetwarden-issue" "$T$DIR/"
install -m 0644 "$SRC/fleetwarden-firstboot.service" "$SRC/fleetwarden-issue.service" \
    "$SRC/fleetwarden-issue.path" "$T/etc/systemd/system/"
in-target systemctl enable fleetwarden-firstboot.service
date >"$T$STATE/appliance"
if [ -s /tmp/fleetwarden-answers ]; then
    (umask 077 && cp /tmp/fleetwarden-answers "$T$STATE/answers.env")
    chmod 0600 "$T$STATE/answers.env"
fi
rm -f /tmp/fleetwarden-answers

# Keep kernel and early boot warnings off the console screen, so it shows
# only what fleetwarden-issue writes.
if grep -q '^GRUB_CMDLINE_LINUX_DEFAULT="quiet"$' "$T/etc/default/grub"; then
    sed -i 's/^GRUB_CMDLINE_LINUX_DEFAULT="quiet"$/GRUB_CMDLINE_LINUX_DEFAULT="quiet loglevel=3"/' "$T/etc/default/grub"
    in-target update-grub || true
fi

# The console shows the address and first sign-in once the server runs.
install -m 0644 "$SRC/issue" "$T/etc/issue"
: >"$T/etc/motd"

cp "$LOG" "$T/var/log/" 2>/dev/null || true
echo "fleetwarden late_command: done"
