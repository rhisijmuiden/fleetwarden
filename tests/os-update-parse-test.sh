#!/usr/bin/env bash
# Checks how the appliance updater (fleetwarden-os-update) reads the
# upgradable packages from `apt-get -s` output. Needs bash and jq only:
#   tests/os-update-parse-test.sh
set -euo pipefail
cd "$(dirname "$0")/.."

got=$(packaging/updater/fleetwarden-os-update --parse-sim <tests/testdata/apt-sim.txt)

fail() { echo "os-update parse: $*" >&2; echo "$got" >&2; exit 1; }

[[ "$(jq length <<<"$got")" == 4 ]] || fail "want 4 packages (fleetwarden-server and Conf/Remv lines skipped)"
[[ "$(jq -c '.[0]' <<<"$got")" == '{"package":"libssl3t64","installed":"3.5.1-1","candidate":"3.5.1-1+deb13u1","origin":"Debian-Security:13/stable-security","security":true}' ]] ||
    fail "single security origin"
[[ "$(jq -c '.[1] | [.package, .origin, .security]' <<<"$got")" == '["openssl","Debian-Security:13/stable-security",true]' ]] ||
    fail "several origins, one of them security"
[[ "$(jq -c '.[2] | [.package, .candidate, .origin, .security]' <<<"$got")" == '["curl","8.14.1-2+deb13u1","Debian:13.2/stable",false]' ]] ||
    fail "trailing [] after the origin"
[[ "$(jq -c '.[3] | [.package, .installed, .candidate]' <<<"$got")" == '["linux-image-6.12.57+deb13-amd64","","6.12.57-1"]' ]] ||
    fail "new package without installed version"
[[ "$(packaging/updater/fleetwarden-os-update --parse-sim </dev/null)" == "[]" ]] || fail "empty input"

# Upgraded count: changed or new "package:arch version" lines; removed and
# unchanged packages do not count.
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '%s\n' "curl:amd64 8.14.1-2" "libssl3t64:amd64 3.5.1-1" "oldthing:all 1.0" "openssl:amd64 3.5.1-1" >"$tmp/before"
printf '%s\n' "curl:amd64 8.14.1-2" "libssl3t64:amd64 3.5.1-1+deb13u1" "linux-image-amd64:amd64 6.12.57-1" "openssl:amd64 3.5.1-1+deb13u1" >"$tmp/after"
got=$(packaging/updater/fleetwarden-os-update --count-changed "$tmp/before" "$tmp/after")
[[ "$got" == 3 ]] || fail "want 3 upgraded or installed packages"
got=$(packaging/updater/fleetwarden-os-update --count-changed "$tmp/before" "$tmp/before")
[[ "$got" == 0 ]] || fail "nothing changed"
echo "os-update parse: ok"
