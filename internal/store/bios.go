package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// ---- reports ----

// BIOSUpdate is what a BIOS report changes.
type BIOSUpdate struct {
	DeviceID    string
	CollectedAt time.Time
	Vendor      string
	Interface   string
	Admin       *bool
	PowerOn     *bool
	CanSetFirst bool
	Settings    int
	Report      json.RawMessage
}

// SaveBIOS stores a BIOS report.
func (s *Store) SaveBIOS(ctx context.Context, u BIOSUpdate) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO device_bios (device_id, collected_at, received_at, vendor, interface, admin_password,
		poweron_password, can_set_first, settings, report) VALUES ($1::uuid, $2, now(), $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (device_id) DO UPDATE SET collected_at = EXCLUDED.collected_at, received_at = now(), vendor = EXCLUDED.vendor,
		interface = EXCLUDED.interface, admin_password = EXCLUDED.admin_password, poweron_password = EXCLUDED.poweron_password,
		can_set_first = EXCLUDED.can_set_first, settings = EXCLUDED.settings, report = EXCLUDED.report`,
		u.DeviceID, u.CollectedAt, u.Vendor, u.Interface, u.Admin, u.PowerOn, u.CanSetFirst, u.Settings, u.Report)
	return err
}

// DeviceBIOS is the stored BIOS report of one device.
type DeviceBIOS struct {
	CollectedAt time.Time       `json:"collectedAt"`
	ReceivedAt  time.Time       `json:"receivedAt"`
	Vendor      string          `json:"vendor"`
	Interface   string          `json:"interface"`
	Admin       *bool           `json:"adminPassword"`
	PowerOn     *bool           `json:"powerOnPassword"`
	CanSetFirst bool            `json:"canSetFirst"`
	Settings    int             `json:"settings"`
	Report      json.RawMessage `json:"report"`
}

// DeviceBIOS returns the last BIOS report of a device.
func (s *Store) DeviceBIOS(ctx context.Context, deviceID string) (DeviceBIOS, error) {
	var d DeviceBIOS
	err := s.pool.QueryRow(ctx, `SELECT collected_at, received_at, vendor, interface, admin_password, poweron_password, can_set_first,
		settings, report FROM device_bios WHERE device_id::text = $1`, deviceID).Scan(&d.CollectedAt, &d.ReceivedAt, &d.Vendor,
		&d.Interface, &d.Admin, &d.PowerOn, &d.CanSetFirst, &d.Settings, &d.Report)
	return d, mapErr(err)
}

// BIOSStats counts the devices per BIOS state.
type BIOSStats struct {
	Devices     int `json:"devices"`     // devices in scope
	Reported    int `json:"reported"`    // with a BIOS report
	Manageable  int `json:"manageable"`  // with a management interface
	Locked      int `json:"locked"`      // administrator password set
	Open        int `json:"open"`        // manageable, no administrator password
	Known       int `json:"known"`       // password set and stored in FleetWarden
	Unknown     int `json:"unknown"`     // password set, FleetWarden does not have it
	Unsupported int `json:"unsupported"` // reported, no interface
}

// biosStateSQL is the state of a device: unreported, unsupported, open,
// known or unknown.
const biosStateSQL = `CASE WHEN db.device_id IS NULL THEN 'unreported' WHEN db.interface = '' THEN 'unsupported'
	WHEN db.admin_password IS NOT TRUE THEN 'open'
	WHEN EXISTS (SELECT 1 FROM bios_passwords bp WHERE bp.device_id = d.id AND bp.state = 'active') THEN 'known' ELSE 'unknown' END`

// BIOSStats counts the devices in scope per state.
func (s *Store) BIOSStats(ctx context.Context, sc Scope) (BIOSStats, error) {
	var st BIOSStats
	err := s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE st <> 'unreported'), count(*) FILTER (WHERE st IN ('open', 'known', 'unknown')),
		count(*) FILTER (WHERE st IN ('known', 'unknown')), count(*) FILTER (WHERE st = 'open'), count(*) FILTER (WHERE st = 'known'),
		count(*) FILTER (WHERE st = 'unknown'), count(*) FILTER (WHERE st = 'unsupported')
		FROM (SELECT `+biosStateSQL+` AS st FROM devices d LEFT JOIN device_bios db ON db.device_id = d.id
		WHERE ($1 OR d.group_id = ANY($2))) x`, sc.All, sc.groups()).Scan(&st.Devices, &st.Reported, &st.Manageable, &st.Locked, &st.Open,
		&st.Known, &st.Unknown, &st.Unsupported)
	return st, err
}

// BIOSRow is one device in the device management overview.
type BIOSRow struct {
	DeviceID     string     `json:"deviceId"`
	Hostname     string     `json:"hostname"`
	GroupID      int64      `json:"groupId"`
	GroupName    string     `json:"groupName"`
	Platform     string     `json:"platform"`
	Kind         string     `json:"kind"`
	Manufacturer string     `json:"manufacturer"`
	Model        string     `json:"model"`
	BIOS         string     `json:"bios"`
	LastSeenAt   *time.Time `json:"lastSeenAt"`
	CollectedAt  *time.Time `json:"collectedAt"`
	Vendor       string     `json:"vendor"`
	Interface    string     `json:"interface"`
	Admin        *bool      `json:"adminPassword"`
	PowerOn      *bool      `json:"powerOnPassword"`
	// State is unreported, unsupported, open, known or unknown.
	State  string `json:"state"`
	Policy string `json:"policy"` // the group's password mode
	// LastAction is the state of the latest password action, if any.
	LastAction      string `json:"lastAction"`
	LastActionState string `json:"lastActionState"`
}

// BIOSQuery filters the overview.
type BIOSQuery struct {
	Scope   Scope
	Search  string
	GroupID int64
	// Filter: a state (unreported, unsupported, open, known, unknown),
	// locked (known or unknown), manageable, or failed (last action failed).
	Filter string
}

// ListBIOS returns the devices with their BIOS state.
func (s *Store) ListBIOS(ctx context.Context, q BIOSQuery) ([]BIOSRow, error) {
	where := []string{"($1 OR d.group_id = ANY($2))"}
	args := []any{q.Scope.All, q.Scope.groups()}
	add := func(cond string, v ...any) {
		for _, x := range v {
			args = append(args, x)
			cond = strings.Replace(cond, "?", "$"+itoa(len(args)), 1)
		}
		where = append(where, cond)
	}
	if q.Search != "" {
		p := "%" + likeEscape(q.Search) + "%"
		add("(d.hostname ILIKE ? OR d.serial ILIKE ? OR d.model ILIKE ?)", p, p, p)
	}
	if q.GroupID != 0 {
		add("? = ANY(d.group_ids)", q.GroupID) // static or dynamic member
	}
	switch q.Filter {
	case "unreported", "unsupported", "open", "known", "unknown":
		add("x.st = ?", q.Filter)
	case "locked":
		add("x.st IN ('known', 'unknown')")
	case "manageable":
		add("x.st IN ('open', 'known', 'unknown')")
	case "failed":
		add("la.state = 'failed'")
	}
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, d.hostname, d.group_id, g.name, d.platform, d.kind, d.manufacturer, d.model, COALESCE(d.hardware->>'bios', ''),
		d.last_seen_at, db.collected_at, COALESCE(db.vendor, ''), COALESCE(db.interface, ''), db.admin_password, db.poweron_password, x.st,
		COALESCE(bpol.mode, 'none'), COALESCE(la.action, ''), COALESCE(la.state, '')
		FROM devices d JOIN device_groups g ON g.id = d.group_id LEFT JOIN device_bios db ON db.device_id = d.id
		LEFT JOIN bios_policies bpol ON bpol.group_id = d.group_id
		LEFT JOIN LATERAL (SELECT a.action, a.state FROM bios_actions a WHERE a.device_id = d.id ORDER BY a.created_at DESC, a.id DESC LIMIT 1) la ON true
		CROSS JOIN LATERAL (SELECT `+biosStateSQL+` AS st) x
		WHERE `+strings.Join(where, " AND ")+` ORDER BY lower(d.hostname), d.id LIMIT 5000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BIOSRow{}
	for rows.Next() {
		var r BIOSRow
		if err := rows.Scan(&r.DeviceID, &r.Hostname, &r.GroupID, &r.GroupName, &r.Platform, &r.Kind, &r.Manufacturer, &r.Model, &r.BIOS,
			&r.LastSeenAt, &r.CollectedAt, &r.Vendor, &r.Interface, &r.Admin, &r.PowerOn, &r.State, &r.Policy, &r.LastAction,
			&r.LastActionState); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- policies ----

// BIOSPolicy is the password policy of a device group.
type BIOSPolicy struct {
	GroupID       int64  `json:"groupId"`
	GroupName     string `json:"groupName"`
	Mode          string `json:"mode"` // none, unique, shared, open
	HasShared     bool   `json:"hasSharedPassword"`
	SharedVersion int    `json:"sharedVersion"`
	RotateDays    int    `json:"rotateDays"`
	// SettingsRepair: change devices whose BIOS settings differ from the
	// group's settings automatically; Rules counts those settings.
	SettingsRepair bool      `json:"settingsRepair"`
	Rules          int       `json:"settingRules"`
	UpdatedAt      time.Time `json:"updatedAt"`
	UpdatedBy      string    `json:"updatedBy"`
	Devices        int       `json:"devices"`
	sharedSealed   string
}

// SharedSealed returns the sealed shared password.
func (p BIOSPolicy) SharedSealed() string { return p.sharedSealed }

// ListBIOSPolicies returns every group in scope with its policy ('none'
// for groups without one).
func (s *Store) ListBIOSPolicies(ctx context.Context, sc Scope) ([]BIOSPolicy, error) {
	rows, err := s.pool.Query(ctx, `SELECT g.id, g.name, COALESCE(p.mode, 'none'), COALESCE(p.shared_password, ''), COALESCE(p.shared_version, 0),
		COALESCE(p.rotate_days, 0), COALESCE(p.settings_repair, false),
		(SELECT count(*) FROM bios_setting_rules r WHERE r.group_id = g.id)::int, COALESCE(p.updated_at, g.created_at), COALESCE(p.updated_by, ''),
		(SELECT count(*) FROM devices d WHERE d.group_id = g.id)::int
		FROM device_groups g LEFT JOIN bios_policies p ON p.group_id = g.id
		WHERE ($1 OR g.id = ANY($2)) ORDER BY lower(g.name), g.id`, sc.All, sc.groups())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BIOSPolicy{}
	for rows.Next() {
		var p BIOSPolicy
		if err := rows.Scan(&p.GroupID, &p.GroupName, &p.Mode, &p.sharedSealed, &p.SharedVersion, &p.RotateDays, &p.SettingsRepair, &p.Rules,
			&p.UpdatedAt, &p.UpdatedBy, &p.Devices); err != nil {
			return nil, err
		}
		p.HasShared = p.sharedSealed != ""
		out = append(out, p)
	}
	return out, rows.Err()
}

// BIOSPolicyOf returns the policy of one group ('none' when it has none).
func (s *Store) BIOSPolicyOf(ctx context.Context, groupID int64) (BIOSPolicy, error) {
	p := BIOSPolicy{GroupID: groupID}
	err := s.pool.QueryRow(ctx, `SELECT g.name, COALESCE(p.mode, 'none'), COALESCE(p.shared_password, ''), COALESCE(p.shared_version, 0),
		COALESCE(p.rotate_days, 0), COALESCE(p.settings_repair, false), (SELECT count(*) FROM bios_setting_rules r WHERE r.group_id = g.id)::int,
		COALESCE(p.updated_at, g.created_at), COALESCE(p.updated_by, '')
		FROM device_groups g LEFT JOIN bios_policies p ON p.group_id = g.id WHERE g.id = $1`, groupID).Scan(&p.GroupName, &p.Mode,
		&p.sharedSealed, &p.SharedVersion, &p.RotateDays, &p.SettingsRepair, &p.Rules, &p.UpdatedAt, &p.UpdatedBy)
	p.HasShared = p.sharedSealed != ""
	return p, mapErr(err)
}

// SaveBIOSPolicy stores the policy of a group. A non-nil sharedSealed
// replaces the shared password and raises its version.
func (s *Store) SaveBIOSPolicy(ctx context.Context, groupID int64, mode string, rotateDays int, sharedSealed *string, by string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO bios_policies (group_id, mode, rotate_days, shared_password, shared_version, updated_at, updated_by)
		VALUES ($1, $2, $3, COALESCE($4, ''), CASE WHEN $4::text IS NULL THEN 0 ELSE 1 END, now(), $5)
		ON CONFLICT (group_id) DO UPDATE SET mode = EXCLUDED.mode, rotate_days = EXCLUDED.rotate_days,
		shared_password = COALESCE($4, bios_policies.shared_password),
		shared_version = bios_policies.shared_version + CASE WHEN $4::text IS NULL THEN 0 ELSE 1 END,
		updated_at = now(), updated_by = EXCLUDED.updated_by`, groupID, mode, rotateDays, sharedSealed, by)
	return mapErr(err)
}

// ---- settings ----

// BIOSSettingRule is a BIOS setting a group's devices of one vendor should
// have.
type BIOSSettingRule struct {
	Vendor string `json:"vendor"` // dell, hp, lenovo
	Name   string `json:"name"`
	Value  string `json:"value"`
}

// BIOSSettingRules returns the settings of a group.
func (s *Store) BIOSSettingRules(ctx context.Context, groupID int64) ([]BIOSSettingRule, error) {
	rows, err := s.pool.Query(ctx, "SELECT vendor, name, value FROM bios_setting_rules WHERE group_id = $1 ORDER BY vendor, lower(name)", groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BIOSSettingRule{}
	for rows.Next() {
		var r BIOSSettingRule
		if err := rows.Scan(&r.Vendor, &r.Name, &r.Value); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveBIOSSettingRules replaces the settings of a group and its repair
// switch. A group without a policy gets one with mode none.
func (s *Store) SaveBIOSSettingRules(ctx context.Context, groupID int64, repair bool, rules []BIOSSettingRule, by string) error {
	return s.tx(ctx, func(tx txx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO bios_policies (group_id, settings_repair, updated_at, updated_by) VALUES ($1, $2, now(), $3)
			ON CONFLICT (group_id) DO UPDATE SET settings_repair = EXCLUDED.settings_repair, updated_at = now(), updated_by = EXCLUDED.updated_by`,
			groupID, repair, by); err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM bios_setting_rules WHERE group_id = $1", groupID); err != nil {
			return err
		}
		for _, r := range rules {
			if _, err := tx.Exec(ctx, "INSERT INTO bios_setting_rules (group_id, vendor, name, value) VALUES ($1, $2, $3, $4)",
				groupID, r.Vendor, r.Name, r.Value); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}

// BIOSGroupDevice is a device of a group with its BIOS report.
type BIOSGroupDevice struct {
	DeviceID  string
	Hostname  string
	Vendor    string
	Interface string
	Admin     *bool
	HasActive bool
	Report    json.RawMessage
}

// BIOSGroupDevices returns the devices of a group that reported a BIOS
// management interface.
func (s *Store) BIOSGroupDevices(ctx context.Context, groupID int64) ([]BIOSGroupDevice, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, d.hostname, db.vendor, db.interface, db.admin_password,
		EXISTS (SELECT 1 FROM bios_passwords bp WHERE bp.device_id = d.id AND bp.state = 'active'), db.report
		FROM devices d JOIN device_bios db ON db.device_id = d.id WHERE d.group_id = $1 AND db.interface <> ''
		ORDER BY lower(d.hostname), d.id`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BIOSGroupDevice{}
	for rows.Next() {
		var d BIOSGroupDevice
		if err := rows.Scan(&d.DeviceID, &d.Hostname, &d.Vendor, &d.Interface, &d.Admin, &d.HasActive, &d.Report); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// BIOSRepairDevice is a device of a group that repairs its BIOS settings,
// with what the check needs.
type BIOSRepairDevice struct {
	BIOSGroupDevice
	GroupID    int64
	HasPending bool
	// LastSettings is when the last settings action finished.
	LastSettings *time.Time
	// Denied: the last settings action was refused the password, and the
	// password did not change since. Repair waits, so a wrong password is
	// not tried again and again (firmware locks out after a few).
	Denied bool
}

// BIOSRepairDevices returns the manageable devices of groups that repair
// their BIOS settings and have settings, without an open action.
func (s *Store) BIOSRepairDevices(ctx context.Context) ([]BIOSRepairDevice, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, d.hostname, db.vendor, db.interface, db.admin_password,
		EXISTS (SELECT 1 FROM bios_passwords bp WHERE bp.device_id = d.id AND bp.state = 'active'), db.report, d.group_id,
		EXISTS (SELECT 1 FROM bios_passwords pp WHERE pp.device_id = d.id AND pp.state = 'pending'),
		(SELECT max(COALESCE(a.finished_at, a.created_at)) FROM bios_actions a WHERE a.device_id = d.id AND a.action = 'settings'),
		COALESCE((SELECT a.code = 'access_denied' AND NOT EXISTS (SELECT 1 FROM bios_passwords bp WHERE bp.device_id = d.id
			AND bp.state = 'active' AND bp.activated_at > a.finished_at)
			FROM bios_actions a WHERE a.device_id = d.id AND a.action = 'settings' AND a.finished_at IS NOT NULL
			ORDER BY a.finished_at DESC LIMIT 1), false)
		FROM devices d JOIN bios_policies p ON p.group_id = d.group_id JOIN device_bios db ON db.device_id = d.id
		WHERE p.settings_repair AND db.interface <> ''
		AND EXISTS (SELECT 1 FROM bios_setting_rules r WHERE r.group_id = d.group_id AND r.vendor = db.vendor)
		AND NOT EXISTS (SELECT 1 FROM bios_actions a WHERE a.device_id = d.id AND a.state IN ('queued', 'running'))
		ORDER BY d.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BIOSRepairDevice
	for rows.Next() {
		var d BIOSRepairDevice
		if err := rows.Scan(&d.DeviceID, &d.Hostname, &d.Vendor, &d.Interface, &d.Admin, &d.HasActive, &d.Report, &d.GroupID,
			&d.HasPending, &d.LastSettings, &d.Denied); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ---- passwords ----

// BIOSPassword is a stored BIOS password, without the password.
type BIOSPassword struct {
	ID            int64      `json:"id"`
	DeviceID      *string    `json:"deviceId"`
	Hostname      string     `json:"hostname"`
	Serial        string     `json:"serial"`
	GroupName     string     `json:"groupName"`
	Source        string     `json:"source"`
	SharedVersion int        `json:"sharedVersion"`
	State         string     `json:"state"`
	CreatedAt     time.Time  `json:"createdAt"`
	ActivatedAt   *time.Time `json:"activatedAt"`
	RetiredAt     *time.Time `json:"retiredAt"`
	RevealedAt    *time.Time `json:"revealedAt"`
	RevealedBy    string     `json:"revealedBy"`
	groupID       *int64
	password      string
}

// Password returns the sealed password.
func (p BIOSPassword) Password() string { return p.password }

// InScope reports whether a user with this scope may see the password.
// Passwords of deleted devices are for unscoped users only.
func (p BIOSPassword) InScope(sc Scope) bool {
	if sc.All {
		return true
	}
	return p.groupID != nil && sc.Allows(*p.groupID)
}

// biosPasswordGroup is the group that decides who sees a password: the
// group a shared password belongs to, else the device's group now.
const biosPasswordGroup = `CASE WHEN p.source = 'shared' THEN p.group_id ELSE d.group_id END`

const biosPasswordCols = `p.id, p.device_id::text, p.hostname, p.serial, COALESCE(g.name, ''), p.source, p.shared_version, p.state,
	p.created_at, p.activated_at, p.retired_at, p.revealed_at, p.revealed_by, ` + biosPasswordGroup + `, p.password`

const biosPasswordFrom = ` FROM bios_passwords p LEFT JOIN devices d ON d.id = p.device_id
	LEFT JOIN device_groups g ON g.id = ` + biosPasswordGroup + ` `

func scanBIOSPassword(row interface{ Scan(...any) error }) (BIOSPassword, error) {
	var p BIOSPassword
	err := row.Scan(&p.ID, &p.DeviceID, &p.Hostname, &p.Serial, &p.GroupName, &p.Source, &p.SharedVersion, &p.State, &p.CreatedAt,
		&p.ActivatedAt, &p.RetiredAt, &p.RevealedAt, &p.RevealedBy, &p.groupID, &p.password)
	return p, err
}

// BIOSPasswordQuery finds stored passwords.
type BIOSPasswordQuery struct {
	Scope    Scope
	Search   string // hostname or serial number
	DeviceID string
	// Current limits the list to passwords that may be on a device now
	// (active and pending).
	Current bool
}

// ListBIOSPasswords returns matching passwords, the ones in use first.
func (s *Store) ListBIOSPasswords(ctx context.Context, q BIOSPasswordQuery) ([]BIOSPassword, error) {
	where := []string{"($1 OR " + biosPasswordGroup + " = ANY($2))"}
	args := []any{q.Scope.All, q.Scope.groups()}
	if q.Search != "" {
		args = append(args, "%"+likeEscape(q.Search)+"%")
		where = append(where, "(p.hostname ILIKE $3 OR p.serial ILIKE $3)")
	}
	if q.DeviceID != "" {
		args = append(args, q.DeviceID)
		where = append(where, "p.device_id::text = $"+itoa(len(args)))
	}
	if q.Current {
		where = append(where, "p.state IN ('active', 'pending')")
	}
	rows, err := s.pool.Query(ctx, "SELECT "+biosPasswordCols+biosPasswordFrom+"WHERE "+strings.Join(where, " AND ")+
		` ORDER BY CASE p.state WHEN 'active' THEN 0 WHEN 'pending' THEN 1 ELSE 2 END, lower(p.hostname), p.created_at DESC LIMIT 200`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BIOSPassword{}
	for rows.Next() {
		p, err := scanBIOSPassword(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// BIOSPasswordByID returns one password with its sealed value.
func (s *Store) BIOSPasswordByID(ctx context.Context, id int64) (BIOSPassword, error) {
	p, err := scanBIOSPassword(s.pool.QueryRow(ctx, "SELECT "+biosPasswordCols+biosPasswordFrom+"WHERE p.id = $1", id))
	return p, mapErr(err)
}

// ActiveBIOSPassword returns the password in use on a device.
func (s *Store) ActiveBIOSPassword(ctx context.Context, deviceID string) (BIOSPassword, error) {
	p, err := scanBIOSPassword(s.pool.QueryRow(ctx, "SELECT "+biosPasswordCols+biosPasswordFrom+
		"WHERE p.device_id::text = $1 AND p.state = 'active'", deviceID))
	return p, mapErr(err)
}

// MarkBIOSPasswordRevealed records who looked at a password last.
func (s *Store) MarkBIOSPasswordRevealed(ctx context.Context, id int64, by string) error {
	_, err := s.pool.Exec(ctx, "UPDATE bios_passwords SET revealed_at = now(), revealed_by = $2 WHERE id = $1", id, by)
	return err
}

// ---- actions ----

// BIOSAction is a change of the BIOS administrator password.
type BIOSAction struct {
	ID                int64  `json:"id"`
	DeviceID          string `json:"deviceId"`
	Action            string `json:"action"`
	Trigger           string `json:"trigger"`
	State             string `json:"state"`
	Code              string `json:"code"`
	Message           string `json:"message"`
	NewPasswordID     *int64 `json:"newPasswordId"`
	CurrentPasswordID *int64 `json:"currentPasswordId"`
	RequestedBy       string `json:"requestedBy"`
	// Settings and Results are the changes of a settings action and their
	// outcome per setting.
	Settings   json.RawMessage `json:"settings"`
	Results    json.RawMessage `json:"results"`
	CreatedAt  time.Time       `json:"createdAt"`
	StartedAt  *time.Time      `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt"`
}

const biosActionCols = `id, device_id::text, action, trigger, state, code, message, new_password_id, current_password_id, requested_by,
	settings, results, created_at, started_at, finished_at`

func scanBIOSAction(row interface{ Scan(...any) error }) (BIOSAction, error) {
	var a BIOSAction
	err := row.Scan(&a.ID, &a.DeviceID, &a.Action, &a.Trigger, &a.State, &a.Code, &a.Message, &a.NewPasswordID, &a.CurrentPasswordID,
		&a.RequestedBy, &a.Settings, &a.Results, &a.CreatedAt, &a.StartedAt, &a.FinishedAt)
	return a, err
}

// NewBIOSPassword is a password to store with an action, already sealed.
type NewBIOSPassword struct {
	Sealed        string
	Source        string // unique, shared, entered
	SharedVersion int
}

// BIOSActionCreate is a new action. New is the password the action sets
// (lock, rotate, takeover); Entered the password an administrator typed
// for a takeover. Rotate and unlock use the device's active password.
type BIOSActionCreate struct {
	DeviceID    string
	Action      string
	Trigger     string
	RequestedBy string
	New         *NewBIOSPassword
	Entered     *NewBIOSPassword
	// Settings are the changes of a settings action (JSON list of
	// agentproto.BIOSSettingValue). It uses the active password when there
	// is one.
	Settings json.RawMessage
}

// CreateBIOSAction records an action and its passwords. It answers
// ErrConflict when an action is open on the device and ErrNotFound when a
// rotate or unlock finds no active password.
func (s *Store) CreateBIOSAction(ctx context.Context, c BIOSActionCreate) (BIOSAction, error) {
	var out BIOSAction
	err := s.tx(ctx, func(tx txx) error {
		var hostname, serial string
		var groupID int64
		// The device row serialises actions of one device.
		if err := tx.QueryRow(ctx, "SELECT hostname, serial, group_id FROM devices WHERE id::text = $1 FOR UPDATE", c.DeviceID).Scan(&hostname, &serial,
			&groupID); err != nil {
			return mapErr(err)
		}
		var open int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM bios_actions WHERE device_id::text = $1 AND state IN ('queued', 'running')`,
			c.DeviceID).Scan(&open); err != nil {
			return err
		}
		if open > 0 {
			return ErrConflict
		}
		insert := func(p *NewBIOSPassword) (*int64, error) {
			if p == nil {
				return nil, nil
			}
			var id int64
			err := tx.QueryRow(ctx, `INSERT INTO bios_passwords (device_id, hostname, serial, password, source, shared_version, group_id)
				VALUES ($1::uuid, $2, $3, $4, $5, $6, $7) RETURNING id`, c.DeviceID, hostname, serial, p.Sealed, p.Source, p.SharedVersion,
				groupID).Scan(&id)
			return &id, err
		}
		newID, err := insert(c.New)
		if err != nil {
			return err
		}
		curID, err := insert(c.Entered)
		if err != nil {
			return err
		}
		if c.Action == "rotate" || c.Action == "unlock" {
			var id int64
			if err := tx.QueryRow(ctx, "SELECT id FROM bios_passwords WHERE device_id::text = $1 AND state = 'active'", c.DeviceID).Scan(&id); err != nil {
				return mapErr(err)
			}
			curID = &id
		}
		settings := c.Settings
		if c.Action == "settings" {
			var id int64
			err := tx.QueryRow(ctx, "SELECT id FROM bios_passwords WHERE device_id::text = $1 AND state = 'active'", c.DeviceID).Scan(&id)
			if err == nil {
				curID = &id
			} else if mapErr(err) != ErrNotFound {
				return err
			}
		}
		if settings == nil {
			settings = json.RawMessage("[]")
		}
		out, err = scanBIOSAction(tx.QueryRow(ctx, `INSERT INTO bios_actions (device_id, action, trigger, requested_by, new_password_id,
			current_password_id, settings) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7) RETURNING `+biosActionCols, c.DeviceID, c.Action, c.Trigger,
			c.RequestedBy, newID, curID, settings))
		return mapErr(err)
	})
	return out, err
}

// BIOSActionByID returns one action.
func (s *Store) BIOSActionByID(ctx context.Context, id int64) (BIOSAction, error) {
	a, err := scanBIOSAction(s.pool.QueryRow(ctx, "SELECT "+biosActionCols+" FROM bios_actions WHERE id = $1", id))
	return a, mapErr(err)
}

// MarkBIOSActionSent counts a send of an action to its device.
func (s *Store) MarkBIOSActionSent(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, "UPDATE bios_actions SET sent_count = sent_count + 1 WHERE id = $1", id)
	return err
}

// StartBIOSAction marks a queued action running.
func (s *Store) StartBIOSAction(ctx context.Context, deviceID string, id int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE bios_actions SET state = 'running', started_at = now()
		WHERE id = $1 AND device_id::text = $2 AND state = 'queued'`, id, deviceID)
	return tag.RowsAffected() > 0, err
}

// FinishBIOSAction stores the outcome an agent reported and moves the
// passwords along: on success the new password becomes the active one and
// the one it replaced (or removed) is retired; on failure the new one is
// failed, and an entered password the device refused too. Running and
// unknown actions can finish (a late answer still counts); finished ones do
// not change.
func (s *Store) FinishBIOSAction(ctx context.Context, deviceID string, id int64, ok bool, code, msg string, results json.RawMessage) (BIOSAction, bool, error) {
	if results == nil {
		results = json.RawMessage("[]")
	}
	var out BIOSAction
	done := false
	err := s.tx(ctx, func(tx txx) error {
		// A refused password on an action that went out more than once may
		// mean the first run changed it already: the new password may be
		// the one in the BIOS, so it stays pending and the outcome unknown.
		a, err := scanBIOSAction(tx.QueryRow(ctx, `UPDATE bios_actions SET state = CASE WHEN $3 THEN 'completed'
			WHEN $4 = 'access_denied' AND sent_count > 1 AND action <> 'settings' THEN 'unknown' ELSE 'failed' END, code = $4, message = $5,
			results = $6, finished_at = now()
			WHERE id = $1 AND device_id::text = $2 AND state IN ('queued', 'running', 'unknown') RETURNING `+biosActionCols,
			id, deviceID, ok, code, msg, results))
		if mapErr(err) == ErrNotFound {
			return nil
		}
		if err != nil {
			return err
		}
		out, done = a, true
		// Settings changes leave the passwords alone.
		if a.State == "unknown" || a.Action == "settings" {
			return nil
		}
		if ok {
			// Whatever was active is replaced now, also when it was not the
			// password the action started from.
			if _, err := tx.Exec(ctx, `UPDATE bios_passwords SET state = 'retired', retired_at = now()
				WHERE device_id::text = $1 AND state IN ('active', 'pending') AND id IS DISTINCT FROM $2`, deviceID, a.NewPasswordID); err != nil {
				return err
			}
			if a.NewPasswordID != nil {
				_, err = tx.Exec(ctx, "UPDATE bios_passwords SET state = 'active', activated_at = now() WHERE id = $1", *a.NewPasswordID)
			}
			return err
		}
		if a.NewPasswordID != nil {
			if _, err := tx.Exec(ctx, "UPDATE bios_passwords SET state = 'failed', retired_at = now() WHERE id = $1 AND state = 'pending'",
				*a.NewPasswordID); err != nil {
				return err
			}
		}
		if a.Action == "takeover" && a.CurrentPasswordID != nil {
			_, err = tx.Exec(ctx, "UPDATE bios_passwords SET state = 'failed', retired_at = now() WHERE id = $1 AND state = 'pending'",
				*a.CurrentPasswordID)
		}
		return err
	})
	return out, done, err
}

// ClaimBIOSPassword stores an entered password as the active one without
// changing the device (the takeover of a group's shared password that is
// already on it).
func (s *Store) ClaimBIOSPassword(ctx context.Context, deviceID string, p NewBIOSPassword) (int64, error) {
	var id int64
	err := s.tx(ctx, func(tx txx) error {
		var hostname, serial string
		var groupID int64
		if err := tx.QueryRow(ctx, "SELECT hostname, serial, group_id FROM devices WHERE id::text = $1 FOR UPDATE", deviceID).Scan(&hostname, &serial,
			&groupID); err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE bios_passwords SET state = 'retired', retired_at = now()
			WHERE device_id::text = $1 AND state IN ('active', 'pending')`, deviceID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO bios_passwords (device_id, hostname, serial, password, source, shared_version, group_id, state,
			activated_at) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, 'active', now()) RETURNING id`, deviceID, hostname, serial, p.Sealed, p.Source,
			p.SharedVersion, groupID).Scan(&id)
	})
	return id, err
}

// ListBIOSActions returns the latest actions of a device.
func (s *Store) ListBIOSActions(ctx context.Context, deviceID string, limit int) ([]BIOSAction, error) {
	return s.queryBIOSActions(ctx, "SELECT "+biosActionCols+" FROM bios_actions WHERE device_id::text = $1 ORDER BY created_at DESC, id DESC LIMIT $2",
		deviceID, limit)
}

// OpenBIOSActions returns the queued actions of a device, to send again when
// it connects. Running actions are never sent twice: the device may have
// changed the password already.
func (s *Store) OpenBIOSActions(ctx context.Context, deviceID string) ([]BIOSAction, error) {
	return s.queryBIOSActions(ctx, "SELECT "+biosActionCols+" FROM bios_actions WHERE device_id::text = $1 AND state = 'queued' ORDER BY id", deviceID)
}

func (s *Store) queryBIOSActions(ctx context.Context, q string, args ...any) ([]BIOSAction, error) {
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BIOSAction{}
	for rows.Next() {
		a, err := scanBIOSAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ExpireBIOSActions gives up on actions: running ones without an answer
// after 15 minutes become unknown (their new password stays pending, so it
// can still be shown); queued ones that never reached the device in seven
// days fail.
func (s *Store) ExpireBIOSActions(ctx context.Context) error {
	return s.tx(ctx, func(tx txx) error {
		if _, err := tx.Exec(ctx, `UPDATE bios_actions SET state = 'unknown', finished_at = now(),
			message = 'The device did not report the outcome'
			WHERE state = 'running' AND started_at < now() - interval '15 minutes'`); err != nil {
			return err
		}
		// Sent but never answered: it may have run, so the outcome is
		// unknown and the passwords stay.
		if _, err := tx.Exec(ctx, `UPDATE bios_actions SET state = 'unknown', finished_at = now(),
			message = 'The device did not report the outcome'
			WHERE state = 'queued' AND sent_count > 0 AND created_at < now() - interval '7 days'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE bios_passwords SET state = 'failed', retired_at = now() WHERE state = 'pending' AND id IN (
			SELECT new_password_id FROM bios_actions WHERE state = 'queued' AND created_at < now() - interval '7 days'
			UNION SELECT current_password_id FROM bios_actions WHERE action = 'takeover' AND state = 'queued' AND created_at < now() - interval '7 days')`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE bios_actions SET state = 'failed', code = 'expired', finished_at = now(),
			message = 'The device did not connect within 7 days' WHERE state = 'queued' AND created_at < now() - interval '7 days'`)
		return err
	})
}

// BIOSPolicyDevice is a device whose group has a password policy, with what
// the policy check needs.
type BIOSPolicyDevice struct {
	DeviceID    string
	Hostname    string
	GroupID     int64
	Mode        string
	RotateDays  int
	SharedVer   int
	Admin       *bool
	CanSetFirst bool
	// Active is the password in use, if FleetWarden has it.
	ActiveSource     string
	ActiveSharedVer  int
	ActiveActivated  *time.Time
	HasActive        bool
	LastPolicyFailed *time.Time // the last failed or unknown policy action
	// HasPending: a password whose outcome is unknown may be in the BIOS;
	// the policy waits until someone sorts it out (take over).
	HasPending bool
}

// BIOSPolicyDevices returns the manageable devices of groups with a policy
// other than none that have no open action.
func (s *Store) BIOSPolicyDevices(ctx context.Context) ([]BIOSPolicyDevice, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, d.hostname, d.group_id, p.mode, p.rotate_days, p.shared_version, db.admin_password,
		db.can_set_first, COALESCE(bp.source, ''), COALESCE(bp.shared_version, 0), bp.activated_at, bp.id IS NOT NULL,
		(SELECT max(a.finished_at) FROM bios_actions a WHERE a.device_id = d.id AND a.trigger = 'policy' AND a.action <> 'settings'
			AND a.state IN ('failed', 'unknown')),
		EXISTS (SELECT 1 FROM bios_passwords pp WHERE pp.device_id = d.id AND pp.state = 'pending')
		FROM devices d JOIN bios_policies p ON p.group_id = d.group_id JOIN device_bios db ON db.device_id = d.id
		LEFT JOIN bios_passwords bp ON bp.device_id = d.id AND bp.state = 'active'
		WHERE p.mode <> 'none' AND db.interface <> ''
		AND NOT EXISTS (SELECT 1 FROM bios_actions a WHERE a.device_id = d.id AND a.state IN ('queued', 'running'))
		ORDER BY d.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BIOSPolicyDevice
	for rows.Next() {
		var d BIOSPolicyDevice
		if err := rows.Scan(&d.DeviceID, &d.Hostname, &d.GroupID, &d.Mode, &d.RotateDays, &d.SharedVer, &d.Admin, &d.CanSetFirst,
			&d.ActiveSource, &d.ActiveSharedVer, &d.ActiveActivated, &d.HasActive, &d.LastPolicyFailed, &d.HasPending); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
