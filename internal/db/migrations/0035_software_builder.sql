-- Software part 1: templates and the package builder. Packages get a
-- download URL source (vendor links that always serve the newest file),
-- script and zip packages, scripts before and after the installer, extra
-- exit codes, detection rules, requirements, dependencies and the packages
-- they replace. Own templates are stored as JSON; built-in templates ship
-- with the server.

ALTER TABLE software_packages DROP CONSTRAINT software_packages_source_check;
ALTER TABLE software_packages ADD CONSTRAINT software_packages_source_check
    CHECK (source IN ('winget', 'upload', 'apt', 'url', 'script'));

ALTER TABLE software_packages
    ADD COLUMN category        text NOT NULL DEFAULT '',
    ADD COLUMN template_key    text NOT NULL DEFAULT '',
    ADD COLUMN download_url    text NOT NULL DEFAULT '',
    ADD COLUMN install_command text NOT NULL DEFAULT '',
    ADD COLUMN script          text NOT NULL DEFAULT '',
    ADD COLUMN pre_script      text NOT NULL DEFAULT '',
    ADD COLUMN post_script     text NOT NULL DEFAULT '',
    ADD COLUMN uninstall_args  text NOT NULL DEFAULT '',
    ADD COLUMN success_codes   integer[] NOT NULL DEFAULT '{}',
    ADD COLUMN reboot_codes    integer[] NOT NULL DEFAULT '{}',
    ADD COLUMN detect_rules    jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN requirements    jsonb NOT NULL DEFAULT '{}',
    -- Packages installed first (in this order) when missing.
    ADD COLUMN dependencies    bigint[] NOT NULL DEFAULT '{}',
    -- [{"packageId": 1, "uninstall": true}]: older packages this one
    -- replaces; with uninstall they are removed before the install.
    ADD COLUMN supersedes      jsonb NOT NULL DEFAULT '[]';

CREATE TABLE software_templates (
    id         bigserial PRIMARY KEY,
    key        text NOT NULL UNIQUE,
    body       jsonb NOT NULL,
    created_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
