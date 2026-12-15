package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// ---- OS deployment: profile migration (docs/dev/osd-migration-contract.md) ----

// Migration states.
const (
	MigCaptureQueued  = "capture_queued"
	MigCapturing      = "capturing"
	MigCaptured       = "captured"
	MigCaptureFailed  = "capture_failed"
	MigRestoreQueued  = "restore_queued"
	MigRestoreWaiting = "restore_waiting"
	MigRestoring      = "restoring"
	MigRestored       = "restored"
	MigRestoreFailed  = "restore_failed"
	MigCanceled       = "canceled"
	MigExpired        = "expired"
)

// MigClosedStates are the states in which a migration no longer blocks a
// new one for the same device.
var MigClosedStates = []string{MigRestored, MigRestoreFailed, MigCanceled, MigExpired}

// OSDMigration is one profile copy from an old Windows to a new one.
type OSDMigration struct {
	ID              int64                       `json:"id"`
	SourceDeviceID  *string                     `json:"sourceDeviceId"`
	SourceHostname  string                      `json:"sourceHostname"`
	TargetDeviceID  *string                     `json:"targetDeviceId"`
	TargetHostname  string                      `json:"targetHostname"`
	RegistrationID  *int64                      `json:"registrationId"`
	DeploymentID    *string                     `json:"deploymentId"`
	Hostname        string                      `json:"hostname"`
	Serial          string                      `json:"serial"`
	UserSID         string                      `json:"userSid"`
	UserName        string                      `json:"userName"`
	AccountType     string                      `json:"accountType"`
	WasAdmin        bool                        `json:"wasAdmin"`
	Options         agentproto.MigrationOptions `json:"options"`
	State           string                      `json:"state"`
	Message         string                      `json:"message"`
	Size            int64                       `json:"size"`
	BytesDone       int64                       `json:"bytesDone"`
	Files           int                         `json:"files"`
	FilesDone       int                         `json:"filesDone"`
	Skipped         map[string]int              `json:"skipped"`
	SHA256          string                      `json:"-"`
	DataKeyEnc      string                      `json:"-"`
	TempPasswordEnc string                      `json:"-"`
	HasPassword     bool                        `json:"hasPassword"`
	CreatedBy       string                      `json:"createdBy"`
	CreatedAt       time.Time                   `json:"createdAt"`
	UpdatedAt       time.Time                   `json:"updatedAt"`
	CapturedAt      *time.Time                  `json:"capturedAt"`
	RestoredAt      *time.Time                  `json:"restoredAt"`
	ExpiresAt       *time.Time                  `json:"expiresAt"`
	PurgedAt        *time.Time                  `json:"purgedAt"`

	// Groups for the scope check: of the source and target device and the
	// registration (registration group, else its profile's group).
	SourceGroupID *int64 `json:"-"`
	TargetGroupID *int64 `json:"-"`
	RegGroupID    *int64 `json:"-"`
}

const osdMigCols = `m.id, m.source_device_id::text, COALESCE(sd.hostname, ''), m.target_device_id::text, COALESCE(td.hostname, ''),
	m.registration_id, m.deployment_id, m.hostname, m.serial, m.user_sid, m.user_name, m.account_type, m.was_admin, m.options,
	m.state, m.message, m.size, m.bytes_done, m.files, m.files_done, m.skipped, m.sha256, m.data_key_enc, m.temp_password_enc,
	m.created_by, m.created_at, m.updated_at, m.captured_at, m.restored_at, m.expires_at, m.purged_at,
	sd.group_id, td.group_id, COALESCE(r.group_id, rp.group_id)`

const osdMigFrom = ` FROM osd_migrations m LEFT JOIN devices sd ON sd.id = m.source_device_id
	LEFT JOIN devices td ON td.id = m.target_device_id LEFT JOIN osd_registrations r ON r.id = m.registration_id
	LEFT JOIN osd_profiles rp ON rp.id = r.profile_id`

func scanOSDMig(row pgx.Row) (OSDMigration, error) {
	var m OSDMigration
	var opts, skipped []byte
	err := row.Scan(&m.ID, &m.SourceDeviceID, &m.SourceHostname, &m.TargetDeviceID, &m.TargetHostname, &m.RegistrationID,
		&m.DeploymentID, &m.Hostname, &m.Serial, &m.UserSID, &m.UserName, &m.AccountType, &m.WasAdmin, &opts, &m.State, &m.Message,
		&m.Size, &m.BytesDone, &m.Files, &m.FilesDone, &skipped, &m.SHA256, &m.DataKeyEnc, &m.TempPasswordEnc, &m.CreatedBy,
		&m.CreatedAt, &m.UpdatedAt, &m.CapturedAt, &m.RestoredAt, &m.ExpiresAt, &m.PurgedAt, &m.SourceGroupID, &m.TargetGroupID,
		&m.RegGroupID)
	if err != nil {
		return m, mapErr(err)
	}
	_ = json.Unmarshal(opts, &m.Options)
	m.Skipped = map[string]int{}
	_ = json.Unmarshal(skipped, &m.Skipped)
	m.HasPassword = m.TempPasswordEnc != ""
	return m, nil
}

// ListOSDMigrations returns migrations within a scope, newest first (500 max).
func (s *Store) ListOSDMigrations(ctx context.Context, sc Scope) ([]OSDMigration, error) {
	return collect(ctx, s, "SELECT "+osdMigCols+osdMigFrom+`
		WHERE $1 OR sd.group_id = ANY($2) OR td.group_id = ANY($2) OR COALESCE(r.group_id, rp.group_id) = ANY($2)
		ORDER BY m.created_at DESC, m.id DESC LIMIT 500`, scanOSDMig, sc.All, sc.groups())
}

// OSDMigrationByID returns a migration.
func (s *Store) OSDMigrationByID(ctx context.Context, id int64) (OSDMigration, error) {
	return scanOSDMig(s.pool.QueryRow(ctx, "SELECT "+osdMigCols+osdMigFrom+" WHERE m.id = $1", id))
}

// OpenOSDMigrationForDevice returns the migration of a source device that
// is not closed yet (ErrNotFound if none).
func (s *Store) OpenOSDMigrationForDevice(ctx context.Context, deviceID string) (OSDMigration, error) {
	return scanOSDMig(s.pool.QueryRow(ctx, "SELECT "+osdMigCols+osdMigFrom+`
		WHERE m.source_device_id = $1::uuid AND NOT m.state = ANY($2) ORDER BY m.id DESC LIMIT 1`, deviceID, MigClosedStates))
}

// OpenOSDMigrationForRegistration returns the migration that a deployment of
// the registration waits for or carries (capture states only).
func (s *Store) OpenOSDMigrationForRegistration(ctx context.Context, regID int64) (OSDMigration, error) {
	return scanOSDMig(s.pool.QueryRow(ctx, "SELECT "+osdMigCols+osdMigFrom+`
		WHERE m.registration_id = $1 AND m.state IN ('capture_queued', 'capturing', 'captured', 'capture_failed')`, regID))
}

// OSDMigrationByDeployment returns the newest migration of a deployment.
func (s *Store) OSDMigrationByDeployment(ctx context.Context, deploymentID string) (OSDMigration, error) {
	return scanOSDMig(s.pool.QueryRow(ctx, "SELECT "+osdMigCols+osdMigFrom+`
		WHERE m.deployment_id = $1 ORDER BY m.id DESC LIMIT 1`, deploymentID))
}

// DeviceOSDMigrations returns the migrations a device has open work in:
// captures as source, restores as target.
func (s *Store) DeviceOSDMigrations(ctx context.Context, deviceID string) ([]OSDMigration, error) {
	return collect(ctx, s, "SELECT "+osdMigCols+osdMigFrom+`
		WHERE (m.source_device_id = $1::uuid AND m.state IN ('capture_queued', 'capturing'))
		   OR (m.target_device_id = $1::uuid AND m.state IN ('restore_queued', 'restore_waiting', 'restoring'))
		ORDER BY m.id`, scanOSDMig, deviceID)
}

// CreateOSDMigration stores a new migration in state capture_queued. A
// registration with an open migration answers ErrConflict.
func (s *Store) CreateOSDMigration(ctx context.Context, m OSDMigration) (OSDMigration, error) {
	id, err := createOSDMigration(ctx, s.pool, m)
	if err != nil {
		return m, err
	}
	return s.OSDMigrationByID(ctx, id)
}

func createOSDMigration(ctx context.Context, q osdQuerier, m OSDMigration) (int64, error) {
	opts, _ := json.Marshal(m.Options)
	err := q.QueryRow(ctx, `INSERT INTO osd_migrations (source_device_id, registration_id, hostname, serial, user_sid, options,
		state, data_key_enc, created_by) VALUES ($1::uuid, $2, $3, $4, $5, $6, 'capture_queued', $7, $8) RETURNING id`,
		m.SourceDeviceID, m.RegistrationID, m.Hostname, m.Serial, m.UserSID, opts, m.DataKeyEnc, m.CreatedBy).Scan(&m.ID)
	return m.ID, mapErr(err)
}

// CreateOSDMigrationWithRegistration saves the registration (made usable
// again when it was used up) and creates the migration for it, in one
// transaction: either both are stored or neither. Conflicts answer
// ErrConflict (an identifier another registration has, or an open migration
// of the registration).
func (s *Store) CreateOSDMigrationWithRegistration(ctx context.Context, reg OSDRegistration, m OSDMigration) (OSDRegistration, OSDMigration, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		id, err := saveOSDRegistration(ctx, tx, reg)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE osd_registrations SET used_at = NULL WHERE id = $1", id); err != nil {
			return mapErr(err)
		}
		reg.ID, m.RegistrationID = id, &id
		m.ID, err = createOSDMigration(ctx, tx, m)
		return err
	})
	if err != nil {
		return reg, m, err
	}
	if reg, err = s.OSDRegistrationByID(ctx, reg.ID); err != nil {
		return reg, m, err
	}
	m, err = s.OSDMigrationByID(ctx, m.ID)
	return reg, m, err
}

// SetOSDMigrationRegistration links a migration to a registration.
func (s *Store) SetOSDMigrationRegistration(ctx context.Context, id, regID int64) error {
	return execOne(ctx, s, `UPDATE osd_migrations SET registration_id = $2, updated_at = now() WHERE id = $1`, id, regID)
}

// OSDMigrationIDsWithData returns the migrations whose data has not been
// removed, for the clean-up of leftover data folders.
func (s *Store) OSDMigrationIDsWithData(ctx context.Context) (map[int64]bool, error) {
	rows, err := s.pool.Query(ctx, "SELECT id FROM osd_migrations WHERE purged_at IS NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// SetOSDMigrationState moves a migration from one of the states in from.
func (s *Store) SetOSDMigrationState(ctx context.Context, id int64, state, message string, from []string) error {
	return execOne(ctx, s, `UPDATE osd_migrations SET state = $2, message = $3, updated_at = now() WHERE id = $1 AND state = ANY($4)`,
		id, state, message, from)
}

// RestartOSDMigrationCapture queues a capture again and forgets the data.
func (s *Store) RestartOSDMigrationCapture(ctx context.Context, id int64, from []string) error {
	return execOne(ctx, s, `UPDATE osd_migrations SET state = 'capture_queued', message = '', size = 0, bytes_done = 0, files = 0,
		files_done = 0, skipped = '{}', sha256 = '', captured_at = NULL, expires_at = NULL, purged_at = NULL, updated_at = now()
		WHERE id = $1 AND state = ANY($2)`, id, from)
}

// SetOSDMigrationReceived records the bytes of the stream the server holds.
// It only changes the count when it still is old (one writer at a time).
func (s *Store) SetOSDMigrationReceived(ctx context.Context, id, old, size int64) error {
	return execOne(ctx, s, `UPDATE osd_migrations SET size = $3, state = 'capturing', purged_at = NULL, updated_at = now()
		WHERE id = $1 AND size = $2 AND state IN ('capture_queued', 'capturing')`, id, old, size)
}

// OSDMigrationProgress is what a status report changes.
type OSDMigrationProgress struct {
	State       string
	Message     string
	UserSID     string
	UserName    string
	AccountType string
	WasAdmin    bool
	Files       int
	FilesDone   int
	BytesDone   int64
	Skipped     map[string]int // nil: unchanged
}

// SetOSDMigrationProgress stores a status report. User fields are only
// filled in while empty (the first capture status sets them).
func (s *Store) SetOSDMigrationProgress(ctx context.Context, id int64, p OSDMigrationProgress, from []string) error {
	var skipped []byte
	if p.Skipped != nil {
		skipped, _ = json.Marshal(p.Skipped)
	}
	return execOne(ctx, s, `UPDATE osd_migrations SET state = $2, message = $3,
		user_sid = CASE WHEN user_sid = '' THEN $4 ELSE user_sid END,
		user_name = CASE WHEN user_name = '' THEN $5 ELSE user_name END,
		account_type = CASE WHEN account_type = '' THEN $6 ELSE account_type END,
		was_admin = CASE WHEN $6 <> '' AND account_type = '' THEN $7 ELSE was_admin END,
		files = GREATEST($8, 0), files_done = GREATEST($9, 0), bytes_done = GREATEST($10, 0),
		skipped = COALESCE($11::jsonb, skipped), updated_at = now()
		WHERE id = $1 AND state = ANY($12)`, id, p.State, p.Message, p.UserSID, p.UserName, p.AccountType, p.WasAdmin,
		p.Files, p.FilesDone, p.BytesDone, skipped, from)
}

// CompleteOSDMigrationCapture marks a capture as captured.
func (s *Store) CompleteOSDMigrationCapture(ctx context.Context, id int64, sha string, now, expires time.Time) error {
	return execOne(ctx, s, `UPDATE osd_migrations SET state = 'captured', message = '', sha256 = $2, captured_at = $3,
		expires_at = $4, updated_at = $3 WHERE id = $1 AND state IN ('capture_queued', 'capturing')`, id, sha, now, expires)
}

// CompleteOSDMigrationRestore marks a restore as done.
func (s *Store) CompleteOSDMigrationRestore(ctx context.Context, id int64, now, expires time.Time) error {
	return execOne(ctx, s, `UPDATE osd_migrations SET state = 'restored', message = '', restored_at = $2, expires_at = $3,
		updated_at = $2 WHERE id = $1 AND state IN ('restore_queued', 'restore_waiting', 'restoring')`, id, now, expires)
}

// LinkOSDMigrationDeployment sets the deployment that installs the machine.
func (s *Store) LinkOSDMigrationDeployment(ctx context.Context, id int64, deploymentID string) error {
	return execOne(ctx, s, `UPDATE osd_migrations SET deployment_id = $2, updated_at = now() WHERE id = $1`, id, deploymentID)
}

// QueueOSDMigrationRestore points a captured migration at a target device.
func (s *Store) QueueOSDMigrationRestore(ctx context.Context, id int64, deviceID, tempPasswordEnc string, from []string) error {
	return execOne(ctx, s, `UPDATE osd_migrations SET target_device_id = $2::uuid, state = 'restore_queued', message = '',
		bytes_done = 0, files_done = 0, restored_at = NULL,
		temp_password_enc = CASE WHEN $3 = '' THEN temp_password_enc ELSE $3 END, updated_at = now()
		WHERE id = $1 AND state = ANY($4) AND purged_at IS NULL AND captured_at IS NOT NULL`, id, deviceID, tempPasswordEnc, from)
}

// MarkOSDMigrationPurged records that the data is gone; state, when not
// empty, becomes the new state.
func (s *Store) MarkOSDMigrationPurged(ctx context.Context, id int64, state, message string, now time.Time) error {
	return execOne(ctx, s, `UPDATE osd_migrations SET purged_at = $2, state = CASE WHEN $3 = '' THEN state ELSE $3 END,
		message = CASE WHEN $3 = '' THEN message ELSE $4 END, updated_at = $2 WHERE id = $1`, id, now, state, message)
}

// DeleteOSDMigration removes a migration row.
func (s *Store) DeleteOSDMigration(ctx context.Context, id int64) error {
	return execOne(ctx, s, "DELETE FROM osd_migrations WHERE id = $1", id)
}

// OSDMigrationsDue returns migrations housekeeping must look at: data past
// its expiry and captures that stopped making progress before stale.
func (s *Store) OSDMigrationsDue(ctx context.Context, now, stale time.Time) ([]OSDMigration, error) {
	return collect(ctx, s, "SELECT "+osdMigCols+osdMigFrom+`
		WHERE (m.purged_at IS NULL AND m.expires_at IS NOT NULL AND m.expires_at < $1)
		   OR (m.state = 'capturing' AND m.updated_at < $2)
		ORDER BY m.id`, scanOSDMig, now, stale)
}

// ResetOSDRegistrationUse makes a one-time registration usable again.
func (s *Store) ResetOSDRegistrationUse(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, "UPDATE osd_registrations SET used_at = NULL WHERE id = $1", id)
	return err
}

// FindOSDRegistration finds a registration by serial number or MAC address,
// used up or not (the identifiers are unique).
func (s *Store) FindOSDRegistration(ctx context.Context, serial, mac string) (OSDRegistration, error) {
	return scanOSDReg(s.pool.QueryRow(ctx, "SELECT "+osdRegCols+osdRegFrom+`
		WHERE (r.serial <> '' AND lower(r.serial) = lower($1)) OR (r.mac <> '' AND r.mac = $2)
		ORDER BY (r.serial <> '' AND lower(r.serial) = lower($1)) DESC LIMIT 1`, serial, mac))
}
