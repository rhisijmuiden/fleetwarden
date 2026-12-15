package agentproto

import (
	"path"
	"regexp"
	"strings"
	"time"
)

// Profile migration (OS deployment): the agent on the old Windows copies a
// user profile to the server before the machine is installed again; the agent
// on the new Windows puts it back.
//
// Control messages travel signed over the control channel like every other
// message. The data does not: the source agent posts the stream in chunks to
// PathMigration+id+"/data?offset=N" (signed, at most TransferChunk bytes, in
// order, offset = bytes the server has), the target agent reads it with
// signed GETs of the same path (offset a multiple of TransferChunk, the
// server answers one chunk). The server keeps the stream encrypted; the
// agents only see it over TLS.
//
// The stream is a tar archive compressed with zstd. Names are relative to the
// profile folder with forward slashes; directories come before their
// contents. A PAX record "FW.attr" holds the Windows file attributes as a
// decimal number. Hive files (NTUSER.DAT, UsrClass.dat and their .LOG1 and
// .LOG2 files) are in the stream like any file and only restored when the
// user keeps the same SID.
//
// The zstd stream may be several frames one after the other (agents compress
// blocks of the archive in parallel); a zstd reader reads them as one. An
// empty file entry with the PAX record "FW.drop" takes back the file entry
// just before it of the same name: the file ended early while the capture
// read it, so its content was padded with zeros to keep the archive valid. A
// restore removes that file again (an agent that does not know the record
// restores it as an empty file).
const (
	// server -> agent
	TypeMigrationCapture  = "migration.capture"  // MigrationCapture
	TypeMigrationRestore  = "migration.restore"  // MigrationRestore
	TypeMigrationCancel   = "migration.cancel"   // MigrationCancel
	TypeMigrationProfiles = "migration.profiles" // envelope ID = request id, no body
	// agent -> server
	TypeMigrationStatus      = "migration.status"       // MigrationStatus
	TypeMigrationProfileList = "migration.profile.list" // envelope ID = request id, MigrationProfileList

	PathMigration = "/agent/v1/migrations/" // + id + "/data"

	// OSDAdminComment is the description of the local administrator an OS
	// deployment makes; the agent does not take its profile for the main one.
	OSDAdminComment = "Local administrator (FleetWarden)"

	// MaxMigrationSize is the hard limit on one stream (plain bytes).
	MaxMigrationSize int64 = 500 << 30
	// DefaultMigrationLimit is the size limit when the options set none.
	DefaultMigrationLimitGB = 100
	MaxMigrationExcludes    = 50
	MaxMigrationProfiles    = 200
)

// Migration phases and states in MigrationStatus.
const (
	MigrationPhaseCapture = "capture"
	MigrationPhaseRestore = "restore"

	MigrationRunning = "running"
	// MigrationWaiting: the restore cannot start yet; Reason says why.
	MigrationWaiting   = "waiting"
	MigrationCompleted = "completed"
	MigrationFailed    = "failed"
	MigrationCanceled  = "canceled"
)

// Reasons a restore waits.
const (
	WaitUserLoggedOn    = "user_logged_on"    // the user's profile is loaded
	WaitAccountUnknown  = "account_unknown"   // the SID does not resolve here (not joined to the domain or Entra yet)
	WaitAccountMissing  = "account_missing"   // a local account that may not be made again
	WaitSetupInProgress = "setup_in_progress" // Windows setup (OOBE) is not finished
)

// Account types.
const (
	AccountLocal  = "local"
	AccountDomain = "domain"
	AccountEntra  = "entra"
)

// Skip counters in MigrationStatus.Skipped.
const (
	SkipCloud    = "cloud"    // OneDrive and other cloud-only placeholders
	SkipLocked   = "locked"   // could not be read
	SkipExcluded = "excluded" // caches, temp files, excluded patterns
	SkipTooLarge = "tooLarge" // larger than MaxFileGB
	SkipOneDrive = "oneDrive" // files in OneDrive folders when SkipOneDrive is set
	SkipOutlook  = "outlook"  // .ost files when SkipOutlookCache is set
)

// MigrationOptions say what is copied. The zero value is not the default:
// the server fills in DefaultMigrationOptions for a new migration.
type MigrationOptions struct {
	// SkipOneDrive leaves the user's OneDrive folders out: OneDrive brings
	// them back when the user signs in.
	SkipOneDrive bool `json:"skipOneDrive"`
	// SkipOutlookCache leaves .ost files out; Outlook downloads them again.
	SkipOutlookCache bool `json:"skipOutlookCache"`
	// RecreateLocalAccount makes a local account again on the new Windows,
	// with a one-time password the user must change.
	RecreateLocalAccount bool `json:"recreateLocalAccount"`
	// RestoreAdmin puts a recreated local account back in Administrators
	// when it was a member on the old Windows.
	RestoreAdmin bool `json:"restoreAdmin"`
	// LimitGB stops the capture when the stream grows past it (0: default).
	LimitGB int `json:"limitGB,omitempty"`
	// Excludes are extra patterns relative to the profile folder, with
	// forward slashes and * and ? wildcards (path.Match per segment), like
	// "Downloads" or "AppData/Local/Spotify".
	Excludes []string `json:"excludes,omitempty"`
}

// DefaultMigrationOptions is what a new migration starts with.
func DefaultMigrationOptions() MigrationOptions {
	return MigrationOptions{SkipOneDrive: true, SkipOutlookCache: true, RecreateLocalAccount: true, RestoreAdmin: false,
		LimitGB: DefaultMigrationLimitGB}
}

var sidRE = regexp.MustCompile(`^S-1-[0-9]+(-[0-9]+){1,14}$`)

// ValidSID reports whether s looks like a Windows SID.
func ValidSID(s string) bool { return len(s) <= 184 && sidRE.MatchString(s) }

// ValidExclude reports whether a pattern is a usable relative pattern.
func ValidExclude(p string) bool {
	if p == "" || len(p) > 260 || strings.ContainsAny(p, "\\:\x00") || strings.HasPrefix(p, "/") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		if _, err := path.Match(seg, ""); err != nil {
			return false
		}
	}
	return true
}

// MigrationCapture asks the source agent to copy a profile to the server.
type MigrationCapture struct {
	ID int64 `json:"id"`
	// UserSID picks the profile; empty: the main user (see MigrationProfile.Main).
	UserSID string           `json:"userSid,omitempty"`
	Options MigrationOptions `json:"options"`
}

// MigrationRestore asks the target agent to put a profile back.
type MigrationRestore struct {
	ID          int64            `json:"id"`
	UserSID     string           `json:"userSid"`
	UserName    string           `json:"userName"`
	AccountType string           `json:"accountType"`
	WasAdmin    bool             `json:"wasAdmin"`
	Options     MigrationOptions `json:"options"`
	// Password is the one-time password for a recreated local account; only
	// set when Options.RecreateLocalAccount and the account is local.
	Password string `json:"password,omitempty"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
}

// MigrationCancel stops a capture or restore that runs or waits.
type MigrationCancel struct {
	ID int64 `json:"id"`
}

// MigrationStatus reports on a capture or restore. The agent sends one when
// it starts, about every 5 seconds while it runs, when it waits (once per
// reason change) and when it ends.
type MigrationStatus struct {
	ID     int64  `json:"id"`
	Phase  string `json:"phase"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"` // with MigrationWaiting
	// Message is for people; with MigrationFailed it says what went wrong.
	Message string `json:"message,omitempty"`

	// Set by the capture once known (the first status that has them).
	UserSID     string `json:"userSid,omitempty"`
	UserName    string `json:"userName,omitempty"`
	AccountType string `json:"accountType,omitempty"`
	WasAdmin    bool   `json:"wasAdmin,omitempty"`

	// Progress. Files and Size are totals once known (capture: after the
	// scan; restore: from the stream as it goes).
	Files     int   `json:"files,omitempty"`
	FilesDone int   `json:"filesDone,omitempty"`
	Size      int64 `json:"size,omitempty"` // capture: bytes sent so far (plain stream)
	BytesDone int64 `json:"bytesDone,omitempty"`

	Skipped map[string]int `json:"skipped,omitempty"`
	// SHA256 of the plain stream, with a completed capture.
	SHA256 string    `json:"sha256,omitempty"`
	At     time.Time `json:"at"`
}

// MigrationProfile is a user profile on a device.
type MigrationProfile struct {
	SID         string     `json:"sid"`
	UserName    string     `json:"userName"` // DOMAIN\user; empty when the SID no longer resolves
	AccountType string     `json:"accountType"`
	Path        string     `json:"path"`
	LastUsed    *time.Time `json:"lastUsed,omitempty"`
	Loaded      bool       `json:"loaded"` // signed in now
	Admin       bool       `json:"admin"`  // member of the local Administrators group
	// Main marks the profile the agent picks when none is named: the most
	// recently used profile of a real user (not the built-in or deployment
	// admin accounts, not service profiles).
	Main bool `json:"main"`
	// SizeBytes is a quick estimate (0 when unknown).
	SizeBytes int64 `json:"sizeBytes,omitempty"`
}

// MigrationProfileList answers TypeMigrationProfiles.
type MigrationProfileList struct {
	Profiles []MigrationProfile `json:"profiles"`
	Error    string             `json:"error,omitempty"`
}
