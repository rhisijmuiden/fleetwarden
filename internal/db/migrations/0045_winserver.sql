-- Windows Server management: the last report of every server (roles and
-- features, pending restart), role and feature changes, and the services
-- the agent watches.

CREATE TABLE server_reports (
    device_id      uuid PRIMARY KEY REFERENCES devices (id) ON DELETE CASCADE,
    collected_at   timestamptz NOT NULL,
    received_at    timestamptz NOT NULL DEFAULT now(),
    -- Display names of the installed roles, for the overview.
    roles          text[] NOT NULL DEFAULT '{}',
    features       integer NOT NULL DEFAULT 0, -- installed roles, role services and features
    pending_reboot boolean NOT NULL DEFAULT false,
    report         jsonb NOT NULL
);

CREATE TABLE server_actions (
    id               bigserial PRIMARY KEY,
    device_id        uuid NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
    action           text NOT NULL CHECK (action IN ('features.install', 'features.remove')),
    names            text[] NOT NULL,
    management_tools boolean NOT NULL DEFAULT false,
    restart          boolean NOT NULL DEFAULT false,
    state            text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'completed', 'failed')),
    message          text NOT NULL DEFAULT '',
    restart_needed   boolean NOT NULL DEFAULT false,
    requested_by     text NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    finished_at      timestamptz
);

CREATE INDEX server_actions_device ON server_actions (device_id, created_at DESC);

CREATE TABLE server_watched_services (
    device_id    uuid NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
    name         text NOT NULL,
    restart      boolean NOT NULL DEFAULT true,
    display_name text NOT NULL DEFAULT '',
    -- Last known state: running, stopped, failed, restart_failed, missing
    -- or empty before the first report.
    state        text NOT NULL DEFAULT '',
    last_event   text NOT NULL DEFAULT '',
    last_message text NOT NULL DEFAULT '',
    changed_at   timestamptz,
    PRIMARY KEY (device_id, name)
);

-- Alerts for watched services that are down.
ALTER TABLE alert_rules DROP CONSTRAINT alert_rules_kind_check;
ALTER TABLE alert_rules ADD CONSTRAINT alert_rules_kind_check
    CHECK (kind IN ('offline', 'disk', 'warranty', 'threat', 'antivirus', 'firewall', 'encryption', 'service'));

INSERT INTO alert_rules (name, enabled, kind, threshold, device_kinds) VALUES
    ('Watched service down', true, 'service', 0, '{}');
