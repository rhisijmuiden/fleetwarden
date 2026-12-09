-- Device management, part 2: BIOS settings per device group.
--
-- A group lists the BIOS settings its devices should have, per vendor
-- (the setting names differ between Dell, HP and Lenovo). FleetWarden shows
-- which devices differ and, when the group asks for it, changes them with
-- the BIOS administrator password it keeps.

CREATE TABLE bios_setting_rules (
    group_id bigint NOT NULL REFERENCES device_groups (id) ON DELETE CASCADE,
    vendor   text NOT NULL CHECK (vendor IN ('dell', 'hp', 'lenovo')),
    name     text NOT NULL,
    value    text NOT NULL,
    PRIMARY KEY (group_id, vendor, name)
);

-- settings_repair: change devices whose settings differ automatically.
ALTER TABLE bios_policies ADD COLUMN settings_repair boolean NOT NULL DEFAULT false;

-- Settings actions carry the changes and the outcome per setting.
ALTER TABLE bios_actions DROP CONSTRAINT bios_actions_action_check;
ALTER TABLE bios_actions ADD CONSTRAINT bios_actions_action_check
    CHECK (action IN ('lock', 'rotate', 'unlock', 'takeover', 'settings'));
ALTER TABLE bios_actions ADD COLUMN settings jsonb NOT NULL DEFAULT '[]';
ALTER TABLE bios_actions ADD COLUMN results jsonb NOT NULL DEFAULT '[]';
