package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// EndpointPolicy is an Endpoint Management policy: the answers of the
// wizard per step. Its configurations and profile are made from them.
type EndpointPolicy struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Platform    string `json:"platform"`
	// DeviceKind: "" every device, "workstation" or "server".
	DeviceKind string                     `json:"deviceKind"`
	Template   string                     `json:"template"`
	Answers    map[string]json.RawMessage `json:"answers"`
	Enabled    bool                       `json:"enabled"`
	GroupIDs   []int64                    `json:"groupIds"`
	Priority   int                        `json:"priority"`
	CreatedBy  string                     `json:"createdBy"`
	UpdatedBy  string                     `json:"updatedBy"`
	CreatedAt  time.Time                  `json:"createdAt"`
	UpdatedAt  time.Time                  `json:"updatedAt"`
	ProfileID  *int64                     `json:"profileId"`
	ConfigIDs  []int64                    `json:"configIds"`
	// Counts over the target devices in the caller's scope: Compliant have
	// every configuration of the policy applied in its current version,
	// Failed have at least one that failed.
	Devices   int `json:"devices"`
	Compliant int `json:"compliant"`
	Failed    int `json:"failed"`
	Repaired  int `json:"repaired"`
}

// PolicyConfig is one configuration made from a policy.
type PolicyConfig struct {
	Key      string // step, or step/part
	Name     string
	Type     string
	Settings json.RawMessage
}

// epPolicyDevices are the target devices of policy p within the scope ($1, $2).
const epPolicyDevices = `FROM devices d WHERE d.group_id = ANY(p.group_ids) AND d.platform = p.platform AND (p.device_kind = '' OR d.kind = p.device_kind) AND ($1 OR d.group_id = ANY($2))`

const epPolicyCols = `p.id, p.name, p.description, p.platform, p.device_kind, p.template, p.answers, p.enabled, p.group_ids, p.priority,
	p.created_by, p.updated_by, p.created_at, p.updated_at,
	(SELECT cp.id FROM configuration_profiles cp WHERE cp.policy_id = p.id),
	COALESCE((SELECT array_agg(c.id ORDER BY c.id) FROM configurations c WHERE c.policy_id = p.id), '{}'),
	(SELECT count(*) ` + epPolicyDevices + `)::int,
	(SELECT count(*) ` + epPolicyDevices + ` AND NOT EXISTS (SELECT 1 FROM configurations c WHERE c.policy_id = p.id AND NOT EXISTS (
		SELECT 1 FROM device_configurations dc WHERE dc.device_id = d.id AND dc.configuration_id = c.id AND dc.state = 'applied' AND dc.revision = c.revision)))::int,
	(SELECT count(*) ` + epPolicyDevices + ` AND EXISTS (SELECT 1 FROM configurations c JOIN device_configurations dc ON dc.configuration_id = c.id
		WHERE c.policy_id = p.id AND dc.device_id = d.id AND dc.state = 'failed'))::int,
	(SELECT count(*) ` + epPolicyDevices + ` AND EXISTS (SELECT 1 FROM configurations c JOIN device_configurations dc ON dc.configuration_id = c.id
		WHERE c.policy_id = p.id AND dc.device_id = d.id AND dc.repaired_total > 0))::int`

func scanEPPolicy(row pgx.Row) (EndpointPolicy, error) {
	var p EndpointPolicy
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Platform, &p.DeviceKind, &p.Template, &p.Answers, &p.Enabled, &p.GroupIDs, &p.Priority,
		&p.CreatedBy, &p.UpdatedBy, &p.CreatedAt, &p.UpdatedAt, &p.ProfileID, &p.ConfigIDs, &p.Devices, &p.Compliant, &p.Failed, &p.Repaired)
	p.GroupIDs, p.ConfigIDs = groupIDs(p.GroupIDs), groupIDs(p.ConfigIDs)
	if p.Answers == nil {
		p.Answers = map[string]json.RawMessage{}
	}
	return p, mapErr(err)
}

// ListEndpointPolicies returns every policy with counts for the scope.
func (s *Store) ListEndpointPolicies(ctx context.Context, sc Scope) ([]EndpointPolicy, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+epPolicyCols+" FROM endpoint_policies p ORDER BY p.priority, lower(p.name)", sc.All, sc.groups())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EndpointPolicy{}
	for rows.Next() {
		p, err := scanEPPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// EndpointPolicyByID returns one policy with counts for the scope.
func (s *Store) EndpointPolicyByID(ctx context.Context, id int64, sc Scope) (EndpointPolicy, error) {
	return scanEPPolicy(s.pool.QueryRow(ctx, "SELECT "+epPolicyCols+" FROM endpoint_policies p WHERE p.id = $3", sc.All, sc.groups(), id))
}

// SaveEndpointPolicy inserts (ID 0) or updates a policy and makes its
// configurations and profile match configs: configurations are matched by
// key, so one that stays keeps its history and only gets a new revision
// when its settings change. ErrConflict: the name of the policy, its
// profile or one of its configurations is taken.
func (s *Store) SaveEndpointPolicy(ctx context.Context, p EndpointPolicy, configs []PolicyConfig, user string) (EndpointPolicy, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if p.ID == 0 {
			if err := tx.QueryRow(ctx, `INSERT INTO endpoint_policies (name, description, platform, template, answers, enabled, group_ids, priority, created_by, updated_by, device_kind)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9, $10) RETURNING id`, p.Name, p.Description, p.Platform, p.Template, p.Answers, p.Enabled,
				groupIDs(p.GroupIDs), p.Priority, user, p.DeviceKind).Scan(&p.ID); err != nil {
				return mapErr(err)
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE endpoint_policies SET name = $2, description = $3, template = $4, answers = $5, enabled = $6, group_ids = $7,
				priority = $8, updated_by = $9, device_kind = $10, updated_at = now() WHERE id = $1`, p.ID, p.Name, p.Description, p.Template, p.Answers, p.Enabled,
				groupIDs(p.GroupIDs), p.Priority, user, p.DeviceKind)
			if err != nil {
				return mapErr(err)
			}
			if tag.RowsAffected() == 0 {
				return ErrNotFound
			}
		}
		var profileID int64
		if err := tx.QueryRow(ctx, `INSERT INTO configuration_profiles (name, description, enabled, group_ids, created_by, updated_by, policy_id)
			VALUES ($1, $2, $3, $4, $5, $5, $6)
			ON CONFLICT (policy_id) DO UPDATE SET name = EXCLUDED.name, description = EXCLUDED.description, enabled = EXCLUDED.enabled,
				group_ids = EXCLUDED.group_ids, updated_by = EXCLUDED.updated_by, updated_at = now() RETURNING id`,
			p.Name, p.Description, p.Enabled, groupIDs(p.GroupIDs), user, p.ID).Scan(&profileID); err != nil {
			return mapErr(err)
		}
		keys := make([]string, 0, len(configs))
		for _, c := range configs {
			keys = append(keys, c.Key)
		}
		// Configurations of steps that were dropped go first, so their names
		// are free again.
		if _, err := tx.Exec(ctx, "DELETE FROM configurations WHERE policy_id = $1 AND NOT policy_key = ANY($2)", p.ID, keys); err != nil {
			return err
		}
		for _, c := range configs {
			if _, err := tx.Exec(ctx, `INSERT INTO configurations (name, description, type, platform, settings, enabled, priority, created_by, updated_by, policy_id, policy_key, device_kind)
				VALUES ($1, $2, $3, $4, $5, true, $6, $7, $7, $8, $9, $10)
				ON CONFLICT (policy_id, policy_key) WHERE policy_id IS NOT NULL DO UPDATE SET name = EXCLUDED.name, description = EXCLUDED.description,
					device_kind = EXCLUDED.device_kind,
					type = EXCLUDED.type, priority = EXCLUDED.priority, updated_by = EXCLUDED.updated_by, updated_at = now(), settings = EXCLUDED.settings,
					revision = configurations.revision + CASE WHEN configurations.settings IS DISTINCT FROM EXCLUDED.settings
						OR configurations.type IS DISTINCT FROM EXCLUDED.type THEN 1 ELSE 0 END`,
				c.Name, p.Description, c.Type, p.Platform, c.Settings, p.Priority, user, p.ID, c.Key, p.DeviceKind); err != nil {
				return mapErr(err)
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM configuration_profile_items WHERE profile_id = $1", profileID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO configuration_profile_items (profile_id, configuration_id)
			SELECT $1, c.id FROM configurations c WHERE c.policy_id = $2`, profileID, p.ID); err != nil {
			return err
		}
		return refreshConfigGroups(ctx, tx)
	})
	if err != nil {
		return p, err
	}
	return s.EndpointPolicyByID(ctx, p.ID, Scope{All: true})
}

// DeleteEndpointPolicy removes a policy with its configurations and profile.
// Agents remove the settings with their next policy.
func (s *Store) DeleteEndpointPolicy(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM endpoint_policies WHERE id = $1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// PolicyDeviceState is the state of a policy on one device.
type PolicyDeviceState struct {
	DeviceID   string     `json:"deviceId"`
	Hostname   string     `json:"hostname"`
	GroupID    int64      `json:"groupId"`
	Online     bool       `json:"online"` // filled in by the server
	State      string     `json:"state"`  // compliant, failed, pending
	Applied    int        `json:"applied"`
	Total      int        `json:"total"`
	Repaired   int        `json:"repaired"`
	Message    string     `json:"message"`
	ReportedAt *time.Time `json:"reportedAt"`
}

// EndpointPolicyDevices lists the target devices of a policy within the
// scope with their state.
func (s *Store) EndpointPolicyDevices(ctx context.Context, id int64, sc Scope) ([]PolicyDeviceState, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, d.hostname, d.group_id,
		count(c.id)::int,
		count(dc.device_id) FILTER (WHERE dc.state = 'applied' AND dc.revision = c.revision)::int,
		count(dc.device_id) FILTER (WHERE dc.state = 'failed')::int,
		COALESCE(sum(dc.repaired_total), 0)::int,
		COALESCE(string_agg(NULLIF(dc.message, ''), E'\n' ORDER BY c.id) FILTER (WHERE dc.state <> 'applied'), ''),
		max(dc.reported_at)
		FROM endpoint_policies p
		JOIN devices d ON d.group_id = ANY(p.group_ids) AND d.platform = p.platform AND (p.device_kind = '' OR d.kind = p.device_kind)
		LEFT JOIN configurations c ON c.policy_id = p.id
		LEFT JOIN device_configurations dc ON dc.device_id = d.id AND dc.configuration_id = c.id
		WHERE p.id = $1 AND ($2 OR d.group_id = ANY($3))
		GROUP BY d.id ORDER BY lower(d.hostname) LIMIT 5000`, id, sc.All, sc.groups())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PolicyDeviceState{}
	for rows.Next() {
		var x PolicyDeviceState
		var failed int
		if err := rows.Scan(&x.DeviceID, &x.Hostname, &x.GroupID, &x.Total, &x.Applied, &failed, &x.Repaired, &x.Message, &x.ReportedAt); err != nil {
			return nil, err
		}
		switch {
		case failed > 0:
			x.State = "failed"
		case x.Applied == x.Total:
			x.State = "compliant"
		default:
			x.State = "pending"
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
