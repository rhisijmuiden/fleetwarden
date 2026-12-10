package agentproto

import "time"

// Patch management messages.
//
// The agent scans for missing updates (Windows Update, apt) when the server
// asks and reports them. The server decides, from the device group's patch
// policy, which updates are approved and when the maintenance window is
// open, and then sends one install job. The agent asks the logged-on user
// first when the policy wants that (the tray pop-up on Windows), installs,
// and restarts the device according to the reboot policy.
const (
	// server -> agent
	TypePatchConfig  = "patch.config"  // settings the agent applies itself
	TypePatchScan    = "patch.scan"    // scan for missing updates now
	TypePatchInstall = "patch.install" // install updates (one job at a time)
	// agent -> server
	TypePatchScanResult = "patch.scan.result"
	TypePatchStatus     = "patch.status"
)

// Update categories. Windows classifications map onto these; on Linux an
// update is "security" when it comes from a security suite, else "other".
const (
	CategorySecurity   = "security"
	CategoryCritical   = "critical"
	CategoryCumulative = "cumulative"
	CategoryDefinition = "definition"
	CategoryDriver     = "driver"
	CategoryFeature    = "feature"
	CategoryOther      = "other"
)

// Categories lists the update categories in display order.
var Categories = []string{CategorySecurity, CategoryCritical, CategoryCumulative, CategoryDefinition, CategoryDriver, CategoryFeature, CategoryOther}

// ValidCategory reports whether c is a known category.
func ValidCategory(c string) bool {
	for _, k := range Categories {
		if k == c {
			return true
		}
	}
	return false
}

// Reboot policies.
const (
	RebootNever     = "never"     // report that a restart is needed, never restart
	RebootAutomatic = "automatic" // restart right after installing (with a short notice to the user)
	RebootPrompt    = "prompt"    // ask the user; restart after the last postpone
	// RebootDeadline lets the user pick when to restart, up to a deadline.
	// It is a policy setting only: jobs carry it as RebootPrompt plus
	// PatchInstall.Deadline, so older agents still restart after postpones.
	RebootDeadline = "deadline"
)

// ValidReboot reports whether r is a known reboot policy.
func ValidReboot(r string) bool { return r == RebootNever || r == RebootAutomatic || r == RebootPrompt }

// PatchConfig carries the policy settings the agent applies on its own.
type PatchConfig struct {
	// Managed is true when a patch policy applies to the device.
	Managed bool `json:"managed"`
	// TakeOverWindowsUpdate turns off Windows' own automatic installs, so
	// updates only arrive through FleetWarden.
	TakeOverWindowsUpdate bool `json:"takeOverWindowsUpdate"`
	// ManageDrivers stops Windows from fetching drivers by itself (also when
	// a new device is plugged in): drivers come from the repository only.
	ManageDrivers bool `json:"manageDrivers,omitempty"`
	// Branding for the user pop-up (white label).
	ProductName string `json:"productName"`
	AccentColor string `json:"accentColor"`

	// Windows Update takeover settings (Windows only, server-wide). They
	// apply while Managed is true; PausedUntil applies to every device.
	//
	// MicrosoftUpdate also offers updates for other Microsoft products
	// (Office MSI, .NET, SQL Server tools) through the Microsoft Update service.
	MicrosoftUpdate bool `json:"microsoftUpdate,omitempty"`
	// HideCheckForUpdates removes the user's access to Windows Update in
	// Settings, so users cannot install or pause updates themselves.
	HideCheckForUpdates bool `json:"hideCheckForUpdates,omitempty"`
	// PinProduct and PinVersion keep Windows on one feature version (for
	// example "Windows 11" and "24H2"); empty means no pin.
	PinProduct string `json:"pinProduct,omitempty"`
	PinVersion string `json:"pinVersion,omitempty"`
	// OverrideConflicts points Windows back at Microsoft when a WSUS server
	// is configured by policy, and clears policies that defer updates. The
	// agent restores what it changed when the setting goes off.
	OverrideConflicts bool `json:"overrideConflicts,omitempty"`
	// PausedUntil is the emergency stop: no update installs until then.
	PausedUntil time.Time `json:"pausedUntil,omitzero"`
	// CacheUpdates asks the agent to list the download files of each
	// missing update with its scans, so the server can cache them.
	CacheUpdates bool `json:"cacheUpdates,omitempty"`
	// NotifyActivity shows the logged-on user a short notification when
	// FleetWarden installs or removes software or installs updates.
	NotifyActivity bool `json:"notifyActivity,omitempty"`
	// OfflineScan scans with Microsoft's offline catalog (wsusscn2.cab)
	// from the server cache: OfflineScanFallback when Microsoft can't be
	// reached, OfflineScanAlways for devices without internet. Empty: online.
	OfflineScan string `json:"offlineScan,omitempty"`
	// ScanCab is the offline catalog in the server cache (with OfflineScan).
	ScanCab *ScanCab `json:"scanCab,omitempty"`
}

// Offline scan modes.
const (
	OfflineScanFallback = "fallback"
	OfflineScanAlways   = "always"
)

// SourceOfflineScan is the scan source of a scan made with wsusscn2.cab.
const SourceOfflineScan = "offline-scan"

// ScanCab is a version of Microsoft's offline scan catalog, fetched from
// PathWUCache + SHA256 (or a distribution server).
type ScanCab struct {
	SHA256 string    `json:"sha256"`
	Size   int64     `json:"size"`
	Date   time.Time `json:"date,omitzero"` // Microsoft's Last-Modified
}

// Progress screens shown to the logged-on user while updates install.
const (
	ScreenOff        = "off"        // nothing (only the prompts)
	ScreenWindow     = "window"     // a progress window at the bottom right
	ScreenFullscreen = "fullscreen" // full screen; the user can shrink it to the window
)

// ValidScreen reports whether s is a known progress screen.
func ValidScreen(s string) bool { return s == ScreenOff || s == ScreenWindow || s == ScreenFullscreen }

// Lock modes: when the full-screen progress screen cannot be shrunk.
const (
	LockNever   = "never"
	LockFeature = "feature" // only for feature updates (Windows upgrades)
	LockReboot  = "reboot"  // for updates that need a restart
	LockAlways  = "always"
)

// ValidLock reports whether l is a known lock mode.
func ValidLock(l string) bool {
	return l == LockNever || l == LockFeature || l == LockReboot || l == LockAlways
}

// PatchScreen says how a job shows its progress to the logged-on user.
type PatchScreen struct {
	Mode string `json:"mode"`
	// Lock keeps the full-screen progress screen on top until the job is
	// done; the user cannot shrink it.
	Lock bool `json:"lock,omitempty"`
}

// RestartDeadline is the restart plan of the "deadline" reboot policy:
// the user picks when to restart, at most MaxMinutes after the install.
// WarnMinutes before the restart a notification that can be dismissed
// appears; FinalMinutes before it a countdown that stays on screen.
type RestartDeadline struct {
	MaxMinutes   int `json:"maxMinutes"`
	WarnMinutes  int `json:"warnMinutes"`
	FinalMinutes int `json:"finalMinutes"`
}

// Valid reports whether the numbers make sense.
func (d RestartDeadline) Valid() bool {
	return d.MaxMinutes >= 5 && d.MaxMinutes <= 7*24*60 && d.WarnMinutes >= 1 && d.WarnMinutes <= 24*60 &&
		d.FinalMinutes >= 1 && d.FinalMinutes <= d.WarnMinutes
}

// PathWUCache serves Windows Update files from the server cache: + SHA-256.
const PathWUCache = "/agent/v1/wucache/"

// UpdateFile is one download file of a Windows update. Leaf is the ID of
// the bundled update the file belongs to (cumulative updates are bundles);
// empty when it belongs to the update itself.
type UpdateFile struct {
	URL  string `json:"url"`
	Leaf string `json:"leaf,omitempty"`
}

// CachedFile is a file of an update that the server has cached; the agent
// fetches it (PathWUCache + SHA256) and hands it to Windows Update.
type CachedFile struct {
	UpdateID string `json:"updateId"`
	Leaf     string `json:"leaf,omitempty"`
	Name     string `json:"name"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
}

// Conflicts the agent reports: something else also manages Windows Update.
const (
	ConflictWSUS     = "wsus"     // a WSUS server is set by Group Policy
	ConflictIntune   = "intune"   // MDM (Intune) update policies apply
	ConflictDeferral = "deferral" // Windows Update for Business deferral or pause policies
	ConflictNoAuto   = "gpo-auto" // automatic install options set by Group Policy
)

// PatchUpdate is one missing update.
type PatchUpdate struct {
	// ID is the Windows Update GUID or, on Linux, the package name.
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	KB             string    `json:"kb,omitempty"`
	Category       string    `json:"category"`
	Severity       string    `json:"severity,omitempty"` // Critical, Important, Moderate, Low
	SizeBytes      int64     `json:"sizeBytes,omitempty"`
	ReleasedAt     time.Time `json:"releasedAt,omitzero"`
	CurrentVersion string    `json:"currentVersion,omitempty"`
	NewVersion     string    `json:"newVersion,omitempty"`
	// RebootRequired is true when the update is known to need a restart.
	RebootRequired bool `json:"rebootRequired,omitempty"`
	// Files are the download files, listed when PatchConfig.CacheUpdates is on.
	Files []UpdateFile `json:"files,omitempty"`
}

// PatchScanResult answers a scan.
type PatchScanResult struct {
	ScannedAt     time.Time     `json:"scannedAt"`
	Updates       []PatchUpdate `json:"updates"`
	RebootPending bool          `json:"rebootPending"`
	// Source names the update source: windows-update, microsoft-update, wsus,
	// offline-scan (wsusscn2.cab), apt.
	Source string `json:"source"`
	// OSBuild is the Windows build (10.0.26100.2605) and OSVersion the
	// feature version (24H2); Conflicts lists Conflict* codes.
	OSBuild   string   `json:"osBuild,omitempty"`
	OSVersion string   `json:"osVersion,omitempty"`
	Conflicts []string `json:"conflicts,omitempty"`
	// Cluster is the Proxmox VE cluster the node belongs to; the server
	// patches one node of a cluster at a time.
	Cluster string `json:"cluster,omitempty"`
	Error   string `json:"error,omitempty"`
	// Drivers lists the driver and firmware updates on offer; DriversScanned
	// is false for agents that do not look for them (older versions), so
	// the server keeps what it knew. DriverError is a failed driver scan.
	Drivers        []DriverUpdate `json:"drivers,omitempty"`
	DriversScanned bool           `json:"driversScanned,omitempty"`
	DriverError    string         `json:"driverError,omitempty"`
}

// PatchInstall asks the agent to install updates.
type PatchInstall struct {
	RunID int64 `json:"runId"`
	// Updates lists the IDs to install. Empty means: only restart when a
	// restart is pending.
	Updates []string `json:"updates"`
	Reboot  string   `json:"reboot"`
	// Notify asks the logged-on user before installing (Windows pop-up).
	Notify           bool `json:"notify"`
	MaxPostpones     int  `json:"maxPostpones"`
	PostponeMinutes  int  `json:"postponeMinutes"`
	CountdownSeconds int  `json:"countdownSeconds"`
	// Drivers are repository driver and firmware updates, installed after
	// the Windows or apt updates.
	Drivers []DriverInstall `json:"drivers,omitempty"`
	// Cache lists the files of the updates that come from the server cache.
	// With CacheOnly an update whose files cannot be fetched fails instead
	// of being downloaded from Microsoft.
	Cache     []CachedFile `json:"cache,omitempty"`
	CacheOnly bool         `json:"cacheOnly,omitempty"`
	// Screen is the progress screen for the logged-on user (nil = off).
	Screen *PatchScreen `json:"screen,omitempty"`
	// Deadline replaces the postpone prompt before a restart (Reboot is
	// then RebootPrompt for older agents).
	Deadline *RestartDeadline `json:"deadline,omitempty"`
}

// Patch job states reported in PatchStatus.
const (
	PatchSent        = "sent" // server side only: sent, no answer yet
	PatchWaitingUser = "waiting-user"
	PatchPostponed   = "postponed"
	PatchInstalling  = "installing"
	PatchRebooting   = "rebooting"
	PatchCompleted   = "completed"
	PatchFailed      = "failed"
)

// PatchFinished reports whether a job state is final.
func PatchFinished(state string) bool { return state == PatchCompleted || state == PatchFailed }

// PatchResult is the outcome of one update.
type PatchResult struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// PatchStatus reports the progress of a PatchInstall job.
type PatchStatus struct {
	RunID          int64         `json:"runId"`
	State          string        `json:"state"`
	Message        string        `json:"message,omitempty"`
	Results        []PatchResult `json:"results,omitempty"`
	RebootRequired bool          `json:"rebootRequired"`
	Postpones      int           `json:"postpones"`
	PostponedUntil time.Time     `json:"postponedUntil,omitzero"`
	// Percent is how far the install is (0-100) while installing.
	Percent int `json:"percent,omitempty"`
	// RestartBy is when the device restarts at the latest (deadline policy).
	RestartBy time.Time `json:"restartBy,omitzero"`
	// RestartAt is the restart time the user picked.
	RestartAt time.Time `json:"restartAt,omitzero"`
}
