# Device groups and the endpoint list

*Nederlands: [groups.nl.md](groups.nl.md)*

Every device is in exactly one **static group**. That group decides who may
see the device (role scope), its update ring, agent channel, maintenance
window, remote-control consent and scan intervals, and new devices enroll
into it. On top of that a device is a member of every **dynamic group**
whose rules it matches. Everything that targets device groups
(configurations and profiles, endpoint policies, browser profiles, software
deployments and sets, self-service, alerts, reports and the other modules)
accepts dynamic groups as well.

## Dynamic groups

**Devices > Groups > New group**, then choose **Dynamic** and add rules.
**Preview** shows how many of your devices match and a sample of them before
you save.

- Match **all** conditions or **any** condition; 1 to 20 conditions.
- Fields: subnet (any local address or the address the device connects
  from), local IP, remote IP, platform (windows, linux, macos), kind
  (workstation, server, hypervisor), OS name, OS version, OS build, host
  name, domain, domain joined (true/false), OU, manufacturer, model, logged-in
  user and agent version.
- Operators:
  - *in* / *not in* for subnet, local IP and remote IP: one or more CIDRs or
    addresses, separated by commas (IPv4 and IPv6), for example
    `10.1.2.0/24, 192.168.10.5`.
  - *equals*, *not equals*, *contains*, *does not contain*, *starts with*,
    *ends with* (not case-sensitive) and *regex* (RE2 syntax, at most 200
    characters).
  - *version ≥, ≤, >, <, =* compare dotted versions part by part as numbers:
    `10.0.22631` is newer than `10.0.19045` and build `22631.4460` is newer
    than `22631.982`. A device without the value never matches.

Examples: "all Windows 11 workstations" (platform equals windows, kind equals
workstation, OS build version ≥ 22000); "branch Utrecht" (subnet in
`10.20.0.0/16`); "old agents" (agent version < 1.4).

Memberships follow the devices: they are worked out again after every
inventory, when a device's addresses change, after enrollment and after a
move, for all devices a few seconds after a dynamic group is saved or
deleted, and every 15 minutes as a safety net. Devices that join or leave a
group get their configurations straight away; the changes are written to the
audit log (`group.membership`).

Rules of dynamic groups:

- Devices cannot be moved into a dynamic group and enrollment tokens cannot
  point at one: the static group always stays the home of a device.
- A static group can only become dynamic when it has no devices and no
  enrollment tokens that can still be used.
- Update ring, channel, window, consent and scan intervals belong to the
  static group; a dynamic group ignores them. A dynamic group may have a
  **patch policy**: when a device matches several dynamic groups with a patch
  policy, the one with the lowest **rule priority** wins (then the oldest
  group). Without one the static group's patch policy applies.
- Deleting a dynamic group takes it out of every policy, profile and
  deployment that targets it. The devices stay where they are.
- Role scope keeps working on static groups only: a scope can hold static
  groups only, so scoped users cannot target dynamic groups.
- Most rule fields (hostname, OS, build, local IPs, OU, model, user) are
  reported by the agent itself. A compromised endpoint can fake them and join
  a dynamic group. For groups that carry sensitive configurations or scripts,
  use **remote IP** (seen by the server) or a static group instead.

## Endpoint list filters

The endpoint list filters on group (static or dynamic member), platform,
status, installed software, kind, OS name, OS build and OS version (starts
with), subnet (CIDR, local or remote address), domain joined, manufacturer
and model, and sorts on every column (status puts online devices first, IP
sorts as addresses). The filter menus offer the values that occur, with
counts, including the /24 networks of the devices' local IPv4 addresses.

**Export CSV** downloads the filtered list (or the selected devices). Cells
that start with `=`, `+`, `-` or `@` get a leading `'` so spreadsheets do not
run them as formulas.

## Bulk actions

Select devices (up to 5,000) and choose:

- **Refresh inventory** (online devices).
- **Scan for updates** (patch management on).
- **Apply configurations** (configurations module on).
- **Move to group**: a static group.
- **Assign policy**: add an endpoint policy, configuration profile, browser
  profile or software set to the static groups of the selected devices, or
  to a group you pick (static or dynamic). Policies always target groups, so
  the dialog first shows how many devices will get it, including devices you
  did not select. You need the permission of that module.
- **Restart / shut down / wake** use power management as before.

Only devices within your scope are touched; the result shows how many were
done, skipped and offline.

## API

- `GET /api/v1/groups` returns `dynamic`, `rules` and `rulePriority`;
  `POST`/`PUT /api/v1/groups` accept `rules` (`{"match":"all","conditions":[{"field":"subnet","op":"in","value":"10.1.2.0/24"}]}`)
  and `rulePriority`. Invalid rules: 400 `invalid_rules` with a `detail`.
- `POST /api/v1/groups/rules/preview` `{rules}` → `{count, sample}`.
- `GET /api/v1/devices` filters: `group, platform, status, software, search,
  kind, osName, osBuild, osVersion, subnet, domainJoined, manufacturer, model`;
  `sort` and `dir`; `limit` (at most 1,000) and `offset`.
- `GET /api/v1/devices/facets`, `GET /api/v1/devices/export.csv` (same
  filters plus `ids`; `POST` with `{ids, filters}` for a large selection),
  `POST /api/v1/devices/bulk`,
  `POST /api/v1/devices/assign-policy` (`dryRun: true` only counts).
