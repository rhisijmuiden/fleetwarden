package store

import (
	"context"
	"time"
)

// SoftwareSet is a list of packages linked to device groups.
type SoftwareSet struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	PackageIDs  []int64   `json:"packageIds"`
	GroupIDs    []int64   `json:"groupIds"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

const setCols = `id, name, description, package_ids, group_ids, created_by, created_at, updated_at`

func scanSet(row interface{ Scan(...any) error }) (SoftwareSet, error) {
	var x SoftwareSet
	err := row.Scan(&x.ID, &x.Name, &x.Description, &x.PackageIDs, &x.GroupIDs, &x.CreatedBy, &x.CreatedAt, &x.UpdatedAt)
	if x.PackageIDs == nil {
		x.PackageIDs = []int64{}
	}
	if x.GroupIDs == nil {
		x.GroupIDs = []int64{}
	}
	return x, mapErr(err)
}

// ListSoftwareSets returns all sets by name.
func (s *Store) ListSoftwareSets(ctx context.Context) ([]SoftwareSet, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+setCols+" FROM software_sets ORDER BY lower(name)")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SoftwareSet{}
	for rows.Next() {
		x, err := scanSet(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SoftwareSetByID returns a set.
func (s *Store) SoftwareSetByID(ctx context.Context, id int64) (SoftwareSet, error) {
	return scanSet(s.pool.QueryRow(ctx, "SELECT "+setCols+" FROM software_sets WHERE id = $1", id))
}

// CreateSoftwareSet stores a set; ErrConflict when the name exists.
func (s *Store) CreateSoftwareSet(ctx context.Context, x SoftwareSet) (SoftwareSet, error) {
	return scanSet(s.pool.QueryRow(ctx, `INSERT INTO software_sets (name, description, package_ids, group_ids, created_by)
		VALUES ($1, $2, $3, $4, $5) RETURNING `+setCols, x.Name, x.Description, nonNil(x.PackageIDs), nonNil(x.GroupIDs), x.CreatedBy))
}

// UpdateSoftwareSet changes a set.
func (s *Store) UpdateSoftwareSet(ctx context.Context, x SoftwareSet) (SoftwareSet, error) {
	return scanSet(s.pool.QueryRow(ctx, `UPDATE software_sets SET name = $2, description = $3, package_ids = $4, group_ids = $5,
		updated_at = now() WHERE id = $1 RETURNING `+setCols, x.ID, x.Name, x.Description, nonNil(x.PackageIDs), nonNil(x.GroupIDs)))
}

// DeleteSoftwareSet removes a set (its deployments must be cancelled first).
func (s *Store) DeleteSoftwareSet(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM software_sets WHERE id = $1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// SetDeployments returns the open deployments a set keeps, with job counts
// in the scope.
func (s *Store) SetDeployments(ctx context.Context, setID int64, sc Scope) ([]Deployment, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+deploymentCols+", "+jobCountCols+`
		FROM software_deployments x LEFT JOIN software_jobs j ON j.deployment_id = x.id
			AND EXISTS (SELECT 1 FROM devices d WHERE d.id = j.device_id AND ($1 OR d.group_id = ANY($2)))
		WHERE x.set_id = $3 AND x.cancelled_at IS NULL GROUP BY x.id ORDER BY x.id`, sc.All, sc.groups(), setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Deployment{}
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SetDeploymentGroups moves an ongoing deployment to other groups: devices
// of the new groups get a job, and jobs that did not start on devices
// outside them are cancelled.
func (s *Store) SetDeploymentGroups(ctx context.Context, id int64, groups []int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, "UPDATE software_deployments SET group_ids = $2 WHERE id = $1", id, nonNil(groups)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE software_jobs j SET state = 'cancelled', message = 'the device left the groups of the set',
		updated_at = now(), finished_at = now() FROM devices d
		WHERE d.id = j.device_id AND j.deployment_id = $1 AND j.state = 'pending' AND NOT d.group_ids && $2::bigint[]`, id, nonNil(groups)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO software_jobs (deployment_id, device_id)
		SELECT x.id, d.id FROM software_deployments x JOIN devices d ON d.group_ids && x.group_ids AND d.platform = x.platform
		WHERE x.id = $1 AND `+requesterScope+` ON CONFLICT DO NOTHING`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetCompliance counts the devices of a set's groups (in the scope) by
// how far they are: every package done (completed or skipped), still busy
// or waiting, or with a failed package.
type SetCompliance struct {
	Devices   int `json:"devices"`
	Compliant int `json:"compliant"`
	Pending   int `json:"pending"`
	Failed    int `json:"failed"`
}

// SoftwareSetCompliance sums up a set's jobs per device.
func (s *Store) SoftwareSetCompliance(ctx context.Context, setID int64, sc Scope) (SetCompliance, error) {
	var c SetCompliance
	err := s.pool.QueryRow(ctx, `WITH per AS (
		SELECT j.device_id, bool_and(j.state IN ('completed', 'skipped')) AS ok, bool_or(j.state IN ('failed', 'expired')) AS bad
		FROM software_jobs j JOIN software_deployments x ON x.id = j.deployment_id JOIN devices d ON d.id = j.device_id
		WHERE x.set_id = $1 AND x.cancelled_at IS NULL AND j.state <> 'cancelled' AND ($2 OR d.group_id = ANY($3))
		GROUP BY j.device_id)
		SELECT count(*)::int, count(*) FILTER (WHERE ok)::int, count(*) FILTER (WHERE NOT ok AND NOT bad)::int, count(*) FILTER (WHERE bad)::int FROM per`,
		setID, sc.All, sc.groups()).Scan(&c.Devices, &c.Compliant, &c.Pending, &c.Failed)
	return c, err
}

// SetsUsingPackage names the sets that contain a package.
func (s *Store) SetsUsingPackage(ctx context.Context, packageID int64) ([]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT name FROM software_sets WHERE $1 = ANY(package_ids) ORDER BY lower(name)", packageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
