-- Microsoft Intune integration (part 3): enrollment in Intune, Intune remote
-- actions and policy ownership.

-- The MDM state the agent reports with its inventory (module intune on).
CREATE TABLE device_mdm (
    device_id      uuid PRIMARY KEY REFERENCES devices (id) ON DELETE CASCADE,
    enrolled       boolean NOT NULL DEFAULT false,
    provider       text NOT NULL DEFAULT '',
    upn            text NOT NULL DEFAULT '',
    enrolled_at    timestamptz,
    -- The policy areas with MDM policies on the device.
    policy_areas   text[] NOT NULL DEFAULT '{}',
    -- The policy areas FleetWarden configures on the device (also while
    -- paused for Intune); conflicts are where both meet.
    enforced_areas text[] NOT NULL DEFAULT '{}',
    -- policy_areas ∩ enforced_areas, set on save: the areas that can be a
    -- conflict (the owner setting decides), so the conflict list reads only
    -- the devices that have one (device_mdm_overlap).
    overlap_areas  text[] NOT NULL DEFAULT '{}',
    reported_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX device_mdm_overlap ON device_mdm (device_id) WHERE overlap_areas <> '{}';

-- One enrollment of a device in Intune.
CREATE TABLE intune_enroll_jobs (
    id         bigserial PRIMARY KEY,
    device_id  uuid NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
    method     text NOT NULL CHECK (method IN ('mdm', 'autopilot-reset', 'reinstall')),
    status     text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'enrolled', 'error')),
    step       text NOT NULL DEFAULT '',
    error      text NOT NULL DEFAULT '',
    -- A stable code next to error (agentproto.EnrollErr...), for the UI.
    error_code text NOT NULL DEFAULT '',
    -- reinstall: the OS deployment registration made for it.
    osd_registration_id bigint,
    created_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX intune_enroll_jobs_device ON intune_enroll_jobs (device_id, created_at DESC);
-- The timeout check every five minutes and the job finish look at open
-- jobs only.
CREATE INDEX intune_enroll_jobs_open ON intune_enroll_jobs (created_at) WHERE status IN ('queued', 'running');
-- The job list, newest first (the history only grows).
CREATE INDEX intune_enroll_jobs_created ON intune_enroll_jobs (created_at DESC, id DESC);

-- A stable code next to the status message of a configuration (e.g.
-- "paused_intune:bitlocker"), for the UI to translate.
ALTER TABLE device_configurations ADD COLUMN code text NOT NULL DEFAULT '';
ALTER TABLE device_browser_profiles ADD COLUMN code text NOT NULL DEFAULT '';

-- OS deployment profile option: hand the installed PC to Windows Autopilot
-- (unattend keeps OOBE and makes no local account).
ALTER TABLE osd_profiles ADD COLUMN autopilot_handover boolean NOT NULL DEFAULT false;
