package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rhisijmuiden/fleetwarden/internal/intune"
)

// ---- Microsoft Intune ----
//
// The FleetWarden device of an Intune row is not stored but joined when read:
// the device whose intune_serial_key(serial) equals the row's serial_key
// (index devices_intune_serial), the most recently seen one when several
// share a serial, then the lowest id. When no device has the serial, the
// device whose Entra device ID (device_autopilot, reported by the agent)
// equals the row's azure_ad_device_id, by the same order (part 2). A device
// that enrols or changes its serial is therefore matched at once, and a
// deleted one drops out at once.

// The rule is written twice, once per direction, and the two must agree
// (TestIntuneMatchBothWays checks that on random data):
//
//   - from the row (list, counts, scope): intuneMatchOf, two index lookups
//     per row, the Entra one only when the serial finds no device (COALESCE
//     stops at the first non-NULL argument);
//   - from the device (device list, device page): intuneOfDevice, which
//     looks up only the rows the device can win, by its serial key and by
//     its Entra device ID, as a UNION ALL of two index lookups. An OR of the
//     two in one join can use neither index and made the planner work out
//     the match of every row first (EXPLAIN: seq scan on intune_devices plus
//     2,600 subplan runs for a page of 100 devices).

// intuneBeats orders the devices that compete for one row: the most
// recently seen first, then the lowest id. o beats d when it holds.
const intuneBeats = `(o.last_seen_at > d.last_seen_at OR (o.last_seen_at = d.last_seen_at AND o.id < d.id))`

// intuneMatchOf is column col of the matched FleetWarden device of
// intune_devices i, NULL without a match. col must be NOT NULL in devices,
// or COALESCE would fall through to the Entra match.
func intuneMatchOf(col string) string {
	return `COALESCE(
		(SELECT d.` + col + ` FROM devices d
			WHERE intune_serial_key(d.serial) = i.serial_key AND intune_serial_key(d.serial) <> ''
			ORDER BY d.last_seen_at DESC, d.id LIMIT 1),
		(SELECT d.` + col + ` FROM device_autopilot a JOIN devices d ON d.id = a.device_id
			WHERE i.azure_ad_device_id <> '' AND a.entra_device_id <> '' AND a.entra_device_id = lower(i.azure_ad_device_id)
			ORDER BY d.last_seen_at DESC, d.id LIMIT 1))`
}

// intuneMatch joins the matched FleetWarden device of intune_devices i as
// m.id (NULL without a match).
var intuneMatch = `LEFT JOIN LATERAL (SELECT ` + intuneMatchOf("id") + ` AS id) m ON true`

// intuneHasDevice holds for intune_devices i with a matched device: two
// existence probes, cheaper than intuneMatchOf where only that matters.
// device_autopilot rows always have their device (foreign key, cascade).
const intuneHasDevice = `(EXISTS (SELECT 1 FROM devices d
			WHERE intune_serial_key(d.serial) = i.serial_key AND intune_serial_key(d.serial) <> '')
		OR (i.azure_ad_device_id <> '' AND EXISTS (SELECT 1 FROM device_autopilot a
			WHERE a.entra_device_id <> '' AND a.entra_device_id = lower(i.azure_ad_device_id))))`

// intuneInScope holds for intune_devices i whose matched device lies in the
// device groups of the given parameter (bigint[]). Rows without a match
// never hold: only users with full scope see devices that exist only in
// Intune or Autopilot.
func intuneInScope(param string) string {
	return intuneMatchOf("group_id") + ` = ANY(` + param + `::bigint[])`
}

// intuneOfDevice joins to device d the row it matches as i (none: the device
// drops out), with i.by_serial telling how. A device can win a row by its
// serial and another by its Entra device ID; the serial one is shown, then
// the lowest row id.
const intuneOfDevice = `LEFT JOIN device_autopilot da ON da.device_id = d.id AND da.entra_device_id <> ''
	JOIN LATERAL (
		(SELECT x.*, true AS by_serial FROM intune_devices x
			WHERE intune_serial_key(d.serial) <> '' AND x.serial_key = intune_serial_key(d.serial)
			AND NOT EXISTS (SELECT 1 FROM devices o
				WHERE intune_serial_key(o.serial) = intune_serial_key(d.serial) AND intune_serial_key(o.serial) <> ''
				AND ` + intuneBeats + `))
		UNION ALL
		(SELECT x.*, false FROM intune_devices x
			WHERE x.azure_ad_device_id <> '' AND lower(x.azure_ad_device_id) = da.entra_device_id
			AND NOT EXISTS (SELECT 1 FROM devices o
				WHERE intune_serial_key(o.serial) = x.serial_key AND intune_serial_key(o.serial) <> '')
			AND NOT EXISTS (SELECT 1 FROM device_autopilot oa JOIN devices o ON o.id = oa.device_id
				WHERE oa.entra_device_id <> '' AND oa.entra_device_id = da.entra_device_id AND ` + intuneBeats + `))
		ORDER BY by_serial DESC, id LIMIT 1) i ON true`

const intuneCols = `i.id, i.serial_key, i.serial, i.intune_id, i.autopilot_id, i.azure_ad_device_id, i.device_name, i.manufacturer,
	i.model, i.os_version, i.compliance_state, i.management_agent, i.user_principal_name, i.last_sync_at, i.enrolled_at,
	i.group_tag, i.enrollment_state, i.assigned_user`

func scanIntuneDevice(row pgx.Row, extra ...any) (intune.Device, error) {
	var d intune.Device
	var fleet *string
	dest := append([]any{&d.ID, &d.Key, &d.Serial, &d.IntuneID, &d.AutopilotID, &d.AzureADDeviceID, &d.DeviceName, &d.Manufacturer,
		&d.Model, &d.OSVersion, &d.ComplianceState, &d.ManagementAgent, &d.UserPrincipalName, &d.LastSyncDateTime,
		&d.EnrolledDateTime, &d.GroupTag, &d.EnrollmentState, &d.AssignedUser, &fleet}, extra...)
	err := row.Scan(dest...)
	if fleet != nil {
		d.FleetDeviceID = *fleet
	}
	return d, mapErr(err)
}

// ReplaceIntuneDevices stores the result of a sync in two statements: the
// rows are upserted by their key (rows whose values did not change are not
// rewritten) and rows no longer in Intune or Autopilot are deleted. The keys
// in rows must be unique, as intune.Merge returns them.
func (s *Store) ReplaceIntuneDevices(ctx context.Context, rows []intune.Device) error {
	n := len(rows)
	var (
		keys, serials, intuneIDs, pilotIDs, aadIDs, names = make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
		makers, models, osVers, compliance, agents, upns  = make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
		tags, states, assigned                            = make([]string, n), make([]string, n), make([]string, n)
		lastSync, enrolled                                = make([]*time.Time, n), make([]*time.Time, n)
	)
	for i, d := range rows {
		keys[i], serials[i], intuneIDs[i], pilotIDs[i], aadIDs[i], names[i] = d.Key, d.Serial, d.IntuneID, d.AutopilotID, d.AzureADDeviceID, d.DeviceName
		makers[i], models[i], osVers[i], compliance[i], agents[i], upns[i] = d.Manufacturer, d.Model, d.OSVersion, d.ComplianceState, d.ManagementAgent, d.UserPrincipalName
		tags[i], states[i], lastSync[i], enrolled[i] = d.GroupTag, d.EnrollmentState, d.LastSyncDateTime, d.EnrolledDateTime
		assigned[i] = d.AssignedUser
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO intune_devices AS t (serial_key, serial, intune_id, autopilot_id, azure_ad_device_id,
				device_name, manufacturer, model, os_version, compliance_state, management_agent, user_principal_name, group_tag,
				enrollment_state, last_sync_at, enrolled_at, assigned_user)
			SELECT * FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::text[],
				$9::text[], $10::text[], $11::text[], $12::text[], $13::text[], $14::text[], $15::timestamptz[], $16::timestamptz[],
				$17::text[])
			ON CONFLICT (serial_key) DO UPDATE SET serial = EXCLUDED.serial, intune_id = EXCLUDED.intune_id,
				autopilot_id = EXCLUDED.autopilot_id, azure_ad_device_id = EXCLUDED.azure_ad_device_id,
				device_name = EXCLUDED.device_name, manufacturer = EXCLUDED.manufacturer, model = EXCLUDED.model,
				os_version = EXCLUDED.os_version, compliance_state = EXCLUDED.compliance_state,
				management_agent = EXCLUDED.management_agent, user_principal_name = EXCLUDED.user_principal_name,
				group_tag = EXCLUDED.group_tag, enrollment_state = EXCLUDED.enrollment_state,
				last_sync_at = EXCLUDED.last_sync_at, enrolled_at = EXCLUDED.enrolled_at,
				assigned_user = EXCLUDED.assigned_user, updated_at = now()
			WHERE (t.serial, t.intune_id, t.autopilot_id, t.azure_ad_device_id, t.device_name, t.manufacturer, t.model,
				t.os_version, t.compliance_state, t.management_agent, t.user_principal_name, t.group_tag, t.enrollment_state,
				t.last_sync_at, t.enrolled_at, t.assigned_user)
				IS DISTINCT FROM (EXCLUDED.serial, EXCLUDED.intune_id, EXCLUDED.autopilot_id, EXCLUDED.azure_ad_device_id,
				EXCLUDED.device_name, EXCLUDED.manufacturer, EXCLUDED.model, EXCLUDED.os_version, EXCLUDED.compliance_state,
				EXCLUDED.management_agent, EXCLUDED.user_principal_name, EXCLUDED.group_tag, EXCLUDED.enrollment_state,
				EXCLUDED.last_sync_at, EXCLUDED.enrolled_at, EXCLUDED.assigned_user)`,
			keys, serials, intuneIDs, pilotIDs, aadIDs, names, makers, models, osVers, compliance, agents, upns, tags, states,
			lastSync, enrolled, assigned); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM intune_devices WHERE NOT (serial_key = ANY($1::text[]))", keys)
		return err
	})
}

// IntuneFilter narrows the Intune device list.
type IntuneFilter string

// Intune list filters.
const (
	IntuneAll           IntuneFilter = "all"
	IntuneMatched       IntuneFilter = "matched"
	IntuneOnly          IntuneFilter = "intune-only"    // no FleetWarden agent
	IntuneAutopilotOnly IntuneFilter = "autopilot-only" // Autopilot without managed device
)

// IntuneQuery selects a page of the Intune device list.
type IntuneQuery struct {
	// Scope limits the rows to those matched to a device in the user's
	// groups; with a limited scope unmatched rows are left out.
	Scope  Scope
	Filter IntuneFilter
	Search string // serial, name, user, model, group tag
	Limit  int    // 0: all rows
	Offset int
}

// ListIntuneDevices lists the imported devices, filtered and searched, with
// the number of rows that match before paging.
func (s *Store) ListIntuneDevices(ctx context.Context, q IntuneQuery) ([]intune.Device, int, error) {
	where := []string{"true"}
	args := []any{}
	switch q.Filter {
	case IntuneMatched:
		where = append(where, intuneHasDevice)
	case IntuneOnly:
		where = append(where, "NOT "+intuneHasDevice)
	case IntuneAutopilotOnly:
		where = append(where, "i.autopilot_id <> '' AND i.intune_id = ''")
	}
	if !q.Scope.All {
		args = append(args, q.Scope.groups())
		where = append(where, intuneInScope("$"+itoa(len(args))))
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		args = append(args, "%"+likeEscape(search)+"%")
		p := "$" + itoa(len(args))
		where = append(where, "(i.serial ILIKE "+p+" OR i.device_name ILIKE "+p+" OR i.user_principal_name ILIKE "+p+
			" OR i.model ILIKE "+p+" OR i.group_tag ILIKE "+p+")")
	}
	page := ""
	if q.Limit > 0 {
		args = append(args, q.Limit, max(q.Offset, 0))
		page = " LIMIT $" + itoa(len(args)-1) + " OFFSET $" + itoa(len(args))
	}
	// Filter, count and page on intune_devices alone; only the rows of the
	// page are joined to their device.
	rows, err := s.pool.Query(ctx, "SELECT "+intuneCols+", m.id::text, i.total FROM (SELECT *, count(*) OVER () AS total"+
		" FROM intune_devices i WHERE "+strings.Join(where, " AND ")+" ORDER BY lower(device_name), serial_key"+page+") i "+
		intuneMatch+" ORDER BY lower(i.device_name), i.serial_key", args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []intune.Device{}
	total := 0
	for rows.Next() {
		d, err := scanIntuneDevice(rows, &total)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(out) == 0 && q.Limit > 0 && q.Offset > 0 {
		// Past the end: count(*) OVER () had no row to ride on.
		err = s.pool.QueryRow(ctx, "SELECT count(*) FROM intune_devices i WHERE "+strings.Join(where, " AND "),
			args[:len(args)-2]...).Scan(&total)
	}
	return out, total, err
}

// IntuneDeviceByFleetID returns the row matched to a FleetWarden device.
func (s *Store) IntuneDeviceByFleetID(ctx context.Context, deviceID string) (intune.Device, error) {
	if _, ok := parseUUID(deviceID); !ok {
		return intune.Device{}, ErrNotFound
	}
	return scanIntuneDevice(s.pool.QueryRow(ctx, "SELECT "+intuneCols+", d.id::text FROM devices d "+intuneOfDevice+
		" WHERE d.id = $1::uuid", deviceID))
}

// IntuneCounts are the row counts shown with the Intune settings.
type IntuneCounts struct {
	Total         int // imported rows
	Matched       int // with a FleetWarden device
	IntuneOnly    int // without a FleetWarden device
	AutopilotOnly int // Autopilot record without Intune managed device
}

// IntuneCounts counts the imported rows per list filter in one statement.
// With a limited scope only the rows the user can list count (those matched
// to a device in scope), as in ListIntuneDevices: IntuneOnly is then 0.
func (s *Store) IntuneCounts(ctx context.Context, sc Scope) (IntuneCounts, error) {
	var c IntuneCounts
	cond, args := "true", []any{}
	if !sc.All {
		cond, args = intuneInScope("$1"), []any{sc.groups()}
	}
	err := s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE m),
			count(*) FILTER (WHERE autopilot_id <> '' AND intune_id = '')
		FROM (SELECT i.autopilot_id, i.intune_id, `+intuneHasDevice+` AS m FROM intune_devices i WHERE `+cond+`) x`,
		args...).Scan(&c.Total, &c.Matched, &c.AutopilotOnly)
	c.IntuneOnly = c.Total - c.Matched
	return c, err
}

// IntuneSummary is the Intune state shown in the device list.
type IntuneSummary struct {
	Enrolled        bool       `json:"enrolled"`
	ComplianceState string     `json:"complianceState"`
	LastSync        *time.Time `json:"lastSync"`
	Autopilot       bool       `json:"autopilot"`
	GroupTag        string     `json:"groupTag"`
	// MDMEnrolled: the agent reports an MDM enrollment (part 3).
	MDMEnrolled bool `json:"mdmEnrolled"`
}

// IntuneSummaries returns the Intune state of the matched devices among ids
// (and, part 3, of devices that report an MDM enrollment without a match),
// in two statements.
func (s *Store) IntuneSummaries(ctx context.Context, ids []string) (map[string]IntuneSummary, error) {
	out := map[string]IntuneSummary{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, i.intune_id <> '', i.compliance_state, i.last_sync_at,
			i.autopilot_id <> '', i.group_tag, COALESCE((SELECT m.enrolled FROM device_mdm m WHERE m.device_id = d.id), false)
		FROM devices d `+intuneOfDevice+`
		WHERE d.id = ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var v IntuneSummary
		if err := rows.Scan(&id, &v.Enrolled, &v.ComplianceState, &v.LastSync, &v.Autopilot, &v.GroupTag, &v.MDMEnrolled); err != nil {
			return nil, err
		}
		out[id] = v
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Part 3: a device that reports an MDM enrollment but matches no Intune
	// row (not synced yet, or another tenant) gets the field too.
	rows, err = s.pool.Query(ctx, "SELECT device_id::text FROM device_mdm WHERE enrolled AND device_id = ANY($1::uuid[])", ids)
	if err != nil {
		return nil, err
	}
	enrolled, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range enrolled {
		if _, ok := out[id]; !ok {
			out[id] = IntuneSummary{MDMEnrolled: true}
		}
	}
	return out, err
}
