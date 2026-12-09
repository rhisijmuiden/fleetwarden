-- Device management: the BIOS of Dell, HP and Lenovo business devices.
--
-- Agents report which BIOS management interface the device has, whether a
-- BIOS administrator password is set and the BIOS settings. FleetWarden
-- sets, changes and removes the administrator password, by hand or by the
-- policy of the device group: none (leave alone), unique (a random password
-- per device), shared (one password for the group) or open (remove the
-- passwords FleetWarden knows).

CREATE TABLE device_bios (
    device_id        uuid PRIMARY KEY REFERENCES devices (id) ON DELETE CASCADE,
    collected_at     timestamptz NOT NULL,
    received_at      timestamptz NOT NULL DEFAULT now(),
    vendor           text NOT NULL DEFAULT '',
    interface        text NOT NULL DEFAULT '', -- dell-wmi, hp-wmi, lenovo-wmi or '' (none)
    admin_password   boolean,
    poweron_password boolean,
    can_set_first    boolean NOT NULL DEFAULT false,
    settings         int NOT NULL DEFAULT 0,
    report           jsonb NOT NULL
);

-- The password policy of a device group. The shared password is sealed with
-- the server's secret key; shared_version goes up every time it changes, so
-- devices that still have the old one get the new one.
CREATE TABLE bios_policies (
    group_id        bigint PRIMARY KEY REFERENCES device_groups (id) ON DELETE CASCADE,
    mode            text NOT NULL DEFAULT 'none' CHECK (mode IN ('none', 'unique', 'shared', 'open')),
    shared_password text NOT NULL DEFAULT '',
    shared_version  int NOT NULL DEFAULT 0,
    -- Unique passwords: replace them after this many days (0 = never).
    rotate_days     int NOT NULL DEFAULT 0 CHECK (rotate_days BETWEEN 0 AND 3650),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    updated_by      text NOT NULL DEFAULT ''
);

-- Every BIOS administrator password FleetWarden set or was told, sealed.
-- pending: sent to the device, not confirmed (it may be the one in use when
-- the outcome got lost); active: in use; retired: replaced or removed;
-- failed: the device refused it. Like BitLocker keys, passwords stay when
-- the device is deleted.
CREATE TABLE bios_passwords (
    id             bigserial PRIMARY KEY,
    device_id      uuid REFERENCES devices (id) ON DELETE SET NULL,
    hostname       text NOT NULL,
    serial         text NOT NULL DEFAULT '',
    password       text NOT NULL, -- sealed
    source         text NOT NULL CHECK (source IN ('unique', 'shared', 'entered')),
    -- The device group when the password was stored: a shared password
    -- stays visible to that group's users only, also after the device
    -- moved to another group.
    group_id       bigint REFERENCES device_groups (id) ON DELETE SET NULL,
    shared_version int NOT NULL DEFAULT 0,
    state          text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'active', 'retired', 'failed')),
    created_at     timestamptz NOT NULL DEFAULT now(),
    activated_at   timestamptz,
    retired_at     timestamptz,
    revealed_at    timestamptz,
    revealed_by    text NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX bios_passwords_active ON bios_passwords (device_id) WHERE state = 'active';
CREATE INDEX bios_passwords_device ON bios_passwords (device_id, created_at DESC);
CREATE INDEX bios_passwords_hostname ON bios_passwords (lower(hostname));

-- Password changes: lock (set a first password), rotate (replace it),
-- unlock (remove it) and takeover (an administrator entered the password
-- the device has, FleetWarden replaces it). unknown: the device took the
-- action but its outcome never came back.
CREATE TABLE bios_actions (
    id           bigserial PRIMARY KEY,
    device_id    uuid NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
    action       text NOT NULL CHECK (action IN ('lock', 'rotate', 'unlock', 'takeover')),
    trigger      text NOT NULL DEFAULT 'manual' CHECK (trigger IN ('manual', 'policy')),
    state        text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'completed', 'failed', 'unknown')),
    code         text NOT NULL DEFAULT '',
    message      text NOT NULL DEFAULT '',
    -- The password the action sets (lock, rotate, takeover), the one it
    -- replaces or removes, and for a takeover the one that was entered.
    new_password_id     bigint REFERENCES bios_passwords (id) ON DELETE SET NULL,
    current_password_id bigint REFERENCES bios_passwords (id) ON DELETE SET NULL,
    requested_by text NOT NULL,
    -- How often the action went out. An action sent again (the agent
    -- restarted before its answer arrived) may have run already: a refused
    -- password then means the new one is set, so the outcome is unknown.
    sent_count   int NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now(),
    started_at   timestamptz,
    finished_at  timestamptz
);

CREATE INDEX bios_actions_device ON bios_actions (device_id, created_at DESC);
CREATE UNIQUE INDEX bios_actions_open ON bios_actions (device_id) WHERE state IN ('queued', 'running');
