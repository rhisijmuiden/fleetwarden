package store

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// BrowserPolicyValue is one policy in a browser profile.
type BrowserPolicyValue struct {
	Value any `json:"value"`
	// Level is mandatory (users cannot change it) or recommended (a default
	// that users may change).
	Level string `json:"level"`
}

// Policy levels.
const (
	BrowserMandatory   = "mandatory"
	BrowserRecommended = "recommended"
)

// BrowserProfile holds Chrome or Edge policies that the agents of its
// device groups apply and keep in place.
type BrowserProfile struct {
	ID          int64                         `json:"id"`
	Name        string                        `json:"name"`
	Description string                        `json:"description"`
	Browser     string                        `json:"browser"`
	Policies    map[string]BrowserPolicyValue `json:"policies"`
	Enabled     bool                          `json:"enabled"`
	GroupIDs    []int64                       `json:"groupIds"`
	Priority    int                           `json:"priority"`
	Revision    int                           `json:"revision"`
	CreatedBy   string                        `json:"createdBy"`
	UpdatedBy   string                        `json:"updatedBy"`
	CreatedAt   time.Time                     `json:"createdAt"`
	UpdatedAt   time.Time                     `json:"updatedAt"`
	// Counts over the Windows and Linux devices of the groups, in the
	// caller's scope.
	Devices  int `json:"devices"`
	Applied  int `json:"applied"`
	Failed   int `json:"failed"`
	Repaired int `json:"repaired"`
}

// BrowserPlatforms are the platforms whose agents apply browser profiles.
var BrowserPlatforms = []string{"windows", "linux"}

const browserProfileCols = `p.id, p.name, p.description, p.browser, p.policies, p.enabled, p.group_ids, p.priority, p.revision,
	p.created_by, p.updated_by, p.created_at, p.updated_at`

// browserProfileCounts counts the target devices within a scope ($1 all,
// $2 groups).
const browserProfileCounts = `,
	(SELECT count(*) FROM devices d WHERE d.group_ids && p.group_ids AND d.platform IN ('windows', 'linux') AND ($1 OR d.group_id = ANY($2)))::int,
	(SELECT count(*) FROM device_browser_profiles dp JOIN devices d ON d.id = dp.device_id
		WHERE dp.profile_id = p.id AND dp.state = 'applied' AND dp.revision = p.revision AND ($1 OR d.group_id = ANY($2)))::int,
	(SELECT count(*) FROM device_browser_profiles dp JOIN devices d ON d.id = dp.device_id
		WHERE dp.profile_id = p.id AND dp.state = 'failed' AND ($1 OR d.group_id = ANY($2)))::int,
	(SELECT count(*) FROM device_browser_profiles dp JOIN devices d ON d.id = dp.device_id
		WHERE dp.profile_id = p.id AND dp.repaired_total > 0 AND ($1 OR d.group_id = ANY($2)))::int`

func scanBrowserProfile(row pgx.Row, counts bool) (BrowserProfile, error) {
	var p BrowserProfile
	var raw []byte
	dst := []any{&p.ID, &p.Name, &p.Description, &p.Browser, &raw, &p.Enabled, &p.GroupIDs, &p.Priority, &p.Revision,
		&p.CreatedBy, &p.UpdatedBy, &p.CreatedAt, &p.UpdatedAt}
	if counts {
		dst = append(dst, &p.Devices, &p.Applied, &p.Failed, &p.Repaired)
	}
	if err := row.Scan(dst...); err != nil {
		return p, mapErr(err)
	}
	p.GroupIDs = groupIDs(p.GroupIDs)
	p.Policies = map[string]BrowserPolicyValue{}
	if len(raw) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&p.Policies); err != nil {
			return p, err
		}
	}
	return p, nil
}

func scanBrowserProfiles(rows pgx.Rows, counts bool) ([]BrowserProfile, error) {
	defer rows.Close()
	out := []BrowserProfile{}
	for rows.Next() {
		p, err := scanBrowserProfile(rows, counts)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListBrowserProfiles returns every profile with counts for the scope.
func (s *Store) ListBrowserProfiles(ctx context.Context, sc Scope) ([]BrowserProfile, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+browserProfileCols+browserProfileCounts+
		" FROM browser_profiles p ORDER BY p.browser, p.priority, lower(p.name)", sc.All, sc.groups())
	if err != nil {
		return nil, err
	}
	return scanBrowserProfiles(rows, true)
}

// BrowserProfileByID returns a profile with counts for the scope.
func (s *Store) BrowserProfileByID(ctx context.Context, id int64, sc Scope) (BrowserProfile, error) {
	return scanBrowserProfile(s.pool.QueryRow(ctx, "SELECT "+browserProfileCols+browserProfileCounts+
		" FROM browser_profiles p WHERE p.id = $3", sc.All, sc.groups(), id), true)
}

// EnabledBrowserProfiles returns the enabled, assigned profiles in the order
// agents apply them.
func (s *Store) EnabledBrowserProfiles(ctx context.Context) ([]BrowserProfile, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+browserProfileCols+
		" FROM browser_profiles p WHERE p.enabled AND cardinality(p.group_ids) > 0 ORDER BY p.priority, p.id")
	if err != nil {
		return nil, err
	}
	return scanBrowserProfiles(rows, false)
}

func policiesJSON(p map[string]BrowserPolicyValue) ([]byte, error) {
	if p == nil {
		p = map[string]BrowserPolicyValue{}
	}
	return json.Marshal(p)
}

// CreateBrowserProfile inserts a profile.
func (s *Store) CreateBrowserProfile(ctx context.Context, p BrowserProfile) (BrowserProfile, error) {
	raw, err := policiesJSON(p.Policies)
	if err != nil {
		return p, err
	}
	var id int64
	err = s.pool.QueryRow(ctx, `INSERT INTO browser_profiles (name, description, browser, policies, enabled, group_ids, priority, created_by, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8) RETURNING id`,
		p.Name, p.Description, p.Browser, raw, p.Enabled, groupIDs(p.GroupIDs), p.Priority, p.CreatedBy).Scan(&id)
	if err != nil {
		return p, mapErr(err)
	}
	return s.BrowserProfileByID(ctx, id, Scope{All: true})
}

// UpdateBrowserProfile changes a profile. The revision goes up when the
// policies change. The browser stays.
func (s *Store) UpdateBrowserProfile(ctx context.Context, p BrowserProfile) (BrowserProfile, error) {
	raw, err := policiesJSON(p.Policies)
	if err != nil {
		return p, err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE browser_profiles SET name = $2, description = $3, policies = $4, enabled = $5, group_ids = $6,
		priority = $7, updated_by = $8, updated_at = now(),
		revision = revision + CASE WHEN policies = $4::jsonb THEN 0 ELSE 1 END
		WHERE id = $1`, p.ID, p.Name, p.Description, raw, p.Enabled, groupIDs(p.GroupIDs), p.Priority, p.UpdatedBy)
	if err != nil {
		return p, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return p, ErrNotFound
	}
	return s.BrowserProfileByID(ctx, p.ID, Scope{All: true})
}

// DeleteBrowserProfile removes a profile. Agents remove its policies when
// they get their next policy.
func (s *Store) DeleteBrowserProfile(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM browser_profiles WHERE id = $1", id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// PruneDeviceBrowserProfiles removes states of profiles that no longer
// apply to their device.
func (s *Store) PruneDeviceBrowserProfiles(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM device_browser_profiles dp USING devices d WHERE d.id = dp.device_id AND NOT EXISTS (
		SELECT 1 FROM browser_profiles p WHERE p.id = dp.profile_id AND p.enabled AND d.group_ids && p.group_ids AND d.platform IN ('windows', 'linux'))`)
	return err
}

// ClearDeviceBrowserProfiles removes every state (the module was turned
// off).
func (s *Store) ClearDeviceBrowserProfiles(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM device_browser_profiles`)
	return err
}

// SaveBrowserProfileReport stores the agent's report about browser
// profiles. ConfigurationID holds the profile ID. Unknown profiles are
// ignored.
func (s *Store) SaveBrowserProfileReport(ctx context.Context, deviceID string, items []ConfigItemReport, at time.Time) error {
	if len(items) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, it := range items {
		var repairedAt *time.Time
		if it.Repaired > 0 {
			repairedAt = &at
		}
		batch.Queue(`INSERT INTO device_browser_profiles (device_id, profile_id, revision, state, message, repaired_total, repaired_at, applied_at, reported_at, code)
			SELECT $1, p.id, $3, $4, $5, $6, $7, $8, $9, $10 FROM browser_profiles p WHERE p.id = $2
			ON CONFLICT (device_id, profile_id) DO UPDATE SET revision = EXCLUDED.revision, state = EXCLUDED.state, message = EXCLUDED.message,
				code = EXCLUDED.code,
				repaired_total = CASE WHEN device_browser_profiles.revision = EXCLUDED.revision THEN device_browser_profiles.repaired_total ELSE 0 END + EXCLUDED.repaired_total,
				repaired_at = COALESCE(EXCLUDED.repaired_at, CASE WHEN device_browser_profiles.revision = EXCLUDED.revision THEN device_browser_profiles.repaired_at END),
				applied_at = COALESCE(EXCLUDED.applied_at, device_browser_profiles.applied_at), reported_at = EXCLUDED.reported_at`,
			deviceID, it.ConfigurationID, it.Revision, it.State, it.Message, it.Repaired, repairedAt, it.AppliedAt, at, it.Code)
	}
	return s.pool.SendBatch(ctx, batch).Close()
}

// DeviceBrowserState is the state of a browser profile on a device.
type DeviceBrowserState struct {
	DeviceID        string     `json:"deviceId"`
	Hostname        string     `json:"hostname"`
	Platform        string     `json:"platform"`
	GroupID         int64      `json:"groupId"`
	DomainJoined    bool       `json:"domainJoined"`
	Online          bool       `json:"online"` // filled in by the server
	ProfileID       int64      `json:"profileId"`
	ProfileName     string     `json:"profileName"`
	Browser         string     `json:"browser"`
	CurrentRevision int        `json:"currentRevision"`
	Revision        int        `json:"revision"`
	State           string     `json:"state"` // pending until the device reports
	Message         string     `json:"message"`
	Code            string     `json:"code"` // stable code next to message, e.g. "paused_intune:browsers"
	RepairedTotal   int        `json:"repairedTotal"`
	RepairedAt      *time.Time `json:"repairedAt"`
	AppliedAt       *time.Time `json:"appliedAt"`
	ReportedAt      *time.Time `json:"reportedAt"`
}

const deviceBrowserCols = `d.id::text, d.hostname, d.platform, d.group_id, d.domain_joined, p.id, p.name, p.browser, p.revision,
	COALESCE(dp.revision, 0), COALESCE(dp.state, 'pending'), COALESCE(dp.message, ''), COALESCE(dp.repaired_total, 0), dp.repaired_at,
	dp.applied_at, dp.reported_at, COALESCE(dp.code, '')`

func scanDeviceBrowser(rows pgx.Rows) ([]DeviceBrowserState, error) {
	defer rows.Close()
	out := []DeviceBrowserState{}
	for rows.Next() {
		var x DeviceBrowserState
		if err := rows.Scan(&x.DeviceID, &x.Hostname, &x.Platform, &x.GroupID, &x.DomainJoined, &x.ProfileID, &x.ProfileName, &x.Browser,
			&x.CurrentRevision, &x.Revision, &x.State, &x.Message, &x.RepairedTotal, &x.RepairedAt, &x.AppliedAt, &x.ReportedAt, &x.Code); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// BrowserProfileDevices lists the target devices of a profile within the
// scope, with their state.
func (s *Store) BrowserProfileDevices(ctx context.Context, id int64, sc Scope) ([]DeviceBrowserState, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+deviceBrowserCols+` FROM browser_profiles p
		JOIN devices d ON d.group_ids && p.group_ids AND d.platform IN ('windows', 'linux')
		LEFT JOIN device_browser_profiles dp ON dp.device_id = d.id AND dp.profile_id = p.id
		WHERE p.id = $1 AND ($2 OR d.group_id = ANY($3)) ORDER BY lower(d.hostname) LIMIT 5000`, id, sc.All, sc.groups())
	if err != nil {
		return nil, err
	}
	return scanDeviceBrowser(rows)
}

// DeviceBrowserProfiles lists the enabled profiles that apply to a device,
// in the order they apply, with their state.
func (s *Store) DeviceBrowserProfiles(ctx context.Context, deviceID string) ([]DeviceBrowserState, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+deviceBrowserCols+` FROM devices d
		JOIN browser_profiles p ON d.group_ids && p.group_ids AND p.enabled AND d.platform IN ('windows', 'linux')
		LEFT JOIN device_browser_profiles dp ON dp.device_id = d.id AND dp.profile_id = p.id
		WHERE d.id::text = $1 ORDER BY p.priority, p.id`, deviceID)
	if err != nil {
		return nil, err
	}
	return scanDeviceBrowser(rows)
}
