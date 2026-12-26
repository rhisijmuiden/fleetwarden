#!/usr/bin/env bash
# shellcheck disable=SC2054,SC2012 # commas belong to QEMU options; fixed firmware paths
# Installs the FleetWarden appliance ISO in a QEMU virtual machine without
# anyone at the keyboard, boots the installed system and checks that the
# first boot made a working FleetWarden server with the installer's answers.
#
#   sudo tests/appliance-iso-test.sh dist/appliance/test.iso [uefi]
#
# The ISO must be built with the answers of tests/appliance-answers.preseed:
#   EXTRA_PRESEED=tests/appliance-answers.preseed BOOT_TIMEOUT=10 \
#   EXTRA_KERNEL_ARGS="auto=true priority=critical" packaging/appliance/build-iso.sh ...
# Uses KVM when /dev/kvm exists (CI); without it the install takes an hour or more.
set -euo pipefail
iso=$(realpath "${1:?usage: appliance-iso-test.sh test.iso [uefi]}")
mode="${2:-bios}"
work=$(mktemp -d)
port=18080
disk="$work/disk.raw"
qpid=""
mnt=""

cleanup() {
    if [[ -n "$qpid" ]]; then kill "$qpid" 2>/dev/null || true; fi
    if [[ -n "$mnt" ]]; then umount "$mnt" 2>/dev/null || true; fi
    if [[ -n "${loop:-}" ]]; then losetup -d "$loop" 2>/dev/null || true; fi
    rm -rf "$work"
}
trap cleanup EXIT

accel=(-accel tcg,thread=multi -cpu max)
install_timeout=7200
if [[ -w /dev/kvm ]]; then
    accel=(-accel kvm -cpu host)
    install_timeout=2400
fi
firmware=()
if [[ "$mode" == uefi ]]; then
    code=$(ls /usr/share/OVMF/OVMF_CODE_4M.fd /usr/share/OVMF/OVMF_CODE.fd 2>/dev/null | head -n1)
    vars=$(ls /usr/share/OVMF/OVMF_VARS_4M.fd /usr/share/OVMF/OVMF_VARS.fd 2>/dev/null | head -n1)
    [[ -n "$code" && -n "$vars" ]] || { echo "OVMF firmware not found (apt install ovmf)" >&2; exit 1; }
    cp "$vars" "$work/vars.fd"
    firmware=(-drive "if=pflash,format=raw,readonly=on,file=$code" -drive "if=pflash,format=raw,file=$work/vars.fd")
fi
truncate -s 16G "$disk"
vm=(qemu-system-x86_64 -m 3072 -smp 2 "${accel[@]}" "${firmware[@]}" -drive "file=$disk,format=raw,if=virtio"
    -netdev "user,id=n0,hostfwd=tcp:127.0.0.1:$port-:8080" -device virtio-net-pci,netdev=n0
    -vga std -display none -monitor "unix:$work/mon.sock,server,nowait"
    -chardev "socket,path=$work/qga.sock,server=on,wait=off,id=qga0" -device virtio-serial
    -device virtserialport,chardev=qga0,name=org.qemu.guest_agent.0)

echo "== Installing from $(basename "$iso") ($mode, ${accel[1]})"
start=$(date +%s)
timeout "$install_timeout" "${vm[@]}" -cdrom "$iso" -boot d -no-reboot -serial "file:$work/install-serial.log" ||
    { echo "the installation did not finish (exit $?)" >&2; tail -n 50 "$work/install-serial.log" >&2 || true; exit 1; }
echo "== Installed in $(( $(date +%s) - start )) s"

echo "== First boot"
"${vm[@]}" -serial "file:$work/serial.log" &
qpid=$!
for _ in $(seq 1 600); do
    curl -fsS "http://127.0.0.1:$port/healthz" >/dev/null 2>&1 && break
    kill -0 "$qpid" 2>/dev/null || { echo "the virtual machine stopped" >&2; exit 1; }
    sleep 2
done
health=$(curl -fsS "http://127.0.0.1:$port/healthz") || { echo "FleetWarden does not answer on port 8080" >&2; exit 1; }
echo "healthz: $health"
[[ "$(jq -r .database <<<"$health")" == ok ]] || { echo "database is not reachable" >&2; exit 1; }

# The installer's answers took effect: chosen password (no forced change),
# e-mail, public address, update channel and SMTP.
jar="$work/cookies"
api() { curl -fsS -b "$jar" -c "$jar" -H 'X-Requested-With: fleetwarden' -H 'Content-Type: application/json' "$@"; }
api -X POST -d '{"username":"admin","password":"appliance-test-pw-1"}' "http://127.0.0.1:$port/api/v1/auth/login" >"$work/login.json" ||
    { echo "cannot sign in with the password chosen in the installer" >&2; exit 1; }
jq -e '.user.mustChangePassword == false and .user.email == "it@example.com"' "$work/login.json" >/dev/null ||
    { echo "admin account not as answered: $(cat "$work/login.json")" >&2; exit 1; }
api "http://127.0.0.1:$port/api/v1/settings/general" | jq -e '.publicUrl == "https://fleet.example.com"' >/dev/null ||
    { echo "public URL not set" >&2; exit 1; }
api "http://127.0.0.1:$port/api/v1/settings/mail" | tee "$work/mail.json" |
    jq -e '.enabled and .host == "smtp.example.com" and .port == 465 and .security == "tls" and .username == "fleet@example.com"' >/dev/null ||
    { echo "SMTP not set: $(cat "$work/mail.json")" >&2; exit 1; }
grep -q 'smtp-secret-value' "$work/mail.json" && { echo "the API shows the SMTP password" >&2; exit 1; }
api "http://127.0.0.1:$port/api/v1/system/update" | jq -e '.channel == "test"' >/dev/null ||
    { echo "update channel not set" >&2; exit 1; }

# First boot goes on after the server is up (Debian updates). Ask the QEMU
# guest agent, which the appliance installs for Proxmox, when it is done.
# Answers of earlier, timed-out requests can still be queued in the agent's
# channel, so sync on a random id first. (socat closes its write side at the
# end of input, which the agent takes as a hang-up, hence python.)
qga() {
    python3 -c 'import json, random, socket, sys
s = socket.socket(socket.AF_UNIX); s.settimeout(20); s.connect(sys.argv[1]); f = s.makefile("rwb")
n = random.randrange(1, 2**31)
f.write(json.dumps({"execute": "guest-sync", "arguments": {"id": n}}).encode() + b"\n"); f.flush()
while json.loads(f.readline()).get("return") != n: pass
f.write(sys.argv[2].encode() + b"\n"); f.flush()
print(f.readline().decode())' "$work/qga.sock" "$1" 2>/dev/null || true
}
echo "== Waiting for first boot to finish (guest agent)"
done=0
for _ in $(seq 1 360); do
    if qga '{"execute":"guest-file-open","arguments":{"path":"/var/lib/fleetwarden-template/firstboot-done","mode":"r"}}' | grep -q '"return"'; then
        done=1; break
    fi
    sleep 5
done
[[ $done -eq 1 ]] || { echo "first boot did not finish (or the guest agent does not answer)" >&2; exit 1; }

echo "== Shutting down and checking the disk"
echo system_powerdown | socat - "UNIX-CONNECT:$work/mon.sock" >/dev/null || true
for _ in $(seq 1 120); do kill -0 "$qpid" 2>/dev/null || break; sleep 1; done
kill "$qpid" 2>/dev/null || true
qpid=""
loop=$(losetup -fP --show "$disk")
mnt="$work/mnt"
mkdir -p "$mnt"
# lsblk's FSTYPE comes from udev, which may not have probed the loop
# partitions yet (it hadn't on the CI runner); ask blkid directly.
udevadm settle 2>/dev/null || true
root=""
for _ in $(seq 1 10); do
    for part in "$loop"p*; do
        [[ -b "$part" ]] || continue
        if [[ "$(blkid -o value -s TYPE "$part" 2>/dev/null)" == ext4 ]]; then root=$part; break; fi
    done
    [[ -n "$root" ]] && break
    sleep 1
done
[[ -n "$root" ]] || { echo "no ext4 root partition on $loop" >&2; lsblk -f "$loop" >&2; exit 1; }
mount -o ro "$root" "$mnt"
t() { test "$@" || { echo "check failed: test $*" >&2; exit 1; }; }
t -e "$mnt/var/lib/fleetwarden-template/firstboot-done"
t ! -e "$mnt/var/lib/fleetwarden-template/answers.env"
t ! -e "$mnt/var/lib/fleetwarden/initial-admin-password"
t -z "$(find "$mnt/usr/lib/fleetwarden-template" -name '*.deb')"
grep -q '^FW_LISTEN=0.0.0.0:8080$' "$mnt/etc/fleetwarden/server.env" || { echo "not listening on all interfaces" >&2; exit 1; }
grep -q '^FW_TRUSTED_PROXIES=127.0.0.1/32,::1/128,10.0.2.2$' "$mnt/etc/fleetwarden/server.env" || { echo "trusted proxy not set" >&2; exit 1; }
grep -q 'https://security.debian.org/debian-security' "$mnt/etc/apt/sources.list.d/debian.sources" || { echo "no security updates source" >&2; exit 1; }
grep -q 'trixie-updates' "$mnt/etc/apt/sources.list.d/debian.sources" || { echo "no trixie-updates source" >&2; exit 1; }
t ! -e "$mnt/etc/apt/fleetwarden-local.list"
chroot "$mnt" dpkg-query -W fleetwarden-server postgresql openssh-server qemu-guest-agent >/dev/null
if chroot "$mnt" dpkg-query -W unattended-upgrades >/dev/null 2>&1; then echo "unattended-upgrades is installed" >&2; exit 1; fi
# No password from the installer may be left anywhere on the disk's logs.
if grep -rqsF -e appliance-test-pw-1 -e smtp-secret-value "$mnt/var/log" "$mnt/var/lib/fleetwarden-template" "$mnt/etc"; then
    grep -rlsF -e appliance-test-pw-1 -e smtp-secret-value "$mnt/var/log" "$mnt/var/lib/fleetwarden-template" "$mnt/etc" >&2
    echo "an installer password was left on the disk" >&2
    exit 1
fi
issue=$(cat "$mnt/etc/issue")
echo "--- /etc/issue"; echo "$issue"; echo "---"
grep -q 'URL: *http://\\4:8080' <<<"$issue" || { echo "issue has no URL" >&2; exit 1; }
grep -q 'Username: *admin' <<<"$issue" || { echo "issue has no username" >&2; exit 1; }
if grep -q 'Password' <<<"$issue"; then echo "issue mentions a password although one was chosen" >&2; exit 1; fi
grep -qE 'Debian (is up to date|updates skipped)' "$mnt/var/log/fleetwarden-firstboot.log" || { echo "first boot did not try the Debian updates" >&2; exit 1; }
[[ "$(grep -c 'starting' "$mnt/var/log/fleetwarden-firstboot.log")" -eq 1 ]] || { echo "first boot did not run exactly once" >&2; exit 1; }
echo "Appliance ISO test passed ($mode)"
