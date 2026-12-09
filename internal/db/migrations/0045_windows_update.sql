-- Windows Update takeover: what the last scan saw besides the missing updates.
-- (Numbered 45 so it does not collide with the 0029-0040 migrations other
-- branches are adding at the same time.)
ALTER TABLE devices
	ADD COLUMN patch_os_build text NOT NULL DEFAULT '',
	ADD COLUMN patch_os_version text NOT NULL DEFAULT '',
	ADD COLUMN patch_conflicts text[] NOT NULL DEFAULT '{}';
