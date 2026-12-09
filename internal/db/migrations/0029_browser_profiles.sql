-- Browser module: profiles with Chrome or Edge policies (any policy of the
-- Group Policy templates, mandatory or recommended), assigned to device
-- groups. Agents apply them with the configurations and report a state per
-- profile.

CREATE TABLE browser_profiles (
    id          bigserial PRIMARY KEY,
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    browser     text NOT NULL CHECK (browser IN ('chrome', 'edge')),
    -- {"PolicyName": {"value": ..., "level": "mandatory" | "recommended"}}
    policies    jsonb NOT NULL DEFAULT '{}',
    enabled     boolean NOT NULL DEFAULT true,
    group_ids   bigint[] NOT NULL DEFAULT '{}',
    -- Lower applies first; a later profile wins when two set a policy.
    priority    integer NOT NULL DEFAULT 100,
    revision    integer NOT NULL DEFAULT 1,
    created_by  text NOT NULL DEFAULT '',
    updated_by  text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX browser_profiles_name ON browser_profiles (lower(name));
CREATE INDEX browser_profiles_groups ON browser_profiles USING gin (group_ids);

CREATE TABLE device_browser_profiles (
    device_id      uuid NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
    profile_id     bigint NOT NULL REFERENCES browser_profiles (id) ON DELETE CASCADE,
    revision       integer NOT NULL DEFAULT 0,
    state          text NOT NULL DEFAULT 'pending',
    message        text NOT NULL DEFAULT '',
    repaired_total integer NOT NULL DEFAULT 0,
    repaired_at    timestamptz,
    applied_at     timestamptz,
    reported_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (device_id, profile_id)
);
CREATE INDEX device_browser_profiles_profile ON device_browser_profiles (profile_id);
