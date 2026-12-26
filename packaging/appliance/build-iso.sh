#!/usr/bin/env bash
# Builds the FleetWarden appliance installer: the Debian 13 netinst ISO with
# a FleetWarden boot menu, a preseed file, the FleetWarden settings screen
# (ask.sh) and every package FleetWarden needs, so the installation works
# without internet and the machine is a ready FleetWarden server after its
# first boot. Boots on BIOS and UEFI, from a DVD drive, a USB stick or as a
# virtual CD (Proxmox, Hyper-V, VMware).
#
# Run as root on Debian 13 (CI uses a debian:trixie container):
#   packaging/appliance/build-iso.sh dist/fleetwarden-server_X_amd64.deb dist/appliance/fleetwarden-debian-13-appliance_amd64.iso
#
# Environment:
#   NETINST         Debian 13 netinst ISO to start from (default: download the
#                   current one from cdimage.debian.org, check the signature of
#                   SHA256SUMS with the Debian CD signing key and the SHA256)
#   NETINST_CACHE   Directory to keep the downloaded ISO in for the next build
#   NETINST_URL     Directory to download it from
#   CHANNEL         Default update channel offered by the installer
#                   (default: test for a -test. version, otherwise production)
#   EXTRA_PRESEED   Preseed file appended to the ISO's preseed (tests only)
#   BOOT_TIMEOUT    Boot menu timeout in tenths of a second (tests only; default none)
#   EXTRA_KERNEL_ARGS  Added to every install entry (tests only)
set -euo pipefail

deb=$(realpath "${1:?usage: build-iso.sh server.deb out.iso}")
out="${2:?usage: build-iso.sh server.deb out.iso}"
here=$(cd "$(dirname "$0")" && pwd)
lxc=$(cd "$here/../lxc" && pwd)
NETINST_URL="${NETINST_URL:-https://cdimage.debian.org/debian-cd/current/amd64/iso-cd}"

[[ $EUID -eq 0 ]] || { echo "build-iso.sh must run as root" >&2; exit 1; }
export DEBIAN_FRONTEND=noninteractive
need=()
for tool in xorriso:xorriso apt-ftparchive:apt-utils cpio:cpio curl:curl gzip:gzip; do
    command -v "${tool%%:*}" >/dev/null || need+=("${tool#*:}")
done
if [[ ${#need[@]} -gt 0 ]]; then
    apt-get update -qq
    apt-get install -y -qq "${need[@]}" ca-certificates >/dev/null
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# ---- Debian 13 netinst ----
# SHA256SUMS must carry a valid signature of the Debian CD signing key
# (debian-role-keys), so a tampered mirror or connection cannot slip in
# another ISO with a matching checksum.
if [[ -z "${NETINST:-}" ]]; then
    cache="${NETINST_CACHE:-$work}"
    mkdir -p "$cache"
    if ! command -v gpgv >/dev/null || [[ ! -s /usr/share/keyrings/debian-role-keys.gpg ]]; then
        apt-get update -qq
        apt-get install -y -qq gpgv debian-keyring >/dev/null
    fi
    for f in SHA256SUMS SHA256SUMS.sign; do
        curl -fsSL --proto '=https' --proto-redir '=https' --retry 3 -o "$cache/$f" "$NETINST_URL/$f"
    done
    gpgv --keyring /usr/share/keyrings/debian-role-keys.gpg "$cache/SHA256SUMS.sign" "$cache/SHA256SUMS" ||
        { echo "SHA256SUMS of $NETINST_URL has no valid Debian CD signature" >&2; exit 1; }
    name=$(grep -oE 'debian-13\.[0-9]+\.[0-9]+-amd64-netinst\.iso$' "$cache/SHA256SUMS" | head -n1)
    [[ -n "$name" ]] || { echo "no Debian 13 netinst ISO listed in $NETINST_URL/SHA256SUMS" >&2; exit 1; }
    if ! (cd "$cache" && grep -E "  $name\$" SHA256SUMS | sha256sum -c --status 2>/dev/null); then
        echo "Downloading $name"
        curl -fsSL --proto '=https' --proto-redir '=https' --retry 3 -o "$cache/$name" "$NETINST_URL/$name"
        (cd "$cache" && grep -E "  $name\$" SHA256SUMS | sha256sum -c --status) || { echo "checksum mismatch for $name" >&2; exit 1; }
    fi
    NETINST="$cache/$name"
fi
NETINST=$(realpath "$NETINST")
debian=$(xorriso -indev "$NETINST" -pvd_info 2>/dev/null | sed -n "s/^Volume Id *: *'\{0,1\}Debian \([0-9.]*\).*/\1/p")
echo "Base: $(basename "$NETINST") (Debian ${debian:-13})"

version=$(dpkg-deb -f "$deb" Version | tr '~' '-')
if [[ -z "${CHANNEL:-}" ]]; then
    case "$version" in *test*) CHANNEL="test" ;; *) CHANNEL="production" ;; esac
fi
[[ "$CHANNEL" == production || "$CHANNEL" == test ]] || { echo "CHANNEL must be production or test" >&2; exit 1; }

# ---- packages: everything FleetWarden and the appliance need ----
# The server's Depends and Recommends (first of each alternative), plus the
# tools of a small server. qemu-guest-agent only starts on a VM that has the
# guest agent channel (Proxmox), so it is harmless elsewhere.
deps=$(dpkg-deb -f "$deb" Depends Recommends | sed -E 's/^[A-Za-z]+: //; s/\([^)]*\)//g' | tr ',' '\n' | sed 's/|.*//' | xargs -n1 | sort -u)
base="openssh-server ca-certificates curl jq less nano procps tzdata ssl-cert zstd cron logrotate systemd-timesyncd qemu-guest-agent apt-utils"
# shellcheck disable=SC2086 # one package per word
printf '%s\n' $base $deps | grep -v '^fleetwarden' | sort -u >"$work/packages"
echo "Appliance packages: $(paste -sd' ' "$work/packages")"

# Download the complete dependency tree as if nothing were installed, so the
# bundle also holds every library in the version these packages need, even
# when it is newer than the one on the netinst ISO.
mkdir -p "$work/apt/partial" "$work/repo"
: >"$work/status"
apt-get update -qq
xargs -a "$work/packages" apt-get -qq -y --download-only \
    -o Dir::State::status="$work/status" -o Dir::Cache::archives="$work/apt" -o Debug::NoLocking=1 -o APT::Sandbox::User=root install >/dev/null
mv "$work"/apt/*.deb "$work/repo/"
(cd "$work/repo" && apt-ftparchive packages . >Packages && gzip -9k Packages)
echo "Bundled $(find "$work/repo" -name '*.deb' | wc -l) packages ($(du -sh "$work/repo" | cut -f1))"

# ---- /fleetwarden on the ISO ----
fw="$work/iso/fleetwarden"
mkdir -p "$fw"
cp -a "$work/repo" "$fw/repo"
cp "$work/packages" "$fw/packages"
cp "$deb" "$fw/"
install -m 0644 "$here/preseed.cfg" "$fw/preseed.cfg"
if [[ -n "${EXTRA_PRESEED:-}" ]]; then
    { echo; echo "### Extra (EXTRA_PRESEED)"; cat "$EXTRA_PRESEED"; } >>"$fw/preseed.cfg"
fi
sed "s/@CHANNEL@/$CHANNEL/" "$here/fleetwarden.templates" >"$fw/fleetwarden.templates"
install -m 0755 "$here/ask.sh" "$here/late.sh" "$lxc/fleetwarden-firstboot" "$lxc/fleetwarden-issue" "$fw/"
install -m 0644 "$lxc/fleetwarden-firstboot.service" "$lxc/fleetwarden-issue.service" "$lxc/fleetwarden-issue.path" "$lxc/issue" "$fw/"
printf 'FleetWarden %s appliance installer (Debian %s, %s channel)\n' "$version" "${debian:-13}" "$CHANNEL" >"$fw/VERSION"

# ---- boot menus (BIOS: isolinux, UEFI: GRUB) ----
art="$here/artwork"
preseed="preseed/file=/cdrom/fleetwarden/preseed.cfg${EXTRA_KERNEL_ARGS:+ $EXTRA_KERNEL_ARGS}"
static="netcfg/disable_autoconfig=true"
mkdir -p "$work/iso/isolinux" "$work/iso/boot/grub/theme"
cp "$art/splash.png" "$art/stdmenu.cfg" "$work/iso/isolinux/"
timeout="${BOOT_TIMEOUT:-0}"
{
    echo "# D-I config version 2.0"
    echo "path "
    echo "prompt 0"
    echo "timeout $timeout"
    echo "include menu.cfg"
    echo "default vesamenu.c32"
} >"$work/iso/isolinux/isolinux.cfg"
cat >"$work/iso/isolinux/menu.cfg" <<EOF
menu hshift 4
menu width 70

menu title FleetWarden appliance installer menu (BIOS mode)
include stdmenu.cfg
label fleetwarden
	menu label ^Install FleetWarden appliance (graphical)
	menu default
	kernel /install.amd/vmlinuz
	append vga=788 initrd=/install.amd/gtk/initrd.gz $preseed --- quiet
label fleetwarden-text
	menu label Install FleetWarden appliance (^text mode)
	kernel /install.amd/vmlinuz
	append vga=788 initrd=/install.amd/initrd.gz $preseed --- quiet
label fleetwarden-static
	menu label ... with a ^static IP address (graphical)
	kernel /install.amd/vmlinuz
	append vga=788 initrd=/install.amd/gtk/initrd.gz $preseed $static --- quiet
menu begin advanced
	menu label ^Advanced options
	menu title Advanced options
	include stdmenu.cfg
	label mainmenu
		menu label ^Back..
		menu exit
	label fleetwarden-static-text
		menu label ... with a static IP address (text mode)
		kernel /install.amd/vmlinuz
		append vga=788 initrd=/install.amd/initrd.gz $preseed $static --- quiet
	label fleetwarden-expert
		menu label Expert install (all Debian questions)
		kernel /install.amd/vmlinuz
		append priority=low vga=788 initrd=/install.amd/gtk/initrd.gz $preseed ---
	label rescue
		menu label ^Rescue mode
		kernel /install.amd/vmlinuz
		append vga=788 initrd=/install.amd/gtk/initrd.gz rescue/enable=true --- quiet
menu end
label help
	menu label ^Help
	text help
   Display help screens; type 'menu' at boot prompt to return to this menu
	endtext
	config prompt.cfg
EOF
xorriso -osirrox on -indev "$NETINST" -extract /boot/grub/grub.cfg "$work/grub.orig.cfg" >/dev/null 2>&1
chmod u+w "$work/grub.orig.cfg"
{
    # Keep Debian's font, video and theme setup; replace the entries.
    sed -n '1,/^menuentry/p' "$work/grub.orig.cfg" | sed '$d'
    [[ "$timeout" -gt 0 ]] && echo "set timeout=$((timeout / 10))" && echo "set default=0"
    cat <<EOF
menuentry --hotkey=g 'Install FleetWarden appliance (graphical)' {
    set background_color=black
    linux    /install.amd/vmlinuz vga=788 $preseed --- quiet
    initrd   /install.amd/gtk/initrd.gz
}
menuentry --hotkey=t 'Install FleetWarden appliance (text mode)' {
    set background_color=black
    linux    /install.amd/vmlinuz vga=788 $preseed --- quiet
    initrd   /install.amd/initrd.gz
}
menuentry --hotkey=s '... with a static IP address (graphical)' {
    set background_color=black
    linux    /install.amd/vmlinuz vga=788 $preseed $static --- quiet
    initrd   /install.amd/gtk/initrd.gz
}
submenu --hotkey=a 'Advanced options ...' {
    set gfxpayload=keep
    menuentry '... with a static IP address (text mode)' {
        set background_color=black
        linux    /install.amd/vmlinuz vga=788 $preseed $static --- quiet
        initrd   /install.amd/initrd.gz
    }
    menuentry '... Expert install (all Debian questions)' {
        set background_color=black
        linux    /install.amd/vmlinuz priority=low vga=788 $preseed ---
        initrd   /install.amd/gtk/initrd.gz
    }
    menuentry --hotkey=r '... Rescue mode' {
        set background_color=black
        linux    /install.amd/vmlinuz vga=788 rescue/enable=true --- quiet
        initrd   /install.amd/gtk/initrd.gz
    }
}
EOF
} >"$work/iso/boot/grub/grub.cfg"
cp "$art/grub-theme.txt" "$work/iso/boot/grub/theme/1"
cp "$art/hl_c.png" "$work/iso/boot/grub/theme/hl_c.png"

# ---- FleetWarden banner in the graphical installer ----
# A second cpio archive appended to the initrd replaces the Debian banner.
mkdir -p "$work/banner/usr/share/graphics" "$work/iso/install.amd/gtk"
cp "$art/logo_installer.png" "$work/banner/usr/share/graphics/logo_debian.png"
cp "$art/logo_installer_dark.png" "$work/banner/usr/share/graphics/logo_debian_dark.png"
xorriso -osirrox on -indev "$NETINST" -extract /install.amd/gtk/initrd.gz "$work/iso/install.amd/gtk/initrd.gz" >/dev/null 2>&1
chmod u+w "$work/iso/install.amd/gtk/initrd.gz"
(cd "$work/banner" && find . | cpio -o -H newc --quiet --owner=0:0 | gzip -9) >>"$work/iso/install.amd/gtk/initrd.gz"

# ---- checksums of the changed files (Debian's "Check the CD" option) ----
xorriso -osirrox on -indev "$NETINST" -extract /md5sum.txt "$work/md5sum.txt" >/dev/null 2>&1
chmod u+w "$work/md5sum.txt"
(
    cd "$work/iso"
    changed=$(find . -type f | sed 's|^\./||' | sort)
    # shellcheck disable=SC2086 # one path per word, none has spaces
    grep -vFf <(printf '  ./%s\n' $changed) "$work/md5sum.txt" || true
    for f in $changed; do md5sum "./$f"; done
) >"$work/iso/md5sum.txt.new"
mv "$work/iso/md5sum.txt.new" "$work/iso/md5sum.txt"

# ---- write the ISO, keeping Debian's BIOS and UEFI boot records ----
mkdir -p "$(dirname "$out")"
rm -f "$out"
maps=()
while IFS= read -r f; do
    maps+=(-map "$work/iso/$f" "/$f")
done < <(cd "$work/iso" && find . -type f | sed 's|^\./||' | sort)
xorriso -indev "$NETINST" -outdev "$out" -overwrite on "${maps[@]}" -boot_image any replay 2>&1 |
    grep -vE '^(xorriso : UPDATE|Drive current|Media current|Media status|Media summary|Volume id|Added to ISO image|xorriso : NOTE)' || true
[[ -s "$out" ]] || { echo "xorriso did not write $out" >&2; exit 1; }
echo "Built $out ($(du -h "$out" | cut -f1)): FleetWarden $version, Debian ${debian:-13}, default channel $CHANNEL"
