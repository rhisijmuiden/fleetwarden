-- Software part 2: software sets. A set is a list of packages linked to
-- device groups; FleetWarden keeps one ongoing deployment per package of the
-- set, so devices that join a group get the whole set and stay current.

CREATE TABLE software_sets (
    id          bigserial PRIMARY KEY,
    name        text NOT NULL UNIQUE,
    description text NOT NULL DEFAULT '',
    package_ids bigint[] NOT NULL DEFAULT '{}',
    group_ids   bigint[] NOT NULL DEFAULT '{}',
    created_by  text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE software_deployments ADD COLUMN set_id bigint REFERENCES software_sets (id) ON DELETE SET NULL;
CREATE INDEX software_deployments_set ON software_deployments (set_id) WHERE set_id IS NOT NULL;
