-- Microsoft Intune integration (part 1): devices imported from Intune
-- (managedDevices) and Windows Autopilot, one row per serial number.
--
-- The FleetWarden device a row belongs to is not stored: it is joined on the
-- normalized serial number when read, so a device that enrols or reports a
-- new serial number is matched at once instead of at the next sync.

-- intune_serial_key is the serial number in the form used for matching:
-- ASCII whitespace trimmed, ASCII upper case, and '' for the placeholders
-- firmware reports instead of a serial. It mirrors intune.NormalSerial
-- (tested to give the same result). Only ASCII is folded so the result does
-- not depend on the database locale, as an index expression must not.
CREATE FUNCTION intune_serial_key(s text) RETURNS text
    LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
    RETURN CASE
        WHEN upper(btrim(s, E' \t\n\x0b\f\r') COLLATE "C") IN ('', '0', 'DEFAULT STRING', 'TO BE FILLED BY O.E.M.', 'SYSTEM SERIAL NUMBER') THEN ''
        ELSE upper(btrim(s, E' \t\n\x0b\f\r') COLLATE "C")
    END;

CREATE TABLE intune_devices (
    id                  bigserial PRIMARY KEY,
    -- intune_serial_key(serial), or intune:<id> / autopilot:<id> when the
    -- serial number is a placeholder (never equal to a device's key, which is
    -- upper case).
    serial_key          text NOT NULL UNIQUE,
    serial              text NOT NULL DEFAULT '',
    intune_id           text NOT NULL DEFAULT '',
    autopilot_id        text NOT NULL DEFAULT '',
    azure_ad_device_id  text NOT NULL DEFAULT '',
    device_name         text NOT NULL DEFAULT '',
    manufacturer        text NOT NULL DEFAULT '',
    model               text NOT NULL DEFAULT '',
    os_version          text NOT NULL DEFAULT '',
    compliance_state    text NOT NULL DEFAULT '',
    management_agent    text NOT NULL DEFAULT '',
    user_principal_name text NOT NULL DEFAULT '',
    last_sync_at        timestamptz,
    enrolled_at         timestamptz,
    group_tag           text NOT NULL DEFAULT '',
    enrollment_state    text NOT NULL DEFAULT '',
    -- When a sync last changed the row (unchanged rows are not rewritten).
    updated_at          timestamptz NOT NULL DEFAULT now()
);

-- Matching looks devices up by their key, most recently seen first. Only
-- serial changes update this index, so heartbeats (last_seen_at) stay HOT
-- updates.
CREATE INDEX devices_intune_serial ON devices (intune_serial_key(serial)) WHERE intune_serial_key(serial) <> '';
