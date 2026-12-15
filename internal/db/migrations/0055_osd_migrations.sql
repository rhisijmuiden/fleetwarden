-- OS deployment: profile migration. Before a machine is installed again, the
-- agent copies the main user's profile (files and AppData, and the user's
-- registry hive) to the server; after the new Windows enrolled, the new
-- agent puts it back. The copy is a zstd-compressed tar stream, kept
-- encrypted in DataDir/osdeploy/migrations/<id>/ (outside the backup) and
-- removed some days after the restore.

CREATE TABLE osd_migrations (
    id                bigserial PRIMARY KEY,
    -- The machine the profile comes from and the one it goes to. They are
    -- the same machine for a reinstall, but a new device record: the new
    -- Windows enrolls with a new key.
    source_device_id  uuid REFERENCES devices (id) ON DELETE SET NULL,
    target_device_id  uuid REFERENCES devices (id) ON DELETE SET NULL,
    registration_id   bigint REFERENCES osd_registrations (id) ON DELETE SET NULL,
    deployment_id     text REFERENCES osd_deployments (id) ON DELETE SET NULL,
    hostname          text NOT NULL DEFAULT '',
    serial            text NOT NULL DEFAULT '',
    -- The user, as the source agent found it. Empty user_sid on a new
    -- migration: the agent picks the main user.
    user_sid          text NOT NULL DEFAULT '',
    user_name         text NOT NULL DEFAULT '', -- DOMAIN\user, AzureAD\user or user
    account_type      text NOT NULL DEFAULT '' CHECK (account_type IN ('', 'local', 'domain', 'entra')),
    was_admin         boolean NOT NULL DEFAULT false,
    -- MigrationOptions (agentproto) as JSON.
    options           jsonb NOT NULL DEFAULT '{}',
    state             text NOT NULL CHECK (state IN ('capture_queued', 'capturing', 'captured', 'capture_failed',
                                                     'restore_queued', 'restore_waiting', 'restoring', 'restored',
                                                     'restore_failed', 'canceled', 'expired')),
    message           text NOT NULL DEFAULT '',
    -- Plain size of the stream and what arrived or went out of it.
    size              bigint NOT NULL DEFAULT 0,
    bytes_done        bigint NOT NULL DEFAULT 0,
    files             int NOT NULL DEFAULT 0,
    files_done        int NOT NULL DEFAULT 0,
    -- Counts of what the capture left out: cloud-only files, locked files,
    -- excluded caches, files over the size limit.
    skipped           jsonb NOT NULL DEFAULT '{}',
    sha256            text NOT NULL DEFAULT '',
    -- The data key that encrypts the chunks, sealed with the server key.
    data_key_enc      text NOT NULL DEFAULT '',
    -- A local account made again on the new Windows gets a one-time
    -- password, which the technician reads like the admin password.
    temp_password_enc text NOT NULL DEFAULT '',
    created_by        text NOT NULL DEFAULT '',
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    captured_at       timestamptz,
    restored_at       timestamptz,
    -- The data is deleted after this time; the row stays for the history.
    expires_at        timestamptz,
    purged_at         timestamptz
);
CREATE INDEX osd_migrations_created ON osd_migrations (created_at DESC);
CREATE INDEX osd_migrations_source ON osd_migrations (source_device_id) WHERE source_device_id IS NOT NULL;
CREATE INDEX osd_migrations_target ON osd_migrations (target_device_id) WHERE target_device_id IS NOT NULL;
-- One open migration per registration: the deployment waits for it.
CREATE UNIQUE INDEX osd_migrations_open_registration ON osd_migrations (registration_id)
    WHERE registration_id IS NOT NULL AND state IN ('capture_queued', 'capturing', 'captured', 'capture_failed');
-- The deployment list joins the newest migration of each deployment, and
-- deleting a deployment or registration sets these to NULL.
CREATE INDEX osd_migrations_deployment ON osd_migrations (deployment_id, id DESC) WHERE deployment_id IS NOT NULL;
CREATE INDEX osd_migrations_registration ON osd_migrations (registration_id) WHERE registration_id IS NOT NULL;
