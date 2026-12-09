-- OS deployment: Windows Server roles and features from the profile wait on
-- the deployment until the new server's first inventory, then go to the
-- Windows Server module.
ALTER TABLE osd_deployments ADD COLUMN features_pending text[] NOT NULL DEFAULT '{}';
CREATE INDEX osd_deployments_features_pending ON osd_deployments (device_id) WHERE cardinality(features_pending) > 0;
