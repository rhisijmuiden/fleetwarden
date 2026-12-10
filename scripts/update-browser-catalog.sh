#!/usr/bin/env bash
# Refreshes the Edge and Chrome policy catalogs of the browser module from
# the vendors' Group Policy templates (ADMX with English and Dutch ADML).
# Needs curl, unzip, cabextract, python3 and Go. Run from the repository.
set -euo pipefail
out=internal/browsercatalog/data
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

# Chrome: one zip with every language.
curl -fsSL -o "$work/chrome.zip" https://dl.google.com/dl/edgedl/chrome/policy/policy_templates.zip
unzip -q -o "$work/chrome.zip" VERSION windows/admx/chrome.admx windows/admx/en-US/chrome.adml windows/admx/nl-NL/chrome.adml -d "$work/chrome"
chrome_version=$(awk -F= '{v[$1]=$2} END {print v["MAJOR"]"."v["MINOR"]"."v["BUILD"]"."v["PATCH"]}' "$work/chrome/VERSION")
go run ./tools/browsercatalog -browser chrome -version "$chrome_version" \
  -admx "$work/chrome/windows/admx/chrome.admx" \
  -en "$work/chrome/windows/admx/en-US/chrome.adml" -nl "$work/chrome/windows/admx/nl-NL/chrome.adml" \
  -out "$out/chrome.json.gz"

# Edge: the templates of the current stable version, as a cab with a zip.
read -r edge_version edge_url < <(curl -fsSL "https://edgeupdates.microsoft.com/api/products?view=enterprise" | python3 -c '
import json, sys
d = json.load(sys.stdin)
stable = next(p for p in d if p["Product"] == "Stable")["Releases"][0]["ProductVersion"].split(".")[0]
for r in next(p for p in d if p["Product"] == "Policy")["Releases"]:
    if r["ProductVersion"].split(".")[0] == stable:
        print(r["ProductVersion"], r["Artifacts"][0]["Location"])
        break
')
curl -fsSL -o "$work/edge.cab" "$edge_url"
mkdir -p "$work/edge"
cabextract -q -d "$work/edge" "$work/edge.cab" || true
unzip -q -o "$work/edge/MicrosoftEdgePolicyTemplates.zip" windows/admx/msedge.admx windows/admx/en-US/msedge.adml windows/admx/nl-NL/msedge.adml -d "$work/edge"
go run ./tools/browsercatalog -browser edge -version "$edge_version" \
  -admx "$work/edge/windows/admx/msedge.admx" \
  -en "$work/edge/windows/admx/en-US/msedge.adml" -nl "$work/edge/windows/admx/nl-NL/msedge.adml" \
  -out "$out/edge.json.gz"
