package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- Microsoft Intune (part 3): MDM state, enrollment jobs, conflicts ----

// MDMReading is the MDM state an agent reported, already checked.
type MDMReading struct {
	Enrolled    bool
	Provider    string
	UPN         string
	EnrolledAt  *time.Time
	PolicyAreas []string
	Enforced    []string
}

// SaveDeviceMDM stores the MDM state of a device.
func (s *Store) SaveDeviceMDM(ctx context.Context, deviceID string, r MDMReading) error {
	if r.PolicyAreas == nil {
		r.PolicyAreas = []string{}
	}
	if r.Enforced == nil {
		r.Enforced = []string{}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO device_mdm (device_id, enrolled, provider, upn, enrolled_at, policy_areas, enforced_areas, overlap_areas, reported_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
		ON CONFLICT (device_id) DO UPDATE SET enrolled = EXCLUDED.enrolled, provider = EXCLUDED.provider, upn = EXCLUDED.upn,
			enrolled_at = EXCLUDED.enrolled_at, policy_areas = EXCLUDED.policy_areas, enforced_areas = EXCLUDED.enforced_areas,
			overlap_areas = EXCLUDED.overlap_areas, reported_at = now()`,
		deviceID, r.Enrolled, r.Provider, r.UPN, r.EnrolledAt, r.PolicyAreas, r.Enforced, areaOverlap(r.PolicyAreas, r.Enforced))
	return err
}

// areaOverlap returns the areas in both lists, in the order of a.
func areaOverlap(a, b []string) []string {
	out := []string{}
	for _, x := range a {
		if slices.Contains(b, x) && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// DeviceMDMState is the MDM state of a device as the API shows it.
// EnrolledAt is RFC 3339 or "" (the contract's shape).
type DeviceMDMState struct {
	Enrolled    bool      `json:"enrolled"`
	Provider    string    `json:"provider"`
	UPN         string    `json:"upn"`
	EnrolledAt  string    `json:"enrolledAt"`
	PolicyAreas []string  `json:"policyAreas"`
	ReportedAt  time.Time `json:"reportedAt"`
	// InIntune: Intune lists the device as a managed device (see
	// MDMManagedDevices). An enrollment the PC reports without it is not
	// trusted: the agent keeps enforcing the areas set to "intune".
	InIntune bool `json:"inIntune"`
}

// DeviceMDM returns the MDM state a device reported; nil when it reported
// none.
func (s *Store) DeviceMDM(ctx context.Context, deviceID string) (*DeviceMDMState, error) {
	if _, ok := parseUUID(deviceID); !ok {
		return nil, nil
	}
	var m DeviceMDMState
	var at *time.Time
	err := s.pool.QueryRow(ctx, `SELECT enrolled, provider, upn, enrolled_at, policy_areas, reported_at
		FROM device_mdm WHERE device_id = $1`, deviceID).Scan(&m.Enrolled, &m.Provider, &m.UPN, &at, &m.PolicyAreas, &m.ReportedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if at != nil {
		m.EnrolledAt = at.UTC().Format(time.RFC3339)
	}
	return &m, nil
}

// MDMManagedDevices returns the devices that last reported an MDM
// enrollment and that Intune lists as a managed device: matched (rule of
// intuneOfDevice) to an Intune row with an intune_id. A local administrator
// can fake the enrollment on the PC, not the managed device in Intune, so
// only these devices leave policy areas to Intune. ids narrows the result
// (nil: every device); it reads only the MDM-enrolled devices, two index
// lookups each.
func (s *Store) MDMManagedDevices(ctx context.Context, ids []string) ([]string, error) {
	cond, args := "", []any{}
	if ids != nil {
		valid := make([]string, 0, len(ids))
		for _, id := range ids {
			if _, ok := parseUUID(id); ok {
				valid = append(valid, id)
			}
		}
		if len(valid) == 0 {
			return []string{}, nil
		}
		cond, args = " AND m.device_id = ANY($1::uuid[])", []any{valid}
	}
	rows, err := s.pool.Query(ctx, `SELECT d.id::text FROM device_mdm m JOIN devices d ON d.id = m.device_id `+intuneOfDevice+`
		WHERE m.enrolled AND i.intune_id <> ''`+cond, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// EnrollCandidate is what an enrollment needs to know about a device.
type EnrollCandidate struct {
	ID          string
	Hostname    string
	GroupID     int64
	Platform    string
	Serial      string
	EntraJoined bool // the agent reported an Entra device ID
	MDMEnrolled bool // the agent reported an MDM enrollment
	InIntune    bool // matched to an Intune managed device
	InAutopilot bool // matched to an Autopilot identity
	OpenJob     bool // an enrollment job is queued or running
}

// EnrollCandidates returns the candidates among ids (unknown ids are left
// out).
func (s *Store) EnrollCandidates(ctx context.Context, ids []string) ([]EnrollCandidate, error) {
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := parseUUID(id); ok {
			valid = append(valid, id)
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, d.hostname, d.group_id, d.platform, d.serial,
			COALESCE(a.entra_device_id <> '', false), COALESCE(m.enrolled, false),
			EXISTS (SELECT 1 FROM intune_enroll_jobs j WHERE j.device_id = d.id AND j.status IN ('queued', 'running'))
		FROM devices d LEFT JOIN device_autopilot a ON a.device_id = d.id LEFT JOIN device_mdm m ON m.device_id = d.id
		WHERE d.id = ANY($1::uuid[])`, valid)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (EnrollCandidate, error) {
		var c EnrollCandidate
		err := row.Scan(&c.ID, &c.Hostname, &c.GroupID, &c.Platform, &c.Serial, &c.EntraJoined, &c.MDMEnrolled, &c.OpenJob)
		return c, err
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	// The Intune row of each device, by the matching rule of intuneOfDevice.
	rows, err = s.pool.Query(ctx, `SELECT d.id::text, i.intune_id <> '', i.autopilot_id <> '' FROM devices d `+intuneOfDevice+`
		WHERE d.id = ANY($1::uuid[])`, valid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	idx := map[string]int{}
	for i, c := range out {
		idx[c.ID] = i
	}
	for rows.Next() {
		var id string
		var inIntune, inPilot bool
		if err := rows.Scan(&id, &inIntune, &inPilot); err != nil {
			return nil, err
		}
		if i, ok := idx[id]; ok {
			out[i].InIntune, out[i].InAutopilot = inIntune, inPilot
		}
	}
	return out, rows.Err()
}

// Enrollment job states.
const (
	EnrollQueued   = "queued"
	EnrollRunning  = "running"
	EnrollEnrolled = "enrolled"
	EnrollError    = "error"
)

// EnrollJob is one enrollment of a device in Intune.
type EnrollJob struct {
	ID        int64     `json:"id"`
	DeviceID  string    `json:"deviceId"`
	Hostname  string    `json:"hostname"`
	Method    string    `json:"method"`
	Status    string    `json:"status"`
	Step      string    `json:"step"`
	Error     string    `json:"error"`
	ErrorCode string    `json:"errorCode"` // stable code next to Error (agentproto.EnrollErr...)
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// enrollJobCols needs devices d joined on j.device_id.
const enrollJobCols = `j.id, j.device_id::text, d.hostname, j.method, j.status, j.step, j.error, j.error_code, j.created_by, j.created_at, j.updated_at`

func collectEnrollJobs(rows pgx.Rows, extra ...any) ([]EnrollJob, error) {
	defer rows.Close()
	out := []EnrollJob{}
	for rows.Next() {
		var j EnrollJob
		if err := rows.Scan(append([]any{&j.ID, &j.DeviceID, &j.Hostname, &j.Method, &j.Status, &j.Step, &j.Error, &j.ErrorCode, &j.CreatedBy,
			&j.CreatedAt, &j.UpdatedAt}, extra...)...); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// CreateEnrollJobs stores new jobs (DeviceID, Method, Status, Step,
// CreatedBy) and returns them with their ids.
func (s *Store) CreateEnrollJobs(ctx context.Context, in []EnrollJob) ([]EnrollJob, error) {
	if len(in) == 0 {
		return []EnrollJob{}, nil
	}
	n := len(in)
	devs, methods, states, steps, by := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	for i, j := range in {
		devs[i], methods[i], states[i], steps[i], by[i] = j.DeviceID, j.Method, j.Status, j.Step, j.CreatedBy
		if states[i] == "" {
			states[i] = EnrollQueued
		}
	}
	rows, err := s.pool.Query(ctx, `WITH j AS (INSERT INTO intune_enroll_jobs (device_id, method, status, step, created_by)
			SELECT * FROM unnest($1::uuid[], $2::text[], $3::text[], $4::text[], $5::text[]) RETURNING *)
		SELECT `+enrollJobCols+` FROM j JOIN devices d ON d.id = j.device_id ORDER BY j.id`, devs, methods, states, steps, by)
	if err != nil {
		return nil, err
	}
	return collectEnrollJobs(rows)
}

// UpdateEnrollJob changes an open job of a device; false when the device has
// no such job (finished, another device's or unknown). A final status
// (enrolled, error) also replaces the server's timeout: the agent may report
// after the server gave up (offline, or its own 24 hours started later), and
// its final word is never lost.
func (s *Store) UpdateEnrollJob(ctx context.Context, id int64, deviceID, status, step, errText, errCode string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE intune_enroll_jobs SET status = $3, step = $4, error = $5, error_code = $6, updated_at = now()
		WHERE id = $1 AND device_id = $2::uuid AND (status IN ('queued', 'running')
			OR ($3 IN ('enrolled', 'error') AND status = 'error' AND error_code = 'timeout'))`, id, deviceID, status, step, errText, errCode)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// SetEnrollJobRegistration records the OS deployment registration of a
// reinstall job.
func (s *Store) SetEnrollJobRegistration(ctx context.Context, id, regID int64) error {
	_, err := s.pool.Exec(ctx, "UPDATE intune_enroll_jobs SET osd_registration_id = $2 WHERE id = $1", id, regID)
	return err
}

// EnrollJobQuery selects a page of enrollment jobs.
type EnrollJobQuery struct {
	Scope    Scope
	DeviceID string
	Status   string
	Limit    int // 0: all
	Offset   int
}

// ListEnrollJobs lists jobs of devices in scope, newest first, with the
// number before paging.
func (s *Store) ListEnrollJobs(ctx context.Context, q EnrollJobQuery) ([]EnrollJob, int, error) {
	where, args := []string{"true"}, []any{}
	if !q.Scope.All {
		args = append(args, q.Scope.groups())
		where = append(where, "d.group_id = ANY($"+itoa(len(args))+"::bigint[])")
	}
	if q.DeviceID != "" {
		if _, ok := parseUUID(q.DeviceID); !ok {
			return []EnrollJob{}, 0, nil
		}
		args = append(args, q.DeviceID)
		where = append(where, "j.device_id = $"+itoa(len(args))+"::uuid")
	}
	if q.Status != "" {
		args = append(args, q.Status)
		where = append(where, "j.status = $"+itoa(len(args)))
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM intune_enroll_jobs j JOIN devices d ON d.id = j.device_id WHERE "+cond,
		args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	page := ""
	if q.Limit > 0 {
		args = append(args, q.Limit, max(q.Offset, 0))
		page = " LIMIT $" + itoa(len(args)-1) + " OFFSET $" + itoa(len(args))
	}
	rows, err := s.pool.Query(ctx, "SELECT "+enrollJobCols+" FROM intune_enroll_jobs j JOIN devices d ON d.id = j.device_id WHERE "+
		cond+" ORDER BY j.created_at DESC, j.id DESC"+page, args...)
	if err != nil {
		return nil, 0, err
	}
	out, err := collectEnrollJobs(rows)
	return out, total, err
}

// FinishEnrolledJobs marks open jobs enrolled whose device is now matched to
// an Intune managed device, or reported an MDM enrollment after the job
// started; only the jobs of deviceID unless it is "". It returns the jobs it
// finished.
func (s *Store) FinishEnrolledJobs(ctx context.Context, deviceID string) ([]EnrollJob, error) {
	// One device: an index scan on intune_enroll_jobs_device (a single
	// statement with "$1 = '' OR ..." would not use it).
	cond, args := "", []any{}
	if deviceID != "" {
		if _, ok := parseUUID(deviceID); !ok {
			return []EnrollJob{}, nil
		}
		cond, args = " AND j.device_id = $1::uuid", []any{deviceID}
	}
	rows, err := s.pool.Query(ctx, `WITH j AS (UPDATE intune_enroll_jobs j SET status = 'enrolled', step = 'enrolled', error = '', error_code = '',
				updated_at = now()
			WHERE j.status IN ('queued', 'running')`+cond+` AND (
				EXISTS (SELECT 1 FROM devices d `+intuneOfDevice+` WHERE d.id = j.device_id AND i.intune_id <> '')
				OR EXISTS (SELECT 1 FROM device_mdm m WHERE m.device_id = j.device_id AND m.enrolled AND m.reported_at > j.created_at))
			RETURNING *)
		SELECT `+enrollJobCols+` FROM j JOIN devices d ON d.id = j.device_id`, args...)
	if err != nil {
		return nil, err
	}
	return collectEnrollJobs(rows)
}

// TimeoutEnrollJobs ends with error timeout the open jobs started before
// before, and the open reinstall jobs started before reinstallBefore (which
// must not be later than before). The partial index intune_enroll_jobs_open
// serves it.
func (s *Store) TimeoutEnrollJobs(ctx context.Context, before, reinstallBefore time.Time) ([]EnrollJob, error) {
	rows, err := s.pool.Query(ctx, `WITH j AS (UPDATE intune_enroll_jobs SET status = 'error', error = 'timeout', error_code = 'timeout', updated_at = now()
			WHERE status IN ('queued', 'running') AND created_at < $1 AND (method <> 'reinstall' OR created_at < $2) RETURNING *)
		SELECT `+enrollJobCols+` FROM j JOIN devices d ON d.id = j.device_id`, before, reinstallBefore)
	if err != nil {
		return nil, err
	}
	return collectEnrollJobs(rows)
}

// IntuneConflict is a policy area FleetWarden enforces on a device that
// also reports MDM policies for it.
type IntuneConflict struct {
	DeviceID string `json:"deviceId"`
	Hostname string `json:"hostname"`
	Area     string `json:"area"`
	Owner    string `json:"owner"`
}

// IntuneConflictQuery selects conflicts. Owners maps each area that can
// conflict to its owner setting; areas left out (owned by Intune, whose
// enforcement FleetWarden pauses) never conflict.
type IntuneConflictQuery struct {
	Scope    Scope
	Owners   map[string]string
	DeviceID string
	Limit    int // 0: all
	Offset   int
}

// IntuneConflicts lists the conflicts of the devices in scope, by host name
// and area, with the number before paging. It reads only the devices with
// an overlap (overlap_areas, partial index device_mdm_overlap; materialized
// first, so the planner does not walk every device in host name order) and
// counts in the same statement.
func (s *Store) IntuneConflicts(ctx context.Context, q IntuneConflictQuery) ([]IntuneConflict, int, error) {
	areas, owners := []string{}, []string{}
	for a, o := range q.Owners {
		areas, owners = append(areas, a), append(owners, o)
	}
	mdmWhere, where, args := "", "true", []any{areas, owners}
	if q.DeviceID != "" {
		if _, ok := parseUUID(q.DeviceID); !ok {
			return []IntuneConflict{}, 0, nil
		}
		args = append(args, q.DeviceID)
		mdmWhere = " AND m.device_id = $" + itoa(len(args)) + "::uuid"
	}
	if !q.Scope.All {
		args = append(args, q.Scope.groups())
		where = "d.group_id = ANY($" + itoa(len(args)) + "::bigint[])"
	}
	from := ` FROM c JOIN devices d ON d.id = c.device_id WHERE ` + where
	with := `WITH c AS MATERIALIZED (SELECT m.device_id, a.area, o.owner FROM device_mdm m
			CROSS JOIN LATERAL unnest(m.overlap_areas) a(area)
			JOIN unnest($1::text[], $2::text[]) o(area, owner) ON o.area = a.area
			WHERE m.overlap_areas <> '{}'` + mdmWhere + `) `
	page := ""
	if q.Limit > 0 {
		args = append(args, q.Limit, max(q.Offset, 0))
		page = " LIMIT $" + itoa(len(args)-1) + " OFFSET $" + itoa(len(args))
	}
	rows, err := s.pool.Query(ctx, with+"SELECT d.id::text, d.hostname, c.area, c.owner, count(*) OVER ()"+from+
		" ORDER BY lower(d.hostname), d.id, c.area"+page, args...)
	if err != nil {
		return nil, 0, err
	}
	out := []IntuneConflict{}
	total := 0
	for rows.Next() {
		var c IntuneConflict
		if err := rows.Scan(&c.DeviceID, &c.Hostname, &c.Area, &c.Owner, &total); err != nil {
			rows.Close()
			return nil, 0, err
		}
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(out) == 0 && q.Limit > 0 && q.Offset > 0 {
		// A page past the end: count apart.
		if err := s.pool.QueryRow(ctx, with+"SELECT count(*)"+from, args[:len(args)-2]...).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	return out, total, nil
}

// ---- OS deployment: hand-over to Autopilot ----

// SetOSDProfileAutopilotHandover sets the Autopilot hand-over option of an
// OS deployment profile.
func (s *Store) SetOSDProfileAutopilotHandover(ctx context.Context, id int64, on bool) error {
	return execOne(ctx, s, "UPDATE osd_profiles SET autopilot_handover = $2 WHERE id = $1", id, on)
}

// OSDHandoverProfiles returns the ids of the profiles with Autopilot
// hand-over.
func (s *Store) OSDHandoverProfiles(ctx context.Context) ([]int64, error) {
	rows, err := s.pool.Query(ctx, "SELECT id FROM osd_profiles WHERE autopilot_handover ORDER BY id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
