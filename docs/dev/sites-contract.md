# Sites, subnets and satellite servers: design contract

Asked by Reinder on 2026-12-15. This file is the contract between the
backend (Go) and the web interface. Both sides build against it.

## Idea

A **site** is a physical location with its own local subnets, for example
"Head office" `10.0.0.0/16` and "Branch Amsterdam" `10.1.0.0/16`. Exactly
one site may be marked as the **server location**: the network the
management server itself is on.

A **satellite server** is the existing distribution server, grown up. It
still caches software, drivers, Windows Update files and agent packages
(unchanged sync, unchanged bandwidth cap on what it downloads from the main
server). New: it is also the **contact point** for the agents at its site.
It keeps one outbound tunnel open to the main server; agents at the site
connect to the satellite, and the satellite relays their traffic (the agent
WebSocket, remote control and terminal sockets, inventory, downloads that it
does not cache) through that tunnel. The main server never connects to those
clients itself.

Fallback (Reinder's choice, decision card 2026-12-15): when a satellite is
down, its agents automatically use the main server's normal addresses
(external URL, then gateways) and return to the satellite once it is back.
There is no "strict" mode.

## Matching

- A device's addresses are its local IPs (inventory) and its remote IP as
  the server sees it.
- Local IPs win: the most specific prefix over all sites that contains one of
  the local IPs decides. Only when no local IP matches is the remote IP used.
- No match: `siteId = null` ("Unknown site"), the device keeps today's
  behaviour (direct, gateways, group-based distribution servers).
- The site is recomputed on every heartbeat/inventory (cached site list in
  memory, invalidated on any site change) and for all devices after a site
  change.

## Which address an agent uses

Per device (no longer one broadcast list):

1. Online satellites of the device's site that have relay on (most recently
   seen first, at most 3), each with its pinned certificate SHA-256.
2. Then the existing list: external URL, then enabled gateways.

A device on the server-location site or on a site without satellites gets
only step 2 (as today). Group-assigned distribution servers (existing
feature) stay download caches only; they never become a device's contact
point.

Download caches (`agent.distribution`): satellites of the device's site first,
then the existing network/group matching.

## Database: migration `0059_sites.sql`

```sql
CREATE TABLE sites (
    id               bigserial PRIMARY KEY,
    name             text NOT NULL,
    description      text NOT NULL DEFAULT '',
    subnets          text[] NOT NULL DEFAULT '{}',   -- normalized CIDRs
    server_location  boolean NOT NULL DEFAULT false, -- at most one
    created_by       text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX sites_name ON sites (lower(name));
CREATE UNIQUE INDEX sites_server_location ON sites (server_location) WHERE server_location;

ALTER TABLE distribution_servers
    ADD COLUMN site_id bigint REFERENCES sites (id) ON DELETE SET NULL,
    ADD COLUMN relay   boolean NOT NULL DEFAULT true;

ALTER TABLE devices
    ADD COLUMN site_id              bigint REFERENCES sites (id) ON DELETE SET NULL,
    ADD COLUMN via_distribution_id  bigint REFERENCES distribution_servers (id) ON DELETE SET NULL;
CREATE INDEX devices_site ON devices (site_id);
```

Data migration in the same file: every existing distribution server with
networks gets a site named after it (suffix " (site)" if the name is taken)
holding those networks, and `site_id` set. The `networks` column stays as
"extra networks" for download-cache matching only.

`via_distribution_id` is set when the agent's WebSocket session comes in
through a satellite tunnel and cleared when it comes in directly. Gateways
are already known per session (`gatewayFrom`); expose that too.

## API (all under `/api/v1`, permission `settings.manage` unless noted)

### Sites

`GET /sites` -> 200

```json
{
  "sites": [
    {
      "id": 1, "name": "Head office", "description": "", "subnets": ["10.0.0.0/16"],
      "serverLocation": true, "devices": 412,
      "satellites": [{ "id": 3, "name": "sat-ams", "state": "online" }],
      "createdBy": "admin", "createdAt": "...", "updatedAt": "..."
    }
  ],
  "unassignedDevices": 17
}
```

`state` is the distribution server state: `pending|online|offline|disabled`.

`POST /sites` body `{ "name", "description", "subnets": [], "serverLocation": false }`
-> 201 site object. `PUT /sites/{id}` same body -> 200 site object.
`DELETE /sites/{id}` -> 204 (satellites and devices keep working, their
`site_id` becomes null).

Errors (`{"error": code}`): 400 `invalid_name`, 400 `invalid_subnet`
(bad CIDR or more than 50), 409 `name_taken`, 409 `subnet_in_use` (the exact
same prefix is already on another site; overlapping prefixes are allowed,
most specific wins), 404 `not_found`.

`POST /sites/preview` body `{ "id": 0, "subnets": [] }` -> 200
`{ "devices": 12, "moves": 3, "sample": [{ "id", "hostname", "ip", "fromSite": "Branch" }] }`:
how many devices would be on this site with these subnets, how many of them
come from another site, up to 10 examples. Used live in the edit dialog.

### Satellite servers (existing `/distribution` endpoints)

Request body gains `"siteId": number|null` and `"relay": boolean` (default
true). Response objects gain `siteId`, `siteName`, `relay` and `tunnel`:

```json
"tunnel": { "connected": true, "since": "...", "agents": 37, "sockets": 41, "requests": 1290 }
```

`agents` = agent sessions currently connected through this satellite.
Bandwidth stays `bandwidthKbps` (0 = unlimited) and means: the most the
satellite may download from the main server per second. The UI shows and
edits it in Mbit/s.

### Devices

`GET /devices` and `GET /devices/{id}` objects gain:

```json
"siteId": 2, "siteName": "Branch Amsterdam",
"managedBy": { "kind": "satellite", "id": 3, "name": "sat-ams" }
```

`managedBy.kind`: `server` (direct to the main server), `satellite`,
`gateway`; `null` when the device is offline. `GET /devices` accepts
`site=<id>` and `site=none`. (The endpoint-list thread owns the list columns;
this thread adds the fields, the filter, and a Site + Managed by column.)

## Agent protocol

`agentproto.Endpoints` gains `Pins map[string]string` (endpoint URL ->
lowercase hex SHA-256 of the leaf certificate). For a pinned endpoint the
agent accepts the TLS certificate when its SHA-256 matches the pin
(self-signed satellites); otherwise normal CA verification applies. The
session handshake still checks the server's Ed25519 key pinned at
enrollment, so a satellite only relays and can never impersonate the server.
A relay answering 503 (`server_unavailable`, tunnel down) counts as
"not reachable" so the agent moves on to the next address.

## Satellite <-> main server tunnel

- Satellite dials `GET /agent/v1/dist/tunnel` (WebSocket over the same URL
  the agents use, so it passes the reverse proxy and gateways), signed with
  its Ed25519 key, the signature both in the header and in `?auth=` (Zoraxy
  drops custom headers on WebSocket upgrades).
- yamux over the WebSocket. The satellite opens one stream per relayed agent
  request; the main server serves them with its normal agent handler, only
  `/agent/` paths, never `/agent/v1/dist/`. Client IP = `X-Forwarded-For`
  set by the satellite (trusted: the tunnel is authenticated).
- One tunnel per satellite; a new one replaces the old.
- Only when the satellite is enabled and relay is on.

## UI

- New admin page **Sites** (`/admin/sites`, left menu under Admin next to
  Satellite servers): list with name, subnets, server-location badge,
  satellites with state, device count; create/edit dialog with live
  preview; "Unknown site: N devices" hint.
- **Distribution servers** page is renamed **Satellite servers**
  (NL: Satellietservers), same route `/admin/distribution`: site select,
  relay switch ("Contact point for agents at this site"), tunnel state and
  agent count per server, bandwidth in Mbit/s.
- Device detail: Site and Managed by.
- Device list: Site and Managed by columns, site filter.
- All text EN + NL.
