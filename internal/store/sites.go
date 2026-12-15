package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Site is a physical location with its own local subnets. Satellite
// servers belong to a site; devices are matched to one by their addresses.
type Site struct {
	ID             int64           `json:"id"`
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	Subnets        []string        `json:"subnets"`
	ServerLocation bool            `json:"serverLocation"`
	Devices        int             `json:"devices"`
	Satellites     []SiteSatellite `json:"satellites"`
	CreatedBy      string          `json:"createdBy"`
	CreatedAt      time.Time       `json:"createdAt"`
	UpdatedAt      time.Time       `json:"updatedAt"`
}

// SiteSatellite is a satellite server of a site; the server fills in State.
type SiteSatellite struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
}

// Devices is filled in separately (SiteDeviceCounts): one grouped query
// within the user's scope instead of a count per site.
const siteCols = `s.id, s.name, s.description, s.subnets, s.server_location, s.created_by, s.created_at, s.updated_at`

func scanSite(row pgx.Row) (Site, error) {
	var s Site
	err := row.Scan(&s.ID, &s.Name, &s.Description, &s.Subnets, &s.ServerLocation, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt)
	if s.Subnets == nil {
		s.Subnets = []string{}
	}
	s.Satellites = []SiteSatellite{}
	return s, mapErr(err)
}

// ListSites returns every site by name.
func (s *Store) ListSites(ctx context.Context) ([]Site, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+siteCols+" FROM sites s ORDER BY lower(s.name)")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Site{}
	for rows.Next() {
		site, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, site)
	}
	return out, rows.Err()
}

// SiteByID returns one site.
func (s *Store) SiteByID(ctx context.Context, id int64) (Site, error) {
	return scanSite(s.pool.QueryRow(ctx, "SELECT "+siteCols+" FROM sites s WHERE s.id = $1", id))
}

// SiteNameTaken reports whether another site has the name.
func (s *Store) SiteNameTaken(ctx context.Context, name string, exceptID int64) (bool, error) {
	var n int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM sites WHERE lower(name) = lower($1) AND id <> $2", strings.TrimSpace(name), exceptID).Scan(&n)
	return n > 0, err
}

// SiteSubnetInUse reports whether another site has one of the exact prefixes.
func (s *Store) SiteSubnetInUse(ctx context.Context, subnets []string, exceptID int64) (bool, error) {
	if len(subnets) == 0 {
		return false, nil
	}
	var n int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM sites WHERE id <> $2 AND subnets && $1::text[]", subnets, exceptID).Scan(&n)
	return n > 0, err
}

// saveSite clears the server location elsewhere when this site takes it.
func clearServerLocation(ctx context.Context, tx pgx.Tx, site Site) error {
	if !site.ServerLocation {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE sites SET server_location = false, updated_at = now() WHERE server_location AND id <> $1", site.ID)
	return err
}

// CreateSite stores a new site.
func (s *Store) CreateSite(ctx context.Context, site Site) (Site, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return site, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err := clearServerLocation(ctx, tx, site); err != nil {
		return site, err
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO sites (name, description, subnets, server_location, created_by)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`, strings.TrimSpace(site.Name), site.Description, site.Subnets, site.ServerLocation,
		site.CreatedBy).Scan(&id); err != nil {
		return site, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return site, err
	}
	return s.SiteByID(ctx, id)
}

// UpdateSite changes a site.
func (s *Store) UpdateSite(ctx context.Context, site Site) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err := clearServerLocation(ctx, tx, site); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE sites SET name = $2, description = $3, subnets = $4, server_location = $5, updated_at = now()
		WHERE id = $1`, site.ID, strings.TrimSpace(site.Name), site.Description, site.Subnets, site.ServerLocation)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

// DeleteSite removes a site; its devices and satellites lose their site.
func (s *Store) DeleteSite(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM sites WHERE id = $1", id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SiteDeviceCounts counts the devices per site within a scope, in one
// grouped query; key 0 holds the devices without a site.
func (s *Store) SiteDeviceCounts(ctx context.Context, sc Scope) (map[int64]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT COALESCE(site_id, 0), count(*)::int FROM devices
		WHERE $1 OR group_id = ANY($2) GROUP BY site_id`, sc.All, sc.groups())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// DeviceAddr is what site matching needs of a device.
type DeviceAddr struct {
	ID       string
	Hostname string
	RemoteIP string
	LocalIPs []string
	SiteID   *int64
	GroupID  int64
}

// DeviceAddrs returns the addresses and site of every device.
func (s *Store) DeviceAddrs(ctx context.Context) ([]DeviceAddr, error) {
	rows, err := s.pool.Query(ctx, "SELECT d.id::text, d.hostname, d.remote_ip, d.local_ips, d.site_id, d.group_id FROM devices d ORDER BY lower(d.hostname), d.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeviceAddr{}
	for rows.Next() {
		var d DeviceAddr
		if err := rows.Scan(&d.ID, &d.Hostname, &d.RemoteIP, &d.LocalIPs, &d.SiteID, &d.GroupID); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SiteChange is a device's new site (nil: unknown).
type SiteChange struct {
	ID     string
	SiteID *int64
}

// SetDeviceSites stores many devices' sites in one statement, writing only
// the rows that really change. It returns the number of rows written.
func (s *Store) SetDeviceSites(ctx context.Context, changes []SiteChange) (int64, error) {
	if len(changes) == 0 {
		return 0, nil
	}
	ids, sites := make([]string, len(changes)), make([]*int64, len(changes))
	for i, c := range changes {
		ids[i], sites[i] = c.ID, c.SiteID
	}
	tag, err := s.pool.Exec(ctx, `UPDATE devices d SET site_id = u.site_id
		FROM unnest($1::uuid[], $2::bigint[]) AS u(id, site_id)
		WHERE d.id = u.id AND d.site_id IS DISTINCT FROM u.site_id`, ids, sites)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// SetDeviceSite stores a device's site (nil: unknown) when it changed. It
// reports whether it changed.
func (s *Store) SetDeviceSite(ctx context.Context, id string, siteID *int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE devices SET site_id = $2 WHERE id::text = $1 AND site_id IS DISTINCT FROM $2", id, siteID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// SetDeviceVia records the satellite the agent's session came through (nil: direct).
func (s *Store) SetDeviceVia(ctx context.Context, id string, distID *int64) error {
	_, err := s.pool.Exec(ctx, "UPDATE devices SET via_distribution_id = $2 WHERE id::text = $1 AND via_distribution_id IS DISTINCT FROM $2", id, distID)
	return err
}
