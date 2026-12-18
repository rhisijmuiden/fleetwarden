package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestDeviceRow is a test device of the update auto-approval.
type TestDeviceRow struct {
	ID        string     `json:"id"`
	Hostname  string     `json:"hostname"`
	Platform  string     `json:"platform"`
	GroupID   int64      `json:"groupId"`
	GroupName string     `json:"groupName"`
	LastSeen  *time.Time `json:"lastSeenAt"`
	ScanAt    *time.Time `json:"patchScanAt"`
	Missing   int        `json:"missing"`
	Direct    bool       `json:"direct"` // named itself, not only through a group
}

// TestDevices lists the devices named directly or in one of the groups
// (static or dynamic membership).
func (s *Store) TestDevices(ctx context.Context, ids []string, groups []int64) ([]TestDeviceRow, error) {
	if ids == nil {
		ids = []string{}
	}
	if groups == nil {
		groups = []int64{}
	}
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, d.hostname, d.platform, d.group_id, g.name, d.last_seen_at, d.patch_scan_at,
		(SELECT count(*) FROM device_patches p WHERE p.device_id = d.id), d.id::text = ANY($1)
		FROM devices d JOIN device_groups g ON g.id = d.group_id
		WHERE d.id::text = ANY($1) OR d.group_id = ANY($2) OR d.group_ids && $2
		ORDER BY lower(d.hostname)`, ids, groups)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TestDeviceRow, error) {
		var d TestDeviceRow
		err := r.Scan(&d.ID, &d.Hostname, &d.Platform, &d.GroupID, &d.GroupName, &d.LastSeen, &d.ScanAt, &d.Missing, &d.Direct)
		return d, err
	})
}

// PilotResult is how an update went on the test devices.
type PilotResult struct {
	OK     int        // test devices that installed it
	Failed int        // test devices where it failed and did not install later
	NthOK  *time.Time // when the n-th test device installed it
	LastOK *time.Time // when the last one did
}

// PilotResults sums up the install results of the test devices per update.
// nth is the number of successful installs PilotResult.NthOK waits for.
func (s *Store) PilotResults(ctx context.Context, deviceIDs []string, nth int) (map[string]PilotResult, error) {
	out := map[string]PilotResult{}
	if len(deviceIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `WITH x AS (
		SELECT e->>'id' AS uid, r.device_id, bool_or((e->>'ok')::boolean) AS ok, bool_or(NOT (e->>'ok')::boolean) AS failed,
			min(r.finished_at) FILTER (WHERE (e->>'ok')::boolean) AS ok_at
		FROM patch_runs r
		CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(r.results) = 'array' THEN r.results ELSE '[]'::jsonb END) e
		WHERE r.device_id::text = ANY($1) AND r.finished_at IS NOT NULL AND e ? 'id' AND e ? 'ok'
		GROUP BY 1, 2)
		SELECT uid, count(*) FILTER (WHERE ok), count(*) FILTER (WHERE failed AND NOT ok),
			(array_agg(ok_at ORDER BY ok_at) FILTER (WHERE ok))[$2], max(ok_at)
		FROM x GROUP BY uid`, deviceIDs, max(nth, 1))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var p PilotResult
		if err := rows.Scan(&id, &p.OK, &p.Failed, &p.NthOK, &p.LastOK); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}

// MissingOn returns the updates that are missing on any of the devices.
func (s *Store) MissingOn(ctx context.Context, deviceIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(deviceIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, "SELECT DISTINCT update_id FROM device_patches WHERE device_id::text = ANY($1)", deviceIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
