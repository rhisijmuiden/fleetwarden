-- What the logged-on user sees (per patch policy, so per group): short
-- notifications when FleetWarden works on the device, a progress screen
-- (window or full screen, optionally locked) while updates install, and the
-- "deadline" reboot policy: the user picks when to restart, up to a maximum,
-- with a warning and a countdown that stays on screen before the restart.
ALTER TABLE patch_policies DROP CONSTRAINT IF EXISTS patch_policies_reboot_check;
ALTER TABLE patch_policies ADD CONSTRAINT patch_policies_reboot_check CHECK (reboot IN ('never', 'automatic', 'prompt', 'deadline'));
ALTER TABLE patch_policies
	ADD COLUMN user_screen jsonb NOT NULL DEFAULT '{"notifyActivity": true, "screen": "window", "lock": "feature",
		"restartMaxHours": 12, "restartWarnMinutes": 30, "restartFinalMinutes": 5}';

-- The progress of a running job and the restart plan the user picked.
ALTER TABLE patch_runs
	ADD COLUMN progress smallint NOT NULL DEFAULT 0 CHECK (progress BETWEEN 0 AND 100),
	ADD COLUMN restart_at timestamptz,
	ADD COLUMN restart_by timestamptz;
