-- Endpoint Management policies can target one kind of device: every
-- device (''), only workstations or only servers. The kind is copied to the
-- configurations of the policy, so agents only get them on devices of that
-- kind. Configurations made by hand keep '' and reach every device.

ALTER TABLE endpoint_policies
    ADD COLUMN device_kind text NOT NULL DEFAULT '' CHECK (device_kind IN ('', 'workstation', 'server'));

ALTER TABLE configurations
    ADD COLUMN device_kind text NOT NULL DEFAULT '' CHECK (device_kind IN ('', 'workstation', 'server'));
