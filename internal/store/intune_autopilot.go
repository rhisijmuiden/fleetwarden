package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- Windows Autopilot (Intune part 2) ----
//
// The hardware hash lives in device_autopilot and is read only by
// DeviceAutopilotHashes (CSV export and the import posted to Microsoft);
// every other read leaves it out.

// AutopilotReading is one reading of the agent, already checked.
type AutopilotReading struct {
	Hash          string // base64, '' when not read
	ProductID     string
	EntraDeviceID string // lower case or ''
	CollectedAt   time.Time
	Error         string
}

// SaveDeviceAutopilot stores a reading. A reading without hash keeps the
// stored hash (and its time) but records why it failed; the Entra device
// ID always follows the latest reading.
func (s *Store) SaveDeviceAutopilot(ctx context.Context, deviceID string, r AutopilotReading) error {
	var at *time.Time
	if r.Hash != "" {
		at = &r.CollectedAt
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO device_autopilot AS t (device_id, hardware_hash, product_id, entra_device_id,
			hash_collected_at, hash_error)
		VALUES ($1::uuid, $2, $3, $4, $5, $6)
		ON CONFLICT (device_id) DO UPDATE SET
			hardware_hash = CASE WHEN EXCLUDED.hardware_hash <> '' THEN EXCLUDED.hardware_hash ELSE t.hardware_hash END,
			hash_collected_at = CASE WHEN EXCLUDED.hardware_hash <> '' THEN EXCLUDED.hash_collected_at ELSE t.hash_collected_at END,
			product_id = CASE WHEN EXCLUDED.product_id <> '' THEN EXCLUDED.product_id ELSE t.product_id END,
			entra_device_id = EXCLUDED.entra_device_id, hash_error = EXCLUDED.hash_error, reported_at = now()`,
		deviceID, r.Hash, r.ProductID, r.EntraDeviceID, at, r.Error)
	return mapErr(err)
}

// AutopilotState is what the API may show about a device's hash.
type AutopilotState struct {
	HashPresent     bool       `json:"hashPresent"`
	HashCollectedAt *time.Time `json:"hashCollectedAt"`
	HashError       string     `json:"hashError"`
	EntraDeviceID   string     `json:"entraDeviceId"`
}

// DeviceAutopilotState returns the hash state of a device (zero without a
// reading), never the hash, and its newest import (nil without), in one
// statement.
func (s *Store) DeviceAutopilotState(ctx context.Context, deviceID string) (AutopilotState, *AutopilotImport, error) {
	var st AutopilotState
	if _, ok := parseUUID(deviceID); !ok {
		return st, nil, nil
	}
	// The import columns are NULL without an import: scanned into pointers.
	var (
		id                                                        *int64
		dev, serial, tag, user, status, msg, code, graph, imp, by *string
		tried                                                     *bool
		created, updated                                          *time.Time
	)
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(a.hardware_hash <> '', false), a.hash_collected_at, COALESCE(a.hash_error, ''),
			COALESCE(a.entra_device_id, ''), `+importCols+`
		FROM (SELECT $1::uuid AS id) k
		LEFT JOIN device_autopilot a ON a.device_id = k.id
		LEFT JOIN LATERAL (SELECT * FROM intune_autopilot_imports p WHERE p.device_id = k.id
			ORDER BY p.created_at DESC, p.id DESC LIMIT 1) p ON true`, deviceID).
		Scan(&st.HashPresent, &st.HashCollectedAt, &st.HashError, &st.EntraDeviceID,
			&id, &dev, &serial, &tag, &user, &status, &msg, &code, &graph, &imp, &tried, &by, &created, &updated)
	if err != nil || id == nil {
		return st, nil, err
	}
	return st, &AutopilotImport{ID: *id, DeviceID: *dev, Serial: *serial, GroupTag: *tag, AssignedUser: *user, Status: *status,
		Error: *msg, ErrorCode: *code, GraphID: *graph, ImportID: *imp, PostTried: *tried, CreatedBy: *by,
		CreatedAt: *created, UpdatedAt: *updated}, nil
}

// AutopilotHash is the data of one CSV line or import.
type AutopilotHash struct {
	DeviceID  string
	Serial    string
	ProductID string
	Hash      string
}

// DeviceAutopilotHashes returns the stored hashes of the given devices that
// have one, in the order of ids.
func (s *Store) DeviceAutopilotHashes(ctx context.Context, ids []string) ([]AutopilotHash, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, d.serial, a.product_id, a.hardware_hash
		FROM unnest($1::uuid[]) WITH ORDINALITY AS u(id, n) JOIN devices d ON d.id = u.id JOIN device_autopilot a ON a.device_id = d.id
		WHERE a.hardware_hash <> '' ORDER BY u.n`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AutopilotHash])
}

// AutopilotCandidate is what registering needs to know about a device.
type AutopilotCandidate struct {
	ID          string
	GroupID     int64
	Platform    string
	Serial      string
	HasHash     bool
	InAutopilot bool // an Autopilot identity with its serial or Entra device ID
	Pending     bool // an import is pending
	Complete    bool // an import completed
}

const autopilotCandidateSelect = `SELECT d.id::text AS id, d.group_id, d.platform, d.serial, COALESCE(a.hardware_hash <> '', false) AS has_hash,
		EXISTS (SELECT 1 FROM intune_devices x WHERE x.autopilot_id <> '' AND (
			(intune_serial_key(d.serial) <> '' AND x.serial_key = intune_serial_key(d.serial))
			OR (a.entra_device_id <> '' AND x.azure_ad_device_id <> '' AND lower(x.azure_ad_device_id) = a.entra_device_id))) AS in_autopilot,
		EXISTS (SELECT 1 FROM intune_autopilot_imports p WHERE p.device_id = d.id AND p.status = 'pending') AS pending,
		EXISTS (SELECT 1 FROM intune_autopilot_imports p WHERE p.device_id = d.id AND p.status = 'complete') AS complete
	FROM devices d LEFT JOIN device_autopilot a ON a.device_id = d.id`

// AutopilotCandidates returns the candidates among ids (unknown ids are
// left out).
func (s *Store) AutopilotCandidates(ctx context.Context, ids []string) ([]AutopilotCandidate, error) {
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := parseUUID(id); ok {
			valid = append(valid, id)
		}
	}
	rows, err := s.pool.Query(ctx, autopilotCandidateSelect+` WHERE d.id = ANY($1::uuid[])`, valid)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AutopilotCandidate])
}

// AutopilotAutoCandidate is a device an auto-register rule applies to.
type AutopilotAutoCandidate struct {
	AutopilotCandidate
	GroupTag string
}

// AutopilotAutoCandidates returns the Windows devices with a hash in groups
// with auto-register on that are not in Autopilot and have no import at all.
// The contract says "no pending/complete import"; a failed import is left
// out too, or a device owned by another tenant would be posted again at
// every sync. A user can register it again by hand.
func (s *Store) AutopilotAutoCandidates(ctx context.Context, limit int) ([]AutopilotAutoCandidate, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.*, r.group_tag FROM (`+autopilotCandidateSelect+`
			WHERE d.platform = 'windows' AND a.hardware_hash <> '') c
		JOIN intune_autopilot_group_rules r ON r.group_id = c.group_id AND r.auto_register
		WHERE NOT c.in_autopilot AND NOT EXISTS (SELECT 1 FROM intune_autopilot_imports p WHERE p.device_id = c.id::uuid)
		ORDER BY c.id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AutopilotAutoCandidate{}
	for rows.Next() {
		var c AutopilotAutoCandidate
		if err := rows.Scan(&c.ID, &c.GroupID, &c.Platform, &c.Serial, &c.HasHash, &c.InAutopilot, &c.Pending, &c.Complete, &c.GroupTag); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Autopilot import states.
const (
	ImportPending  = "pending"
	ImportComplete = "complete"
	ImportError    = "error"
)

// AutopilotImport is one registration (the import object of the API).
type AutopilotImport struct {
	ID           int64     `json:"id"`
	DeviceID     string    `json:"deviceId"`
	Serial       string    `json:"serial"`
	GroupTag     string    `json:"groupTag"`
	AssignedUser string    `json:"assignedUser"`
	Status       string    `json:"status"`
	Error        string    `json:"error"`
	ErrorCode    string    `json:"errorCode"`
	GraphID      string    `json:"-"`
	ImportID     string    `json:"-"` // importId at Microsoft
	PostTried    bool      `json:"-"` // a post was tried, its answer may be lost
	CreatedBy    string    `json:"createdBy"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

const importCols = `p.id, p.device_id::text, p.serial, p.group_tag, p.assigned_user, p.status, p.error, p.error_code, p.graph_id,
	p.import_id, p.post_tried, p.created_by, p.created_at, p.updated_at`

func collectImports(rows pgx.Rows, extra ...any) ([]AutopilotImport, error) {
	defer rows.Close()
	out := []AutopilotImport{}
	for rows.Next() {
		var p AutopilotImport
		if err := rows.Scan(append([]any{&p.ID, &p.DeviceID, &p.Serial, &p.GroupTag, &p.AssignedUser, &p.Status, &p.Error,
			&p.ErrorCode, &p.GraphID, &p.ImportID, &p.PostTried, &p.CreatedBy, &p.CreatedAt, &p.UpdatedAt}, extra...)...); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CreateAutopilotImports stores new pending imports (DeviceID, Serial,
// GroupTag, AssignedUser, CreatedBy) and returns them with their ids.
func (s *Store) CreateAutopilotImports(ctx context.Context, in []AutopilotImport) ([]AutopilotImport, error) {
	if len(in) == 0 {
		return []AutopilotImport{}, nil
	}
	ids, serials, tags, users, by := make([]string, len(in)), make([]string, len(in)), make([]string, len(in)), make([]string, len(in)), make([]string, len(in))
	for i, p := range in {
		ids[i], serials[i], tags[i], users[i], by[i] = p.DeviceID, p.Serial, p.GroupTag, p.AssignedUser, p.CreatedBy
	}
	rows, err := s.pool.Query(ctx, `WITH p AS (INSERT INTO intune_autopilot_imports (device_id, serial, group_tag, assigned_user, created_by)
			SELECT * FROM unnest($1::uuid[], $2::text[], $3::text[], $4::text[], $5::text[]) RETURNING *)
		SELECT `+importCols+` FROM p ORDER BY p.id`, ids, serials, tags, users, by)
	if err != nil {
		return nil, err
	}
	return collectImports(rows)
}

// AutopilotImportQuery selects a page of imports.
type AutopilotImportQuery struct {
	Scope    Scope
	DeviceID string
	Status   string
	Limit    int // 0: all
	Offset   int
}

// ListAutopilotImports lists imports, newest first, of devices in scope.
func (s *Store) ListAutopilotImports(ctx context.Context, q AutopilotImportQuery) ([]AutopilotImport, int, error) {
	where, args := []string{"true"}, []any{}
	if !q.Scope.All {
		args = append(args, q.Scope.groups())
		where = append(where, "d.group_id = ANY($"+itoa(len(args))+"::bigint[])")
	}
	if q.DeviceID != "" {
		if _, ok := parseUUID(q.DeviceID); !ok {
			return []AutopilotImport{}, 0, nil
		}
		args = append(args, q.DeviceID)
		where = append(where, "p.device_id = $"+itoa(len(args))+"::uuid")
	}
	if q.Status != "" {
		args = append(args, q.Status)
		where = append(where, "p.status = $"+itoa(len(args)))
	}
	page := ""
	if q.Limit > 0 {
		args = append(args, q.Limit, max(q.Offset, 0))
		page = " LIMIT $" + itoa(len(args)-1) + " OFFSET $" + itoa(len(args))
	}
	cond := strings.Join(where, " AND ")
	rows, err := s.pool.Query(ctx, "SELECT "+importCols+", count(*) OVER () FROM intune_autopilot_imports p JOIN devices d ON d.id = p.device_id"+
		" WHERE "+cond+" ORDER BY p.created_at DESC, p.id DESC"+page, args...)
	if err != nil {
		return nil, 0, err
	}
	total := 0
	out, err := collectImports(rows, &total)
	if err != nil {
		return nil, 0, err
	}
	if len(out) == 0 && q.Limit > 0 && q.Offset > 0 {
		err = s.pool.QueryRow(ctx, "SELECT count(*) FROM intune_autopilot_imports p JOIN devices d ON d.id = p.device_id WHERE "+cond,
			args[:len(args)-2]...).Scan(&total)
	}
	return out, total, err
}

// PendingAutopilotImports returns the pending imports, oldest first.
func (s *Store) PendingAutopilotImports(ctx context.Context, limit int) ([]AutopilotImport, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+importCols+" FROM intune_autopilot_imports p WHERE p.status = 'pending'"+
		" ORDER BY p.created_at, p.id LIMIT $1", limit)
	if err != nil {
		return nil, err
	}
	return collectImports(rows)
}

// MarkAutopilotImportPosting records that the import is about to be posted:
// from then on a lost answer is looked up before it is posted again.
func (s *Store) MarkAutopilotImportPosting(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, "UPDATE intune_autopilot_imports SET post_tried = true WHERE id = $1 AND NOT post_tried", id)
	return err
}

// UpdateAutopilotImport records the progress of an import.
func (s *Store) UpdateAutopilotImport(ctx context.Context, id int64, status, graphID, errorCode, errorText string) error {
	_, err := s.pool.Exec(ctx, `UPDATE intune_autopilot_imports SET status = $2, graph_id = $3, error_code = $4, error = $5,
		updated_at = now() WHERE id = $1`, id, status, graphID, errorCode, errorText)
	return err
}

// ErrIdentifierConflict: a user with a limited scope acts on a serial number
// or Entra device ID that a device outside the scope reports too.
var ErrIdentifierConflict = errors.New("store: identifier reported by a device outside the scope")

// outOfScopeClaim holds when a FleetWarden device outside the device groups
// of parameter groups (bigint[]) reports serial key serialKey or Entra
// device ID entra (lower case; NULL or empty for none). The match of Intune
// rows to devices rests on these identifiers, which the agents report: a
// device in scope that reports the serial or Entra device ID of a device
// elsewhere must not let its user change or register that device's
// Autopilot identity.
func outOfScopeClaim(serialKey, entra, groups string) string {
	return `(EXISTS (SELECT 1 FROM devices o
			WHERE ` + serialKey + ` <> '' AND intune_serial_key(o.serial) = ` + serialKey + `
			AND o.group_id <> ALL(` + groups + `::bigint[]))
		OR EXISTS (SELECT 1 FROM device_autopilot oa JOIN devices o ON o.id = oa.device_id
			WHERE ` + entra + ` <> '' AND oa.entra_device_id = ` + entra + `
			AND o.group_id <> ALL(` + groups + `::bigint[])))`
}

// IntuneDeviceByAutopilotID returns the row of an Autopilot identity; with a
// limited scope only when it is matched to a device in scope (else
// ErrNotFound), and ErrIdentifierConflict when a device outside the scope
// reports its serial number or Entra device ID too.
func (s *Store) IntuneDeviceByAutopilotID(ctx context.Context, sc Scope, autopilotID string) (AutopilotRow, error) {
	cond, conflict, args := "i.autopilot_id = $1", "false", []any{autopilotID}
	if !sc.All {
		args = append(args, sc.groups())
		cond += " AND " + intuneInScope("$2")
		conflict = outOfScopeClaim("i.serial_key", "lower(i.azure_ad_device_id)", "$2")
	}
	var r AutopilotRow
	var clash bool
	err := s.pool.QueryRow(ctx, "SELECT i.id, i.serial, i.intune_id, i.group_tag, i.assigned_user, "+conflict+
		" FROM intune_devices i WHERE "+cond, args...).
		Scan(&r.ID, &r.Serial, &r.IntuneID, &r.GroupTag, &r.AssignedUser, &clash)
	if err == nil && clash {
		return r, ErrIdentifierConflict
	}
	return r, mapErr(err)
}

// AutopilotScopeConflicts returns the devices among ids whose serial number
// or Entra device ID a device outside the limited scope sc reports too (none
// for a full scope).
func (s *Store) AutopilotScopeConflicts(ctx context.Context, sc Scope, ids []string) ([]string, error) {
	if sc.All || len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT d.id::text FROM devices d LEFT JOIN device_autopilot a ON a.device_id = d.id
		WHERE d.id = ANY($1::uuid[]) AND `+outOfScopeClaim("intune_serial_key(d.serial)", "a.entra_device_id", "$2")+
		` ORDER BY d.id`, ids, sc.groups())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// AutopilotRow is the part of an Intune row the Autopilot routes need.
type AutopilotRow struct {
	ID           int64
	Serial       string
	IntuneID     string
	GroupTag     string
	AssignedUser string
}

// SetAutopilotProperties updates the stored group tag and/or assigned user
// (nil: unchanged) after a change in Autopilot, so the list shows them
// before the next sync.
func (s *Store) SetAutopilotProperties(ctx context.Context, autopilotID string, tag, user *string) error {
	_, err := s.pool.Exec(ctx, `UPDATE intune_devices SET group_tag = COALESCE($2, group_tag),
		assigned_user = COALESCE($3, assigned_user), updated_at = now() WHERE autopilot_id = $1`, autopilotID, tag, user)
	return err
}

// ForgetAutopilotIdentity drops a removed Autopilot identity from its row,
// and the row when it has no Intune device either.
func (s *Store) ForgetAutopilotIdentity(ctx context.Context, autopilotID string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM intune_devices WHERE autopilot_id = $1 AND intune_id = ''", autopilotID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE intune_devices SET autopilot_id = '', group_tag = '', enrollment_state = '', assigned_user = '',
			updated_at = now()
			WHERE autopilot_id = $1`, autopilotID)
		return err
	})
}

// AutopilotGroupRule is the group tag of a device group.
type AutopilotGroupRule struct {
	GroupID      int64  `json:"groupId"`
	GroupTag     string `json:"groupTag"`
	AutoRegister bool   `json:"autoRegister"`
}

// AutopilotGroupRules lists the rules of the groups in scope.
func (s *Store) AutopilotGroupRules(ctx context.Context, sc Scope) ([]AutopilotGroupRule, error) {
	cond, args := "true", []any{}
	if !sc.All {
		cond, args = "group_id = ANY($1::bigint[])", []any{sc.groups()}
	}
	rows, err := s.pool.Query(ctx, "SELECT group_id, group_tag, auto_register FROM intune_autopilot_group_rules WHERE "+cond+
		" ORDER BY group_id", args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AutopilotGroupRule])
}

// ReplaceAutopilotGroupRules replaces the rules of the groups in scope.
func (s *Store) ReplaceAutopilotGroupRules(ctx context.Context, sc Scope, rules []AutopilotGroupRule) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if sc.All {
			_, err = tx.Exec(ctx, "DELETE FROM intune_autopilot_group_rules")
		} else {
			_, err = tx.Exec(ctx, "DELETE FROM intune_autopilot_group_rules WHERE group_id = ANY($1::bigint[])", sc.groups())
		}
		if err != nil {
			return err
		}
		for _, r := range rules {
			if _, err := tx.Exec(ctx, `INSERT INTO intune_autopilot_group_rules (group_id, group_tag, auto_register) VALUES ($1, $2, $3)`,
				r.GroupID, r.GroupTag, r.AutoRegister); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}
