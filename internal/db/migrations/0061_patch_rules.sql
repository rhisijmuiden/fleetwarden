-- Patch rules per policy (patch group): continuous installs of updates that
-- need no restart, a monthly schedule after Patch Tuesday, a fixed weekly
-- restart, exclusions and the optional wait for test devices.
ALTER TABLE patch_policies ADD COLUMN rules jsonb NOT NULL DEFAULT '{}';

-- Jobs started outside the window: continuous installs and scheduled restarts.
ALTER TABLE patch_runs DROP CONSTRAINT patch_runs_trigger_check;
ALTER TABLE patch_runs ADD CONSTRAINT patch_runs_trigger_check
    CHECK (trigger IN ('window', 'manual', 'selfservice', 'continuous', 'reboot'));
