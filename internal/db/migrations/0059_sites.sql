-- Sites: physical locations with their own subnets. Satellite servers (the
-- distribution servers) belong to a site and relay its agents' traffic.

CREATE TABLE sites (
    id               bigserial PRIMARY KEY,
    name             text NOT NULL,
    description      text NOT NULL DEFAULT '',
    subnets          text[] NOT NULL DEFAULT '{}',   -- normalized CIDRs
    server_location  boolean NOT NULL DEFAULT false, -- at most one
    created_by       text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX sites_name ON sites (lower(name));
CREATE UNIQUE INDEX sites_server_location ON sites (server_location) WHERE server_location;

ALTER TABLE distribution_servers
    ADD COLUMN site_id bigint REFERENCES sites (id) ON DELETE SET NULL,
    ADD COLUMN relay   boolean NOT NULL DEFAULT true;

ALTER TABLE devices
    ADD COLUMN site_id              bigint REFERENCES sites (id) ON DELETE SET NULL,
    ADD COLUMN via_distribution_id  bigint REFERENCES distribution_servers (id) ON DELETE SET NULL;
CREATE INDEX devices_site ON devices (site_id);

-- Every distribution server with networks gets a site of its own holding
-- them. The networks column stays as extra networks for download caching.
DO $$
DECLARE
    d record;
    site_name text;
    new_id bigint;
BEGIN
    FOR d IN SELECT id, name, networks, created_by FROM distribution_servers
             WHERE cardinality(networks) > 0 ORDER BY id LOOP
        site_name := d.name;
        IF EXISTS (SELECT 1 FROM sites WHERE lower(name) = lower(site_name)) THEN
            site_name := d.name || ' (site)';
        END IF;
        IF EXISTS (SELECT 1 FROM sites WHERE lower(name) = lower(site_name)) THEN
            site_name := d.name || ' (site ' || d.id || ')';
        END IF;
        INSERT INTO sites (name, subnets, created_by)
            VALUES (site_name,
                    -- a prefix already on another site stays only there (subnet_in_use)
                    ARRAY(SELECT n FROM unnest(d.networks) n
                          WHERE NOT EXISTS (SELECT 1 FROM sites s WHERE n = ANY (s.subnets))),
                    d.created_by)
            RETURNING id INTO new_id;
        UPDATE distribution_servers SET site_id = new_id WHERE id = d.id;
    END LOOP;
END $$;
