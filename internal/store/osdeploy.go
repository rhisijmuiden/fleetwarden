package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
)

// ---- OS deployment: Windows sources ----

// OSDEdition is one image in a source's install.wim or install.esd.
type OSDEdition struct {
	Index       int    `json:"index"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Edition     string `json:"edition"` // EditionID, e.g. Professional
	Arch        string `json:"arch"`
	Build       string `json:"build"`
	Languages   string `json:"languages"`
	Size        int64  `json:"size"`
}

// OSDSource is an uploaded Windows ISO, unpacked.
type OSDSource struct {
	ID          int64        `json:"id"`
	Name        string       `json:"name"`
	FileName    string       `json:"fileName"`
	State       string       `json:"state"`
	Error       string       `json:"error"`
	ImageFile   string       `json:"imageFile"`
	ImageSize   int64        `json:"imageSize"`
	ImageSHA256 string       `json:"imageSha256"`
	Editions    []OSDEdition `json:"editions"`
	Arch        string       `json:"arch"`
	Build       string       `json:"build"`
	CreatedBy   string       `json:"createdBy"`
	CreatedAt   time.Time    `json:"createdAt"`
	InUse       int          `json:"inUse"` // profiles that use it
}

const osdSourceCols = `s.id, s.name, s.file_name, s.state, s.error, s.image_file, s.image_size, s.image_sha256, s.editions,
	s.arch, s.build, s.created_by, s.created_at, (SELECT count(*) FROM osd_profiles p WHERE p.source_id = s.id)`

func scanOSDSource(row pgx.Row) (OSDSource, error) {
	var o OSDSource
	var eds []byte
	err := row.Scan(&o.ID, &o.Name, &o.FileName, &o.State, &o.Error, &o.ImageFile, &o.ImageSize, &o.ImageSHA256, &eds,
		&o.Arch, &o.Build, &o.CreatedBy, &o.CreatedAt, &o.InUse)
	if err != nil {
		return o, mapErr(err)
	}
	o.Editions = []OSDEdition{}
	_ = json.Unmarshal(eds, &o.Editions)
	return o, nil
}

// ListOSDSources returns every source, newest first.
func (s *Store) ListOSDSources(ctx context.Context) ([]OSDSource, error) {
	return collect(ctx, s, "SELECT "+osdSourceCols+" FROM osd_sources s ORDER BY s.created_at DESC", scanOSDSource)
}

// OSDSourceByID returns a source.
func (s *Store) OSDSourceByID(ctx context.Context, id int64) (OSDSource, error) {
	return scanOSDSource(s.pool.QueryRow(ctx, "SELECT "+osdSourceCols+" FROM osd_sources s WHERE s.id = $1", id))
}

// CreateOSDSource adds a source in state importing.
func (s *Store) CreateOSDSource(ctx context.Context, name, fileName, by string) (OSDSource, error) {
	var id int64
	if err := s.pool.QueryRow(ctx, `INSERT INTO osd_sources (name, file_name, created_by) VALUES ($1, $2, $3) RETURNING id`,
		name, fileName, by).Scan(&id); err != nil {
		return OSDSource{}, mapErr(err)
	}
	return s.OSDSourceByID(ctx, id)
}

// FinishOSDSource stores the result of an import.
func (s *Store) FinishOSDSource(ctx context.Context, o OSDSource) error {
	eds, _ := json.Marshal(o.Editions)
	_, err := s.pool.Exec(ctx, `UPDATE osd_sources SET state = $2, error = $3, image_file = $4, image_size = $5, image_sha256 = $6,
		editions = $7, arch = $8, build = $9 WHERE id = $1`, o.ID, o.State, o.Error, o.ImageFile, o.ImageSize, o.ImageSHA256, eds, o.Arch, o.Build)
	return err
}

// RenameOSDSource changes a source's display name.
func (s *Store) RenameOSDSource(ctx context.Context, id int64, name string) error {
	return execOne(ctx, s, "UPDATE osd_sources SET name = $2 WHERE id = $1", id, name)
}

// DeleteOSDSource removes a source; profiles that use it block the delete (ErrConflict).
func (s *Store) DeleteOSDSource(ctx context.Context, id int64) error {
	var n int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM osd_profiles WHERE source_id = $1", id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrConflict
	}
	return execOne(ctx, s, "DELETE FROM osd_sources WHERE id = $1", id)
}

// FailInterruptedOSDJobs marks imports and builds that a restart cut off as failed.
func (s *Store) FailInterruptedOSDJobs(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, "UPDATE osd_sources SET state = 'failed', error = 'interrupted by a server restart' WHERE state = 'importing'"); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, "UPDATE osd_media SET state = 'failed', error = 'interrupted by a server restart' WHERE state = 'building'")
	return err
}

// ---- drivers ----

// OSDDriver is a driver package for WinPE or for the installed Windows.
type OSDDriver struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Usage        string    `json:"usage"` // pe or os
	Manufacturer string    `json:"manufacturer"`
	Model        string    `json:"model"`
	FileName     string    `json:"fileName"`
	SHA256       string    `json:"sha256"`
	Size         int64     `json:"size"`
	Notes        string    `json:"notes"`
	CreatedAt    time.Time `json:"createdAt"`
}

const osdDriverCols = `id, name, usage, manufacturer, model, file_name, sha256, size, notes, created_at`

func scanOSDDriver(row pgx.Row) (OSDDriver, error) {
	var d OSDDriver
	err := row.Scan(&d.ID, &d.Name, &d.Usage, &d.Manufacturer, &d.Model, &d.FileName, &d.SHA256, &d.Size, &d.Notes, &d.CreatedAt)
	return d, mapErr(err)
}

// ListOSDDrivers returns every driver package.
func (s *Store) ListOSDDrivers(ctx context.Context) ([]OSDDriver, error) {
	return collect(ctx, s, "SELECT "+osdDriverCols+" FROM osd_drivers ORDER BY usage, lower(manufacturer), lower(model), lower(name)", scanOSDDriver)
}

// OSDDriverByID returns a driver package.
func (s *Store) OSDDriverByID(ctx context.Context, id int64) (OSDDriver, error) {
	return scanOSDDriver(s.pool.QueryRow(ctx, "SELECT "+osdDriverCols+" FROM osd_drivers WHERE id = $1", id))
}

// OSDDriversByIDs returns the packages with the given ids.
func (s *Store) OSDDriversByIDs(ctx context.Context, ids []int64) ([]OSDDriver, error) {
	return collect(ctx, s, "SELECT "+osdDriverCols+" FROM osd_drivers WHERE id = ANY($1) ORDER BY id", scanOSDDriver, ids)
}

// CreateOSDDriver stores a package's metadata.
func (s *Store) CreateOSDDriver(ctx context.Context, d OSDDriver) (OSDDriver, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO osd_drivers (name, usage, manufacturer, model, file_name, sha256, size, notes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, d.Name, d.Usage, d.Manufacturer, d.Model, d.FileName, d.SHA256, d.Size, d.Notes).Scan(&id)
	if err != nil {
		return d, mapErr(err)
	}
	return s.OSDDriverByID(ctx, id)
}

// UpdateOSDDriver changes a package's name, usage and match.
func (s *Store) UpdateOSDDriver(ctx context.Context, d OSDDriver) (OSDDriver, error) {
	if err := execOne(ctx, s, `UPDATE osd_drivers SET name = $2, usage = $3, manufacturer = $4, model = $5, notes = $6 WHERE id = $1`,
		d.ID, d.Name, d.Usage, d.Manufacturer, d.Model, d.Notes); err != nil {
		return d, err
	}
	return s.OSDDriverByID(ctx, d.ID)
}

// DeleteOSDDriver removes a package and every reference to it.
func (s *Store) DeleteOSDDriver(ctx context.Context, id int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, t := range []string{"osd_profiles", "osd_media", "osd_registrations"} {
		if _, err := tx.Exec(ctx, "UPDATE "+t+" SET driver_ids = array_remove(driver_ids, $1) WHERE $1 = ANY(driver_ids)", id); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, "DELETE FROM osd_drivers WHERE id = $1", id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

// OSDDriverFiles returns the stored files every package refers to.
func (s *Store) OSDDriverFiles(ctx context.Context) (map[string]bool, error) {
	rows, err := s.pool.Query(ctx, "SELECT DISTINCT sha256 FROM osd_drivers")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out[v] = true
	}
	return out, rows.Err()
}

// ---- profiles ----

// OSDProfile says how a machine is installed.
type OSDProfile struct {
	ID                int64     `json:"id"`
	Name              string    `json:"name"`
	Description       string    `json:"description"`
	SourceID          int64     `json:"sourceId"`
	SourceName        string    `json:"sourceName"`
	ImageIndex        int       `json:"imageIndex"`
	EditionName       string    `json:"editionName"`
	GroupID           *int64    `json:"groupId"`
	GroupName         string    `json:"groupName"`
	HostnameTemplate  string    `json:"hostnameTemplate"`
	UILanguage        string    `json:"uiLanguage"`
	UserLocale        string    `json:"userLocale"`
	InputLocale       string    `json:"inputLocale"`
	TimeZone          string    `json:"timeZone"`
	JoinType          string    `json:"joinType"`
	Workgroup         string    `json:"workgroup"`
	Domain            string    `json:"domain"`
	DomainOU          string    `json:"domainOu"`
	DomainUser        string    `json:"domainUser"`
	DomainPasswordEnc string    `json:"-"`
	HasDomainPassword bool      `json:"hasDomainPassword"`
	AdminUser         string    `json:"adminUser"`
	AdminPasswordMode string    `json:"adminPasswordMode"`
	AdminPasswordEnc  string    `json:"-"`
	HasAdminPassword  bool      `json:"hasAdminPassword"`
	ProductKeyEnc     string    `json:"-"`
	HasProductKey     bool      `json:"hasProductKey"`
	Organization      string    `json:"organization"`
	DriverIDs         []int64   `json:"driverIds"`
	InWizard          bool      `json:"inWizard"`
	ServerFeatures    []string  `json:"serverFeatures"`
	AutopilotHandover bool      `json:"autopilotHandover"` // Intune part 3, see SetOSDProfileAutopilotHandover
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

const osdProfileCols = `p.id, p.name, p.description, p.source_id, s.name, p.image_index,
	COALESCE((SELECT e->>'name' FROM jsonb_array_elements(s.editions) e WHERE (e->>'index')::int = p.image_index LIMIT 1), ''),
	p.group_id, COALESCE(g.name, ''), p.hostname_template, p.ui_language, p.user_locale, p.input_locale, p.time_zone, p.join_type, p.workgroup,
	p.domain, p.domain_ou, p.domain_user, p.domain_password_enc, p.admin_user, p.admin_password_mode, p.admin_password_enc,
	p.product_key_enc, p.organization, p.driver_ids, p.in_wizard, p.server_features, p.created_at, p.updated_at,
	p.autopilot_handover`

const osdProfileFrom = ` FROM osd_profiles p JOIN osd_sources s ON s.id = p.source_id LEFT JOIN device_groups g ON g.id = p.group_id`

func scanOSDProfile(row pgx.Row) (OSDProfile, error) {
	var p OSDProfile
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.SourceID, &p.SourceName, &p.ImageIndex, &p.EditionName, &p.GroupID, &p.GroupName,
		&p.HostnameTemplate, &p.UILanguage, &p.UserLocale, &p.InputLocale, &p.TimeZone, &p.JoinType, &p.Workgroup, &p.Domain, &p.DomainOU,
		&p.DomainUser, &p.DomainPasswordEnc, &p.AdminUser, &p.AdminPasswordMode, &p.AdminPasswordEnc, &p.ProductKeyEnc,
		&p.Organization, &p.DriverIDs, &p.InWizard, &p.ServerFeatures, &p.CreatedAt, &p.UpdatedAt, &p.AutopilotHandover)
	if err != nil {
		return p, mapErr(err)
	}
	p.HasDomainPassword, p.HasAdminPassword, p.HasProductKey = p.DomainPasswordEnc != "", p.AdminPasswordEnc != "", p.ProductKeyEnc != ""
	if p.DriverIDs == nil {
		p.DriverIDs = []int64{}
	}
	if p.ServerFeatures == nil {
		p.ServerFeatures = []string{}
	}
	return p, nil
}

// ListOSDProfiles returns every profile by name.
func (s *Store) ListOSDProfiles(ctx context.Context) ([]OSDProfile, error) {
	return collect(ctx, s, "SELECT "+osdProfileCols+osdProfileFrom+" ORDER BY lower(p.name)", scanOSDProfile)
}

// OSDProfileByID returns a profile.
func (s *Store) OSDProfileByID(ctx context.Context, id int64) (OSDProfile, error) {
	return scanOSDProfile(s.pool.QueryRow(ctx, "SELECT "+osdProfileCols+osdProfileFrom+" WHERE p.id = $1", id))
}

// SaveOSDProfile creates (ID 0) or updates a profile. The encrypted fields are
// stored as given; the caller keeps the old values when nothing new was sent.
func (s *Store) SaveOSDProfile(ctx context.Context, p OSDProfile) (OSDProfile, error) {
	if p.DriverIDs == nil {
		p.DriverIDs = []int64{}
	}
	if p.ServerFeatures == nil {
		p.ServerFeatures = []string{}
	}
	args := []any{p.Name, p.Description, p.SourceID, p.ImageIndex, p.GroupID, p.HostnameTemplate, p.UILanguage, p.InputLocale,
		p.TimeZone, p.JoinType, p.Workgroup, p.Domain, p.DomainOU, p.DomainUser, p.DomainPasswordEnc, p.AdminUser,
		p.AdminPasswordMode, p.AdminPasswordEnc, p.ProductKeyEnc, p.Organization, p.DriverIDs, p.InWizard, p.UserLocale, p.ServerFeatures}
	if p.ID == 0 {
		err := s.pool.QueryRow(ctx, `INSERT INTO osd_profiles (name, description, source_id, image_index, group_id, hostname_template,
			ui_language, input_locale, time_zone, join_type, workgroup, domain, domain_ou, domain_user, domain_password_enc, admin_user,
			admin_password_mode, admin_password_enc, product_key_enc, organization, driver_ids, in_wizard, user_locale, server_features)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24) RETURNING id`, args...).Scan(&p.ID)
		if err != nil {
			return p, mapErr(err)
		}
	} else if err := execOne(ctx, s, `UPDATE osd_profiles SET name = $1, description = $2, source_id = $3, image_index = $4, group_id = $5,
			hostname_template = $6, ui_language = $7, input_locale = $8, time_zone = $9, join_type = $10, workgroup = $11, domain = $12,
			domain_ou = $13, domain_user = $14, domain_password_enc = $15, admin_user = $16, admin_password_mode = $17,
			admin_password_enc = $18, product_key_enc = $19, organization = $20, driver_ids = $21, in_wizard = $22, user_locale = $23, server_features = $24, updated_at = now()
			WHERE id = $25`, append(args, p.ID)...); err != nil {
		return p, err
	}
	return s.OSDProfileByID(ctx, p.ID)
}

// DeleteOSDProfile removes a profile and the registrations that use it.
func (s *Store) DeleteOSDProfile(ctx context.Context, id int64) error {
	return execOne(ctx, s, "DELETE FROM osd_profiles WHERE id = $1", id)
}

// ---- boot media ----

// OSDMedia is a boot medium (ISO) for one server address.
type OSDMedia struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	SourceID    *int64     `json:"sourceId"`
	SourceName  string     `json:"sourceName"`
	KeyPrefix   string     `json:"keyPrefix"`
	KeyEnc      string     `json:"-"`
	ServerURL   string     `json:"serverUrl"`
	AutoApprove bool       `json:"autoApprove"`
	Wizard      bool       `json:"wizard"`
	TrustRegs   bool       `json:"trustRegistrations"`
	AllowShell  bool       `json:"allowShell"`
	CAPEM       string     `json:"caPem"`
	DriverIDs   []int64    `json:"driverIds"`
	State       string     `json:"state"`
	Error       string     `json:"error"`
	ISOSize     int64      `json:"isoSize"`
	ISOSHA256   string     `json:"isoSha256"`
	CreatedBy   string     `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	BuiltAt     *time.Time `json:"builtAt"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	RevokedAt   *time.Time `json:"revokedAt"`
	LastUsedAt  *time.Time `json:"lastUsedAt"`
}

// Usable reports whether a machine may boot with the medium now.
func (m OSDMedia) Usable(now time.Time) bool {
	return m.RevokedAt == nil && (m.ExpiresAt == nil || now.Before(*m.ExpiresAt))
}

const osdMediaCols = `m.id, m.name, m.source_id, COALESCE(s.name, ''), m.key_prefix, m.key_enc, m.server_url, m.auto_approve, m.wizard,
	m.trust_registrations, m.allow_shell, m.ca_pem, m.driver_ids, m.state, m.error, m.iso_size, m.iso_sha256, m.created_by, m.created_at, m.built_at, m.expires_at,
	m.revoked_at, m.last_used_at`

const osdMediaFrom = ` FROM osd_media m LEFT JOIN osd_sources s ON s.id = m.source_id`

func scanOSDMedia(row pgx.Row) (OSDMedia, error) {
	var m OSDMedia
	err := row.Scan(&m.ID, &m.Name, &m.SourceID, &m.SourceName, &m.KeyPrefix, &m.KeyEnc, &m.ServerURL, &m.AutoApprove, &m.Wizard,
		&m.TrustRegs, &m.AllowShell, &m.CAPEM, &m.DriverIDs, &m.State, &m.Error, &m.ISOSize, &m.ISOSHA256, &m.CreatedBy, &m.CreatedAt, &m.BuiltAt, &m.ExpiresAt,
		&m.RevokedAt, &m.LastUsedAt)
	if m.DriverIDs == nil {
		m.DriverIDs = []int64{}
	}
	return m, mapErr(err)
}

// ListOSDMedia returns every medium, newest first.
func (s *Store) ListOSDMedia(ctx context.Context) ([]OSDMedia, error) {
	return collect(ctx, s, "SELECT "+osdMediaCols+osdMediaFrom+" ORDER BY m.created_at DESC", scanOSDMedia)
}

// OSDMediaByID returns a medium.
func (s *Store) OSDMediaByID(ctx context.Context, id int64) (OSDMedia, error) {
	return scanOSDMedia(s.pool.QueryRow(ctx, "SELECT "+osdMediaCols+osdMediaFrom+" WHERE m.id = $1", id))
}

// OSDMediaByKey returns the medium with a boot key.
func (s *Store) OSDMediaByKey(ctx context.Context, key string) (OSDMedia, error) {
	return scanOSDMedia(s.pool.QueryRow(ctx, "SELECT "+osdMediaCols+osdMediaFrom+" WHERE m.key_hash = $1", HashToken(key)))
}

// CreateOSDMedia stores a medium in state building.
func (s *Store) CreateOSDMedia(ctx context.Context, m OSDMedia, key string) (OSDMedia, error) {
	if m.DriverIDs == nil {
		m.DriverIDs = []int64{}
	}
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO osd_media (name, source_id, key_hash, key_prefix, key_enc, server_url, auto_approve, wizard,
		ca_pem, driver_ids, created_by, expires_at, trust_registrations, allow_shell)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING id`,
		m.Name, m.SourceID, HashToken(key), m.KeyPrefix, m.KeyEnc, m.ServerURL, m.AutoApprove, m.Wizard, m.CAPEM, m.DriverIDs,
		m.CreatedBy, m.ExpiresAt, m.TrustRegs, m.AllowShell).Scan(&id)
	if err != nil {
		return m, mapErr(err)
	}
	return s.OSDMediaByID(ctx, id)
}

// UpdateOSDMedia changes the settings that need no new build.
// Settings that change config.json (allow_shell) need a rebuild to reach the medium.
func (s *Store) UpdateOSDMedia(ctx context.Context, id int64, name string, autoApprove, wizard, trustRegs bool, expires *time.Time) error {
	return execOne(ctx, s, `UPDATE osd_media SET name = $2, auto_approve = $3, wizard = $4, expires_at = $5, trust_registrations = $6
		WHERE id = $1`, id, name, autoApprove, wizard, expires, trustRegs)
}

// SetOSDMediaBuilding marks a medium as being built again.
func (s *Store) SetOSDMediaBuilding(ctx context.Context, id int64) error {
	return execOne(ctx, s, "UPDATE osd_media SET state = 'building', error = '' WHERE id = $1 AND state <> 'building'", id)
}

// FinishOSDMedia stores a build result.
func (s *Store) FinishOSDMedia(ctx context.Context, id int64, state, errText string, size int64, sha string) error {
	_, err := s.pool.Exec(ctx, `UPDATE osd_media SET state = $2, error = $3, iso_size = $4, iso_sha256 = $5,
		built_at = CASE WHEN $2 = 'ready' THEN now() ELSE built_at END WHERE id = $1`, id, state, errText, size, sha)
	return err
}

// RevokeOSDMedia stops a medium from working.
func (s *Store) RevokeOSDMedia(ctx context.Context, id int64) error {
	return execOne(ctx, s, "UPDATE osd_media SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL", id)
}

// DeleteOSDMedia removes a medium.
func (s *Store) DeleteOSDMedia(ctx context.Context, id int64) error {
	return execOne(ctx, s, "DELETE FROM osd_media WHERE id = $1", id)
}

// TouchOSDMedia records that a machine used the medium.
func (s *Store) TouchOSDMedia(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, "UPDATE osd_media SET last_used_at = now() WHERE id = $1", id)
	return err
}

// ---- registrations ----

// OSDRegistration is a machine known in advance.
type OSDRegistration struct {
	ID          int64      `json:"id"`
	MAC         string     `json:"mac"`
	Serial      string     `json:"serial"`
	UUID        string     `json:"uuid"`
	Hostname    string     `json:"hostname"`
	ProfileID   int64      `json:"profileId"`
	ProfileName string     `json:"profileName"`
	GroupID     *int64     `json:"groupId"`
	GroupName   string     `json:"groupName"`
	DriverIDs   []int64    `json:"driverIds"`
	Notes       string     `json:"notes"`
	Once        bool       `json:"once"`
	UsedAt      *time.Time `json:"usedAt"`
	CreatedBy   string     `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
}

const osdRegCols = `r.id, r.mac, r.serial, r.uuid, r.hostname, r.profile_id, p.name, r.group_id, COALESCE(g.name, ''), r.driver_ids,
	r.notes, r.once, r.used_at, r.created_by, r.created_at`

const osdRegFrom = ` FROM osd_registrations r JOIN osd_profiles p ON p.id = r.profile_id LEFT JOIN device_groups g ON g.id = r.group_id`

func scanOSDReg(row pgx.Row) (OSDRegistration, error) {
	var r OSDRegistration
	err := row.Scan(&r.ID, &r.MAC, &r.Serial, &r.UUID, &r.Hostname, &r.ProfileID, &r.ProfileName, &r.GroupID, &r.GroupName,
		&r.DriverIDs, &r.Notes, &r.Once, &r.UsedAt, &r.CreatedBy, &r.CreatedAt)
	if r.DriverIDs == nil {
		r.DriverIDs = []int64{}
	}
	return r, mapErr(err)
}

// ListOSDRegistrations returns the registrations within a scope. A
// registration without its own group falls back to its profile's group.
func (s *Store) ListOSDRegistrations(ctx context.Context, sc Scope) ([]OSDRegistration, error) {
	return collect(ctx, s, "SELECT "+osdRegCols+osdRegFrom+` WHERE $1 OR COALESCE(r.group_id, p.group_id) = ANY($2)
		ORDER BY lower(r.hostname)`, scanOSDReg, sc.All, sc.groups())
}

// OSDRegistrationByID returns a registration.
func (s *Store) OSDRegistrationByID(ctx context.Context, id int64) (OSDRegistration, error) {
	return scanOSDReg(s.pool.QueryRow(ctx, "SELECT "+osdRegCols+osdRegFrom+" WHERE r.id = $1", id))
}

// MatchOSDRegistration finds the registration for a machine: by SMBIOS UUID,
// then serial number, then any of its MAC addresses. A used-up one-time
// registration does not match.
func (s *Store) MatchOSDRegistration(ctx context.Context, hw osdproto.Hardware) (OSDRegistration, error) {
	uuid, serial := osdproto.NormalizeUUID(hw.UUID), osdproto.NormalizeSerial(hw.Serial)
	macs := []string{}
	for _, m := range hw.MACs {
		if v := osdproto.NormalizeMAC(m); v != "" {
			macs = append(macs, v)
		}
	}
	return scanOSDReg(s.pool.QueryRow(ctx, "SELECT "+osdRegCols+osdRegFrom+`
		WHERE NOT (r.once AND r.used_at IS NOT NULL)
		  AND ((r.uuid <> '' AND r.uuid = $1) OR (r.serial <> '' AND lower(r.serial) = lower($2)) OR (r.mac <> '' AND r.mac = ANY($3)))
		ORDER BY (r.uuid <> '' AND r.uuid = $1) DESC, (r.serial <> '' AND lower(r.serial) = lower($2)) DESC LIMIT 1`, uuid, serial, macs))
}

// SaveOSDRegistration creates (ID 0) or updates a registration.
func (s *Store) SaveOSDRegistration(ctx context.Context, r OSDRegistration) (OSDRegistration, error) {
	id, err := saveOSDRegistration(ctx, s.pool, r)
	if err != nil {
		return r, err
	}
	return s.OSDRegistrationByID(ctx, id)
}

// osdQuerier is a pool or a transaction.
type osdQuerier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func saveOSDRegistration(ctx context.Context, q osdQuerier, r OSDRegistration) (int64, error) {
	if r.DriverIDs == nil {
		r.DriverIDs = []int64{}
	}
	args := []any{r.MAC, r.Serial, r.UUID, r.Hostname, r.ProfileID, r.GroupID, r.DriverIDs, r.Notes, r.Once}
	if r.ID == 0 {
		err := q.QueryRow(ctx, `INSERT INTO osd_registrations (mac, serial, uuid, hostname, profile_id, group_id, driver_ids, notes, once, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`, append(args, r.CreatedBy)...).Scan(&r.ID)
		return r.ID, mapErr(err)
	}
	tag, err := q.Exec(ctx, `UPDATE osd_registrations SET mac = $1, serial = $2, uuid = $3, hostname = $4, profile_id = $5,
			group_id = $6, driver_ids = $7, notes = $8, once = $9, used_at = CASE WHEN $9 THEN used_at END WHERE id = $10`, append(args, r.ID)...)
	if err != nil {
		return 0, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return 0, ErrNotFound
	}
	return r.ID, nil
}

// DeleteOSDRegistration removes a registration.
func (s *Store) DeleteOSDRegistration(ctx context.Context, id int64) error {
	return execOne(ctx, s, "DELETE FROM osd_registrations WHERE id = $1", id)
}

// ---- deployments ----

// OSDDeployment is one machine that booted a medium.
type OSDDeployment struct {
	ID               string            `json:"id"`
	MediaID          *int64            `json:"mediaId"`
	MediaName        string            `json:"mediaName"`
	RegistrationID   *int64            `json:"registrationId"`
	Code             string            `json:"code"`
	State            string            `json:"state"`
	Hardware         osdproto.Hardware `json:"hardware"`
	MAC              string            `json:"mac"`
	Serial           string            `json:"serial"`
	UUID             string            `json:"uuid"`
	Manufacturer     string            `json:"manufacturer"`
	Model            string            `json:"model"`
	Hostname         string            `json:"hostname"`
	ProfileID        *int64            `json:"profileId"`
	ProfileName      string            `json:"profileName"`
	GroupID          *int64            `json:"groupId"`
	GroupName        string            `json:"groupName"`
	Disk             int               `json:"disk"`
	Step             string            `json:"step"`
	Percent          int               `json:"percent"`
	Message          string            `json:"message"`
	Error            string            `json:"error"`
	TokenID          *int64            `json:"-"`
	DeviceID         *string           `json:"deviceId"`
	AdminUser        string            `json:"adminUser"`
	AdminPasswordEnc string            `json:"-"`
	HasAdminPassword bool              `json:"hasAdminPassword"`
	ApprovedBy       string            `json:"approvedBy"`
	IP               string            `json:"ip"`
	CreatedAt        time.Time         `json:"createdAt"`
	UpdatedAt        time.Time         `json:"updatedAt"`
	FinishedAt       *time.Time        `json:"finishedAt"`
	// The profile migration that belongs to the deployment, if any.
	MigrationID    *int64 `json:"migrationId,omitempty"`
	MigrationState string `json:"migrationState,omitempty"`
}

// Active reports whether the deployment can still change state on its own.
func (d OSDDeployment) Active() bool {
	switch d.State {
	case osdproto.StateCompleted, osdproto.StateFailed, osdproto.StateRejected, osdproto.StateCanceled:
		return false
	}
	return true
}

const osdDepCols = `d.id, d.media_id, COALESCE(m.name, ''), d.registration_id, d.code, d.state, d.hardware, d.mac, d.serial, d.uuid,
	d.manufacturer, d.model, d.hostname, d.profile_id, d.profile_name, d.group_id, COALESCE(g.name, ''), d.disk, d.step, d.percent,
	d.message, d.error, d.token_id, d.device_id::text, d.admin_user, d.admin_password_enc, d.approved_by, d.ip, d.created_at,
	d.updated_at, d.finished_at, mg.id, COALESCE(mg.state, '')`

const osdDepFrom = ` FROM osd_deployments d LEFT JOIN osd_media m ON m.id = d.media_id LEFT JOIN device_groups g ON g.id = d.group_id
	LEFT JOIN LATERAL (SELECT id, state FROM osd_migrations WHERE deployment_id = d.id ORDER BY id DESC LIMIT 1) mg ON true`

func scanOSDDep(row pgx.Row) (OSDDeployment, error) {
	var d OSDDeployment
	var hw []byte
	err := row.Scan(&d.ID, &d.MediaID, &d.MediaName, &d.RegistrationID, &d.Code, &d.State, &hw, &d.MAC, &d.Serial, &d.UUID,
		&d.Manufacturer, &d.Model, &d.Hostname, &d.ProfileID, &d.ProfileName, &d.GroupID, &d.GroupName, &d.Disk, &d.Step, &d.Percent,
		&d.Message, &d.Error, &d.TokenID, &d.DeviceID, &d.AdminUser, &d.AdminPasswordEnc, &d.ApprovedBy, &d.IP, &d.CreatedAt,
		&d.UpdatedAt, &d.FinishedAt, &d.MigrationID, &d.MigrationState)
	if err != nil {
		return d, mapErr(err)
	}
	_ = json.Unmarshal(hw, &d.Hardware)
	d.HasAdminPassword = d.AdminPasswordEnc != ""
	return d, nil
}

// OSDDeploymentQuery filters the deployment list.
type OSDDeploymentQuery struct {
	Active bool // only deployments that are not finished
	Limit  int
	Scope  Scope
}

// ListOSDDeployments returns deployments, newest first. Deployments without a
// group yet (waiting in the wizard or for approval) are visible to everyone
// who may deploy, so a technician can pick them up.
func (s *Store) ListOSDDeployments(ctx context.Context, q OSDDeploymentQuery) ([]OSDDeployment, error) {
	if q.Limit <= 0 || q.Limit > 1000 {
		q.Limit = 500
	}
	return collect(ctx, s, "SELECT "+osdDepCols+osdDepFrom+`
		WHERE ($1 OR d.group_id IS NULL OR d.group_id = ANY($2))
		  AND (NOT $3 OR d.state IN ('wizard', 'pending', 'approved', 'installing', 'rebooting'))
		ORDER BY d.created_at DESC LIMIT $4`, scanOSDDep, q.Scope.All, q.Scope.groups(), q.Active, q.Limit)
}

// OSDDeploymentByID returns a deployment.
func (s *Store) OSDDeploymentByID(ctx context.Context, id string) (OSDDeployment, error) {
	return scanOSDDep(s.pool.QueryRow(ctx, "SELECT "+osdDepCols+osdDepFrom+" WHERE d.id = $1", id))
}

// OSDDeploymentBySession returns the deployment of a client session.
func (s *Store) OSDDeploymentBySession(ctx context.Context, session string) (OSDDeployment, error) {
	return scanOSDDep(s.pool.QueryRow(ctx, "SELECT "+osdDepCols+osdDepFrom+" WHERE d.session_hash = $1", HashToken(session)))
}

// CreateOSDDeployment stores a new deployment.
func (s *Store) CreateOSDDeployment(ctx context.Context, d OSDDeployment, session string) (OSDDeployment, error) {
	hw, _ := json.Marshal(d.Hardware)
	_, err := s.pool.Exec(ctx, `INSERT INTO osd_deployments (id, media_id, registration_id, session_hash, code, state, hardware, mac,
		serial, uuid, manufacturer, model, hostname, profile_id, profile_name, group_id, disk, ip, message, approved_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)`,
		d.ID, d.MediaID, d.RegistrationID, HashToken(session), d.Code, d.State, hw, d.MAC, d.Serial, d.UUID, d.Manufacturer, d.Model,
		d.Hostname, d.ProfileID, d.ProfileName, d.GroupID, d.Disk, d.IP, d.Message, d.ApprovedBy)
	if err != nil {
		return d, mapErr(err)
	}
	return s.OSDDeploymentByID(ctx, d.ID)
}

// SetOSDChoice stores what the wizard or a technician chose and the new state.
// It only changes a deployment in one of the states in from.
func (s *Store) SetOSDChoice(ctx context.Context, d OSDDeployment, from []string) error {
	return execOne(ctx, s, `UPDATE osd_deployments SET hostname = $2, profile_id = $3, profile_name = $4, group_id = $5, disk = $6,
		state = $7, message = $8, approved_by = $9, updated_at = now() WHERE id = $1 AND state = ANY($10)`,
		d.ID, d.Hostname, d.ProfileID, d.ProfileName, d.GroupID, d.Disk, d.State, d.Message, d.ApprovedBy, from)
}

// SetOSDPlanSecrets stores the enrollment token and local administrator
// password made for the plan.
func (s *Store) SetOSDPlanSecrets(ctx context.Context, id string, tokenID int64, adminUser, adminPasswordEnc string) error {
	return execOne(ctx, s, `UPDATE osd_deployments SET token_id = $2, admin_user = $3, admin_password_enc = $4, updated_at = now() WHERE id = $1`,
		id, tokenID, adminUser, adminPasswordEnc)
}

// SetOSDState moves a deployment from one of the states in from to state.
func (s *Store) SetOSDState(ctx context.Context, id, state, message string, from []string) error {
	return execOne(ctx, s, `UPDATE osd_deployments SET state = $2, message = $3, updated_at = now(),
		finished_at = CASE WHEN $2 IN ('completed', 'failed', 'rejected', 'canceled') THEN now() END
		WHERE id = $1 AND state = ANY($4)`, id, state, message, from)
}

// SetOSDProgress records a progress report of the client.
func (s *Store) SetOSDProgress(ctx context.Context, id string, p osdproto.Progress, state string) error {
	return execOne(ctx, s, `UPDATE osd_deployments SET step = $2, percent = $3, message = $4, error = $5, state = $6, updated_at = now(),
		finished_at = CASE WHEN $6 = 'failed' THEN now() END
		WHERE id = $1 AND state IN ('approved', 'installing', 'rebooting')`, id, p.Step, p.Percent, p.Message, p.Error, state)
}

// CompleteOSDByToken marks the deployment whose enrollment token a new device
// used as completed, uses up a one-time registration and returns the deployment.
func (s *Store) CompleteOSDByToken(ctx context.Context, tokenID int64, deviceID string) (OSDDeployment, error) {
	var id string
	err := s.pool.QueryRow(ctx, `UPDATE osd_deployments SET state = 'completed', device_id = $2::uuid, step = 'done', percent = 100,
		message = '', error = '', updated_at = now(), finished_at = now(),
		features_pending = COALESCE((SELECT server_features FROM osd_profiles WHERE id = osd_deployments.profile_id), '{}')
		WHERE token_id = $1 AND state IN ('approved', 'installing', 'rebooting', 'failed') RETURNING id`, tokenID, deviceID).Scan(&id)
	if err != nil {
		return OSDDeployment{}, mapErr(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE osd_registrations SET used_at = now()
		WHERE id = (SELECT registration_id FROM osd_deployments WHERE id = $1)`, id); err != nil {
		return OSDDeployment{}, err
	}
	return s.OSDDeploymentByID(ctx, id)
}

// PendingOSDFeatures returns the Windows Server roles and features that a
// completed deployment still has to hand to the device; ErrNotFound if none.
func (s *Store) PendingOSDFeatures(ctx context.Context, deviceID string) (string, []string, error) {
	var id string
	var names []string
	err := s.pool.QueryRow(ctx, `SELECT id, features_pending FROM osd_deployments
		WHERE device_id = $1::uuid AND cardinality(features_pending) > 0
		ORDER BY finished_at DESC NULLS LAST LIMIT 1`, deviceID).Scan(&id, &names)
	if err != nil {
		return "", nil, mapErr(err)
	}
	return id, names, nil
}

// ClearOSDFeatures marks a deployment's roles and features as handed over
// (or given up), with a message for the deployment list.
func (s *Store) ClearOSDFeatures(ctx context.Context, id, message string) error {
	return execOne(ctx, s, `UPDATE osd_deployments SET features_pending = '{}', message = $2, updated_at = now()
		WHERE id = $1`, id, message)
}

// ExpireOSDDeployments ends deployments nobody touched for a while: waiting
// machines after a day, installs that stopped reporting after a week.
func (s *Store) ExpireOSDDeployments(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `WITH ended AS (
		UPDATE osd_deployments SET state = CASE WHEN state IN ('wizard', 'pending') THEN 'canceled' ELSE 'failed' END,
		message = 'timed out', finished_at = $1, updated_at = $1
		WHERE (state IN ('wizard', 'pending') AND updated_at < $1 - interval '1 day')
		   OR (state IN ('approved', 'installing', 'rebooting') AND updated_at < $1 - interval '7 days')
		RETURNING token_id)
		UPDATE enrollment_tokens SET revoked_at = $1 WHERE revoked_at IS NULL AND id IN (SELECT token_id FROM ended)`, now)
	if err == nil {
		// A server that never sent an inventory does not get its roles later.
		_, err = s.pool.Exec(ctx, `UPDATE osd_deployments SET features_pending = '{}',
			message = 'server roles not installed: no inventory within 7 days'
			WHERE cardinality(features_pending) > 0 AND finished_at < $1 - interval '7 days'`, now)
	}
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// RecentOSDInstall reports whether a machine with one of these identifiers
// restarted into Windows setup or completed since a time.
func (s *Store) RecentOSDInstall(ctx context.Context, hw osdproto.Hardware, since time.Time) (bool, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM osd_deployments WHERE state IN ('rebooting', 'completed') AND updated_at >= $4
		AND ((uuid <> '' AND uuid = $1) OR (serial <> '' AND lower(serial) = lower($2)) OR (mac <> '' AND mac = ANY($3)))`,
		hw.UUID, hw.Serial, hw.MACs, since).Scan(&n)
	return n > 0, err
}

// UseOSDRegistration marks a one-time registration as used.
func (s *Store) UseOSDRegistration(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, "UPDATE osd_registrations SET used_at = now() WHERE id = $1 AND once AND used_at IS NULL", id)
	return err
}

// DeleteOSDDeployment removes a finished deployment from the list.
func (s *Store) DeleteOSDDeployment(ctx context.Context, id string) error {
	return execOne(ctx, s, `DELETE FROM osd_deployments WHERE id = $1
		AND state IN ('completed', 'failed', 'rejected', 'canceled')`, id)
}

// ---- helpers ----

func collect[T any](ctx context.Context, s *Store, q string, scan func(pgx.Row) (T, error), args ...any) ([]T, error) {
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func execOne(ctx context.Context, s *Store, q string, args ...any) error {
	tag, err := s.pool.Exec(ctx, q, args...)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
