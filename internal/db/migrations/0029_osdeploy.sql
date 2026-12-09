-- OS deployment: install Windows from a FleetWarden boot medium.
--
-- An administrator uploads a Windows ISO (osd_sources). The server takes
-- WinPE (boot.wim) and the install images from it, builds boot media
-- (osd_media) that carry the server address and a boot key, and keeps
-- install profiles (osd_profiles), driver packages (osd_drivers) and
-- machines registered in advance by MAC address, serial number or UUID
-- (osd_registrations). Every machine that boots a medium is a deployment
-- (osd_deployments).

CREATE TABLE osd_sources (
    id          bigserial PRIMARY KEY,
    name        text NOT NULL,
    file_name   text NOT NULL DEFAULT '',
    state       text NOT NULL DEFAULT 'importing' CHECK (state IN ('importing', 'ready', 'failed')),
    error       text NOT NULL DEFAULT '',
    -- install.wim or install.esd, inside DataDir/osdeploy/sources/<id>/
    image_file  text NOT NULL DEFAULT '',
    image_size  bigint NOT NULL DEFAULT 0,
    image_sha256 text NOT NULL DEFAULT '',
    editions    jsonb NOT NULL DEFAULT '[]',
    arch        text NOT NULL DEFAULT '',
    build       text NOT NULL DEFAULT '',
    created_by  text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE osd_drivers (
    id           bigserial PRIMARY KEY,
    name         text NOT NULL,
    -- pe: loaded in WinPE (network, storage); os: injected into Windows.
    usage        text NOT NULL CHECK (usage IN ('pe', 'os')),
    manufacturer text NOT NULL DEFAULT '', -- empty: any
    model        text NOT NULL DEFAULT '', -- empty: any; * wildcards allowed
    file_name    text NOT NULL,
    sha256       text NOT NULL,
    size         bigint NOT NULL,
    notes        text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE osd_profiles (
    id                bigserial PRIMARY KEY,
    name              text NOT NULL UNIQUE,
    description       text NOT NULL DEFAULT '',
    source_id         bigint NOT NULL REFERENCES osd_sources (id) ON DELETE RESTRICT,
    image_index       int NOT NULL,
    group_id          bigint REFERENCES device_groups (id) ON DELETE SET NULL,
    hostname_template text NOT NULL DEFAULT '',
    ui_language       text NOT NULL DEFAULT 'en-US',
    user_locale       text NOT NULL DEFAULT 'nl-NL',
    input_locale      text NOT NULL DEFAULT '0409:00020409',
    time_zone         text NOT NULL DEFAULT 'W. Europe Standard Time',
    join_type         text NOT NULL DEFAULT 'workgroup' CHECK (join_type IN ('workgroup', 'domain')),
    workgroup         text NOT NULL DEFAULT 'WORKGROUP',
    domain            text NOT NULL DEFAULT '',
    domain_ou         text NOT NULL DEFAULT '',
    domain_user       text NOT NULL DEFAULT '',
    domain_password_enc text NOT NULL DEFAULT '',
    admin_user        text NOT NULL DEFAULT 'fwadmin',
    -- random: a new password per machine, kept encrypted on the deployment.
    admin_password_mode text NOT NULL DEFAULT 'random' CHECK (admin_password_mode IN ('random', 'fixed')),
    admin_password_enc text NOT NULL DEFAULT '',
    product_key_enc   text NOT NULL DEFAULT '',
    organization      text NOT NULL DEFAULT '',
    driver_ids        bigint[] NOT NULL DEFAULT '{}',
    in_wizard         boolean NOT NULL DEFAULT true,
    -- Windows Server roles and features to install once the agent enrolled.
    server_features   text[] NOT NULL DEFAULT '{}',
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE osd_media (
    id           bigserial PRIMARY KEY,
    name         text NOT NULL,
    source_id    bigint REFERENCES osd_sources (id) ON DELETE SET NULL,
    key_hash     bytea NOT NULL UNIQUE,
    key_prefix   text NOT NULL,
    -- The key is kept encrypted so the medium can be built again.
    key_enc      text NOT NULL,
    server_url   text NOT NULL,
    auto_approve boolean NOT NULL DEFAULT false,
    wizard       boolean NOT NULL DEFAULT true,
    -- Registered machines install without approval (the point of
    -- registering them); off makes every machine wait for a technician.
    trust_registrations boolean NOT NULL DEFAULT true,
    -- Offer a command prompt on the client's error screen.
    allow_shell  boolean NOT NULL DEFAULT false,
    ca_pem       text NOT NULL DEFAULT '',
    driver_ids   bigint[] NOT NULL DEFAULT '{}',
    state        text NOT NULL DEFAULT 'building' CHECK (state IN ('building', 'ready', 'failed')),
    error        text NOT NULL DEFAULT '',
    iso_size     bigint NOT NULL DEFAULT 0,
    iso_sha256   text NOT NULL DEFAULT '',
    created_by   text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    built_at     timestamptz,
    expires_at   timestamptz,
    revoked_at   timestamptz,
    last_used_at timestamptz
);

CREATE TABLE osd_registrations (
    id          bigserial PRIMARY KEY,
    mac         text NOT NULL DEFAULT '',
    serial      text NOT NULL DEFAULT '',
    uuid        text NOT NULL DEFAULT '',
    hostname    text NOT NULL,
    profile_id  bigint NOT NULL REFERENCES osd_profiles (id) ON DELETE CASCADE,
    group_id    bigint REFERENCES device_groups (id) ON DELETE SET NULL,
    driver_ids  bigint[] NOT NULL DEFAULT '{}',
    notes       text NOT NULL DEFAULT '',
    -- Once: the registration is used up by a completed install.
    once        boolean NOT NULL DEFAULT false,
    used_at     timestamptz,
    created_by  text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    CHECK (mac <> '' OR serial <> '' OR uuid <> '')
);
CREATE UNIQUE INDEX osd_registrations_mac ON osd_registrations (mac) WHERE mac <> '';
CREATE UNIQUE INDEX osd_registrations_serial ON osd_registrations (lower(serial)) WHERE serial <> '';
CREATE UNIQUE INDEX osd_registrations_uuid ON osd_registrations (uuid) WHERE uuid <> '';

CREATE TABLE osd_deployments (
    id              text PRIMARY KEY,
    media_id        bigint REFERENCES osd_media (id) ON DELETE SET NULL,
    registration_id bigint REFERENCES osd_registrations (id) ON DELETE SET NULL,
    session_hash    bytea NOT NULL UNIQUE,
    code            text NOT NULL,
    state           text NOT NULL CHECK (state IN ('wizard', 'pending', 'approved', 'installing', 'rebooting',
                                                   'completed', 'failed', 'rejected', 'canceled')),
    hardware        jsonb NOT NULL DEFAULT '{}',
    mac             text NOT NULL DEFAULT '',
    serial          text NOT NULL DEFAULT '',
    uuid            text NOT NULL DEFAULT '',
    manufacturer    text NOT NULL DEFAULT '',
    model           text NOT NULL DEFAULT '',
    hostname        text NOT NULL DEFAULT '',
    profile_id      bigint REFERENCES osd_profiles (id) ON DELETE SET NULL,
    profile_name    text NOT NULL DEFAULT '',
    group_id        bigint REFERENCES device_groups (id) ON DELETE SET NULL,
    disk            int NOT NULL DEFAULT -1,
    step            text NOT NULL DEFAULT '',
    percent         int NOT NULL DEFAULT 0,
    message         text NOT NULL DEFAULT '',
    error           text NOT NULL DEFAULT '',
    token_id        bigint REFERENCES enrollment_tokens (id) ON DELETE SET NULL,
    device_id       uuid REFERENCES devices (id) ON DELETE SET NULL,
    admin_user      text NOT NULL DEFAULT '',
    admin_password_enc text NOT NULL DEFAULT '',
    approved_by     text NOT NULL DEFAULT '',
    ip              text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    finished_at     timestamptz
);
CREATE INDEX osd_deployments_created ON osd_deployments (created_at DESC);
CREATE INDEX osd_deployments_token ON osd_deployments (token_id) WHERE token_id IS NOT NULL;
