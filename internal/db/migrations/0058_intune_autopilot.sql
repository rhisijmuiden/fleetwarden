-- Microsoft Intune integration (part 2): Windows Autopilot registration.

-- The Autopilot data the agent reads (hardware hash, Windows product ID,
-- Entra device ID). Kept apart from devices so the hash never rides along
-- with a device read; it leaves the server only in the CSV export and in the
-- import posted to Microsoft.
CREATE TABLE device_autopilot (
    device_id         uuid PRIMARY KEY REFERENCES devices (id) ON DELETE CASCADE,
    hardware_hash     text NOT NULL DEFAULT '',
    product_id        text NOT NULL DEFAULT '',
    -- Lower case, '' when the device is not joined to Entra.
    entra_device_id   text NOT NULL DEFAULT '',
    -- When the stored hash was read; a later failed reading keeps it.
    hash_collected_at timestamptz,
    -- Why the last reading had no hash, in plain words ('' after success).
    hash_error        text NOT NULL DEFAULT '',
    reported_at       timestamptz NOT NULL DEFAULT now()
);

-- The user assigned to an Autopilot identity (its userPrincipalName).
ALTER TABLE intune_devices ADD COLUMN assigned_user text NOT NULL DEFAULT '';

-- Matching on the Entra device ID, from both sides.
CREATE INDEX device_autopilot_entra ON device_autopilot (entra_device_id) WHERE entra_device_id <> '';
CREATE INDEX intune_devices_aad ON intune_devices (lower(azure_ad_device_id)) WHERE azure_ad_device_id <> '';
CREATE INDEX intune_devices_autopilot ON intune_devices (autopilot_id) WHERE autopilot_id <> '';

-- One registration of a device in Autopilot through Microsoft Graph.
CREATE TABLE intune_autopilot_imports (
    id            bigserial PRIMARY KEY,
    device_id     uuid NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
    serial        text NOT NULL DEFAULT '',
    group_tag     text NOT NULL DEFAULT '',
    assigned_user text NOT NULL DEFAULT '',
    status        text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'complete', 'error')),
    error         text NOT NULL DEFAULT '',
    error_code    text NOT NULL DEFAULT '',
    -- The importedWindowsAutopilotDeviceIdentity; '' until it was posted.
    graph_id      text NOT NULL DEFAULT '',
    -- Sent as importId: a post whose answer got lost is looked up by it
    -- before it is sent again, so a device is imported once.
    import_id     text NOT NULL DEFAULT gen_random_uuid()::text,
    -- A post was tried (its answer may have been lost).
    post_tried    boolean NOT NULL DEFAULT false,
    created_by    text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX intune_autopilot_imports_device ON intune_autopilot_imports (device_id, created_at DESC);
CREATE INDEX intune_autopilot_imports_pending ON intune_autopilot_imports (created_at) WHERE status = 'pending';

-- The Autopilot group tag per FleetWarden device group, and whether devices
-- of the group are registered automatically.
CREATE TABLE intune_autopilot_group_rules (
    group_id      bigint PRIMARY KEY REFERENCES device_groups (id) ON DELETE CASCADE,
    group_tag     text NOT NULL DEFAULT '',
    auto_register boolean NOT NULL DEFAULT false
);
