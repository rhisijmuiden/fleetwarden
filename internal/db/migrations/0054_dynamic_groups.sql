-- Dynamic device groups. A device keeps one static group (devices.group_id:
-- scope, update ring, window, consent, scan intervals, enrollment) and is
-- also a member of every dynamic group whose rules it matches. The server
-- keeps devices.group_ids = {group_id} plus the matching dynamic groups;
-- everything that targets groups matches on group_ids.

-- rules NULL: a static group; otherwise the rules of a dynamic group.
ALTER TABLE device_groups ADD COLUMN rules jsonb;
-- Lower wins when several dynamic groups carry a patch policy.
ALTER TABLE device_groups ADD COLUMN rule_priority integer NOT NULL DEFAULT 100;

ALTER TABLE devices ADD COLUMN group_ids bigint[] NOT NULL DEFAULT '{}';
UPDATE devices SET group_ids = ARRAY[group_id];
CREATE INDEX devices_group_ids ON devices USING gin (group_ids);

-- The patch policy of the matching dynamic group with the lowest
-- rule_priority; NULL uses the static group's patch policy.
ALTER TABLE devices ADD COLUMN patch_policy_override bigint REFERENCES patch_policies (id) ON DELETE SET NULL;

-- Safety net: the static group is always in group_ids, also for rows
-- written without it (older code paths, tests). A new static group replaces
-- the old one; dynamic memberships stay until the server recomputes them.
CREATE FUNCTION devices_keep_static_group() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.group_id IS DISTINCT FROM OLD.group_id THEN
        NEW.group_ids := array_remove(NEW.group_ids, OLD.group_id);
    END IF;
    IF NOT (NEW.group_id = ANY(NEW.group_ids)) THEN
        NEW.group_ids := array_append(NEW.group_ids, NEW.group_id);
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER devices_keep_static_group BEFORE INSERT OR UPDATE OF group_id, group_ids ON devices
    FOR EACH ROW EXECUTE FUNCTION devices_keep_static_group();

-- Helpers for the endpoint list: an address as inet (NULL when it is not
-- one; "10.1.2.3/24" and "fe80::1%eth0" give the address) and a sort key
-- for dotted versions ("22631.4460" after "22631.982").
CREATE FUNCTION fw_try_inet(v text) RETURNS inet LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
    RETURN host(split_part(split_part(v, '/', 1), '%', 1)::inet)::inet;
EXCEPTION WHEN others THEN
    RETURN NULL;
END $$;

CREATE FUNCTION fw_version_key(v text) RETURNS numeric[] LANGUAGE sql IMMUTABLE AS $$
    SELECT ARRAY(SELECT p::numeric FROM regexp_split_to_table(v, '[^0-9]+') WITH ORDINALITY AS t(p, n)
                 WHERE p <> '' AND length(p) <= 30 ORDER BY n)
$$;
