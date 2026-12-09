-- Windows Update takeover: what the last scan saw besides the missing updates.
ALTER TABLE devices
	ADD COLUMN patch_os_build text NOT NULL DEFAULT '',
	ADD COLUMN patch_os_version text NOT NULL DEFAULT '',
	ADD COLUMN patch_conflicts text[] NOT NULL DEFAULT '{}';
