-- Endpoint Management: policies built with a wizard. A policy keeps the
-- answers per wizard step; the server turns them into ordinary
-- configurations and one configuration profile that belong to the policy
-- (policy_id), so agents apply them like every other configuration. Those
-- configurations and the profile can only be changed through the policy.

CREATE TABLE endpoint_policies (
    id          bigserial PRIMARY KEY,
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    platform    text NOT NULL,
    template    text NOT NULL DEFAULT '',
    answers     jsonb NOT NULL DEFAULT '{}',
    enabled     boolean NOT NULL DEFAULT true,
    group_ids   bigint[] NOT NULL DEFAULT '{}',
    priority    integer NOT NULL DEFAULT 100,
    created_by  text NOT NULL DEFAULT '',
    updated_by  text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX endpoint_policies_name ON endpoint_policies (lower(name));

ALTER TABLE configurations
    ADD COLUMN policy_id bigint REFERENCES endpoint_policies (id) ON DELETE CASCADE,
    ADD COLUMN policy_key text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX configurations_policy ON configurations (policy_id, policy_key) WHERE policy_id IS NOT NULL;

ALTER TABLE configuration_profiles
    ADD COLUMN policy_id bigint UNIQUE REFERENCES endpoint_policies (id) ON DELETE CASCADE;
