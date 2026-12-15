package agentproto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// Configuration management.
//
// An administrator makes configurations (browser policies, registry values,
// scripts, ...) and assigns them to device groups. The server sends every
// device the full list of configurations that apply to it (ConfigPolicy)
// whenever that list changes. The agent keeps the list on disk, applies it,
// and applies it again every ReapplyMinutes: a setting that someone changed
// is put back. Settings the agent made for a configuration that no longer
// applies are removed. After every run the agent reports the state of each
// configuration (ConfigStatus).
const (
	// server -> agent
	TypeConfigPolicy = "config.policy" // the configurations that apply now
	TypeConfigApply  = "config.apply"  // apply everything now (the "Apply now" button)
	// agent -> server
	TypeConfigStatus = "config.status"
)

// Configuration types.
const (
	ConfigBrowser  = "browser"  // browser policies for Chrome, Edge and Firefox
	ConfigRegistry = "registry" // Windows registry values (HKLM, or HKCU of every user)
	ConfigScript   = "script"   // a PowerShell, cmd, bash or sh script
	ConfigDrives   = "drives"   // network drives of the users (Windows)
	ConfigPrinters = "printers" // printers, with their drivers (Windows)
	ConfigDesktop  = "desktop"  // wallpaper and screen lock (Windows)
	ConfigPower    = "power"    // screen and sleep timeouts (Windows)
	ConfigAdmins   = "admins"   // members of the local Administrators group and other local groups (Windows)
	ConfigFirewall = "firewall" // Windows Firewall rules
	// Endpoint Management policies.
	ConfigDeviceControl = "devicecontrol" // USB storage, phones and CD/DVD (Windows, Linux)
	ConfigWorkstation   = "workstation"   // look of the desktop, taskbar and Explorer (Windows)
	ConfigBitLocker     = "bitlocker"     // encrypt the system drive and fixed drives (Windows)
)

// ConfigTypes lists the types per platform.
var ConfigTypes = map[string][]string{
	"windows": {ConfigBrowser, ConfigRegistry, ConfigScript, ConfigDrives, ConfigPrinters,
		ConfigDesktop, ConfigPower, ConfigAdmins, ConfigFirewall, ConfigDeviceControl, ConfigWorkstation, ConfigBitLocker},
	"linux": {ConfigBrowser, ConfigScript, ConfigDeviceControl},
}

// ValidConfigType reports whether a configuration type exists on a platform.
func ValidConfigType(platform, typ string) bool {
	for _, t := range ConfigTypes[platform] {
		if t == typ {
			return true
		}
	}
	return false
}

// DefaultReapplyMinutes is how often the agent checks and repairs the
// settings when the server does not say otherwise.
const DefaultReapplyMinutes = 30

// ConfigPolicy is the complete set of configurations for one device, in the
// order they apply: when two configurations set the same thing, the later
// one wins.
type ConfigPolicy struct {
	Items          []ConfigItem `json:"items"`
	ReapplyMinutes int          `json:"reapplyMinutes"`
}

// Hash identifies the content of a policy, so the agent and server can tell
// which version a report is about.
func (p ConfigPolicy) Hash() string {
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

// ConfigItem is one configuration. Exactly one of the settings fields is
// set, matching Type.
type ConfigItem struct {
	ID       int64  `json:"id"`
	Revision int    `json:"revision"` // goes up with every change
	Name     string `json:"name"`
	Type     string `json:"type"`

	Browser  *BrowserPolicy    `json:"browser,omitempty"`
	Registry *RegistrySettings `json:"registry,omitempty"`
	Script   *ScriptConfig     `json:"script,omitempty"`
	Drives   *DriveSettings    `json:"drives,omitempty"`
	Printers *PrinterSettings  `json:"printers,omitempty"`
	Desktop  *DesktopSettings  `json:"desktop,omitempty"`
	Power    *PowerSettings    `json:"power,omitempty"`
	Admins   *AdminSettings    `json:"admins,omitempty"`
	Firewall *FirewallSettings `json:"firewall,omitempty"`

	DeviceControl *DeviceControlSettings `json:"deviceControl,omitempty"`
	Workstation   *WorkstationSettings   `json:"workstation,omitempty"`
	BitLocker     *BitLockerSettings     `json:"bitlocker,omitempty"`
}

// Browser keys.
const (
	BrowserChrome  = "chrome"
	BrowserEdge    = "edge"
	BrowserFirefox = "firefox"
)

// Startup modes of a browser policy.
const (
	StartupDefault = ""        // leave it to the user
	StartupNewTab  = "newtab"  // open the new tab page
	StartupRestore = "restore" // continue where the user left off
	StartupURLs    = "urls"    // open StartupURLs
)

// BrowserPolicy sets browser policies. Empty fields are not managed.
type BrowserPolicy struct {
	Browsers []string `json:"browsers"` // chrome, edge, firefox
	// Homepage is the page of the home button.
	Homepage       string   `json:"homepage,omitempty"`
	ShowHomeButton *bool    `json:"showHomeButton,omitempty"`
	StartupMode    string   `json:"startupMode,omitempty"`
	StartupURLs    []string `json:"startupUrls,omitempty"`
	// PasswordManager turns the built-in password manager on or off.
	PasswordManager *bool `json:"passwordManager,omitempty"`
	// Extensions are installed and cannot be removed. Chrome and Edge take
	// extension IDs from their web stores (optionally "id;update URL");
	// Firefox takes install URLs of .xpi files.
	ChromeExtensions  []string `json:"chromeExtensions,omitempty"`
	EdgeExtensions    []string `json:"edgeExtensions,omitempty"`
	FirefoxExtensions []string `json:"firefoxExtensions,omitempty"`
	// Extra holds further policies per browser by their documented names,
	// for example {"chrome": {"BookmarkBarEnabled": true}}.
	Extra map[string]map[string]any `json:"extra,omitempty"`
	// Recommended holds policies per browser that are set as recommended
	// defaults, which users may change (Chrome and Edge; the browser
	// module). Older agents ignore it.
	Recommended map[string]map[string]any `json:"recommended,omitempty"`
}

// Registry hives.
const (
	HiveMachine = "HKLM"
	HiveUser    = "HKCU" // every user who logs on
)

// Registry value types. RegDelete removes the value.
const (
	RegString       = "string"
	RegExpandString = "expandstring"
	RegMultiString  = "multistring" // Value holds one string per line
	RegDWord        = "dword"
	RegQWord        = "qword"
	RegDelete       = "delete"
)

// RegistryValue is one value to set or remove.
type RegistryValue struct {
	Hive  string `json:"hive"`
	Key   string `json:"key"`  // without the hive, e.g. SOFTWARE\Contoso\App
	Name  string `json:"name"` // empty: the default value
	Type  string `json:"type"`
	Value string `json:"value,omitempty"` // numbers in decimal
}

// RegistrySettings sets registry values. Values set by a configuration that
// no longer applies are removed again, unless Keep is set.
type RegistrySettings struct {
	Values []RegistryValue `json:"values"`
	Keep   bool            `json:"keep,omitempty"`
}

// Script shells.
const (
	ShellPowerShell = "powershell"
	ShellCmd        = "cmd"
	ShellBash       = "bash"
	ShellSh         = "sh"
)

// ScriptShells lists the shells per platform.
var ScriptShells = map[string][]string{
	"windows": {ShellPowerShell, ShellCmd},
	"linux":   {ShellBash, ShellSh},
}

// When a script runs.
const (
	TriggerOnce     = "once"     // once per device, again after a change
	TriggerStartup  = "startup"  // after every start of the device
	TriggerLogon    = "logon"    // when a user logs on (Windows)
	TriggerInterval = "interval" // every IntervalMinutes
)

// Who a script runs as.
const (
	RunAsSystem = "system" // SYSTEM or root
	RunAsUser   = "user"   // the logged-on user, in their session (Windows)
)

// ScriptConfig runs a script.
type ScriptConfig struct {
	Shell           string `json:"shell"`
	Content         string `json:"content"`
	RunAs           string `json:"runAs"`
	Trigger         string `json:"trigger"`
	IntervalMinutes int    `json:"intervalMinutes,omitempty"`
	TimeoutMinutes  int    `json:"timeoutMinutes"`
}

// DriveMapping maps a network drive for every user who logs on. Path may
// hold %USERNAME% and %USERDOMAIN%, which the agent fills in per user.
type DriveMapping struct {
	Letter string `json:"letter"` // H
	Path   string `json:"path"`   // \\server\home\%USERNAME%
	Label  string `json:"label,omitempty"`
}

// DriveSettings maps network drives. The user's own Windows sign-in is
// used to connect; on a PC without a domain Windows asks for a password the
// first time, unless the user has the same account on the server.
type DriveSettings struct {
	Drives []DriveMapping `json:"drives"`
}

// Printer kinds.
const (
	PrinterShared = "shared" // a printer shared by a print server: \\server\name
	PrinterIP     = "ip"     // a network printer by its address (TCP/IP)
)

// Who gets a shared printer.
const (
	PrinterDevice = "device" // every user of the device
	PrinterUser   = "user"   // added in the profile of each user who logs on
)

// TCP/IP printer protocols.
const (
	PrinterRaw = "raw" // RAW on PortNumber (9100)
	PrinterLPR = "lpr" // LPR with Queue
)

// Printer adds one printer.
type Printer struct {
	Kind string `json:"kind"`
	// Path of a shared printer, and who gets it.
	Path  string `json:"path,omitempty"`
	Scope string `json:"scope,omitempty"`
	// A TCP/IP printer: its name on the device, address and driver.
	Name     string `json:"name,omitempty"`
	Address  string `json:"address,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Port     int    `json:"port,omitempty"`
	Queue    string `json:"queue,omitempty"`
	Driver   string `json:"driver,omitempty"`
	// DriverINF is the .inf file of the driver, on a share or the device,
	// for a driver that is not in Windows yet.
	DriverINF string `json:"driverInf,omitempty"`
	// Default makes it the default printer of every user.
	Default bool `json:"default,omitempty"`
}

// PrinterSettings adds printers. Printers the agent added are removed again
// when they are no longer configured.
type PrinterSettings struct {
	Printers []Printer `json:"printers"`
}

// Wallpaper styles.
var WallpaperStyles = []string{"fill", "fit", "stretch", "center", "tile", "span"}

// DesktopSettings sets the wallpaper of every user and the screen lock.
// Empty fields are not managed. They are Windows policies: the user cannot
// change them, and the wallpaper changes at the next sign-in.
type DesktopSettings struct {
	// Wallpaper is an image on the device or a share (C:\..., \\server\...).
	Wallpaper      string `json:"wallpaper,omitempty"`
	WallpaperStyle string `json:"wallpaperStyle,omitempty"`
	// LockMinutes locks the PC after this many minutes without input.
	LockMinutes int `json:"lockMinutes,omitempty"`
}

// PowerSettings sets timeouts in minutes, on mains power (AC) and on battery
// (DC); 0 is never, nil is not managed. They are Windows power policies:
// the user cannot change them.
type PowerSettings struct {
	MonitorAC   *int `json:"monitorAc,omitempty"`
	MonitorDC   *int `json:"monitorDc,omitempty"`
	SleepAC     *int `json:"sleepAc,omitempty"`
	SleepDC     *int `json:"sleepDc,omitempty"`
	HibernateAC *int `json:"hibernateAc,omitempty"`
	HibernateDC *int `json:"hibernateDc,omitempty"`
}

// AdminSettings adds accounts to the local Administrators group
// (S-1-5-32-544, whatever its name in the language of Windows). Members the
// agent added are removed again when they are no longer configured; other
// members stay.
type AdminSettings struct {
	// Members are accounts or groups: DOMAIN\name, a local name,
	// AzureAD\user@example.com, or a SID.
	Members []string `json:"members"`
	// Groups adds members to other local groups (and to Administrators,
	// the same as Members).
	Groups []GroupMembers `json:"groups,omitempty"`
}

// GroupMembers adds accounts to one local group.
type GroupMembers struct {
	// Group is a key of LocalGroups, or LocalGroupCustom with Name.
	Group string `json:"group"`
	// Name is the name of a custom local group; the agent makes the group
	// when it does not exist. Groups are never removed.
	Name    string   `json:"name,omitempty"`
	Members []string `json:"members"`
}

// LocalGroupCustom is the Group of a local group named by Name.
const LocalGroupCustom = "custom"

// LocalGroupAdministrators is the key of the local Administrators group.
const LocalGroupAdministrators = "administrators"

// LocalGroups are the built-in local groups a configuration can add members
// to, by their well-known SIDs: their names depend on the language of
// Windows.
var LocalGroups = map[string]string{
	LocalGroupAdministrators:        "S-1-5-32-544",
	"users":                         "S-1-5-32-545",
	"remoteDesktopUsers":            "S-1-5-32-555",
	"remoteManagementUsers":         "S-1-5-32-580",
	"backupOperators":               "S-1-5-32-551",
	"networkConfigurationOperators": "S-1-5-32-556",
	"eventLogReaders":               "S-1-5-32-573",
	"performanceLogUsers":           "S-1-5-32-559",
	"performanceMonitorUsers":       "S-1-5-32-558",
	"distributedComUsers":           "S-1-5-32-562",
	"hyperVAdministrators":          "S-1-5-32-578",
}

// Firewall rule fields.
const (
	FirewallIn    = "in"
	FirewallOut   = "out"
	FirewallAllow = "allow"
	FirewallBlock = "block"
)

// FirewallProtocols are the protocols a rule can match; "any" matches all.
var FirewallProtocols = []string{"any", "tcp", "udp", "icmpv4", "icmpv6"}

// FirewallProfiles are the Windows network profiles.
var FirewallProfiles = []string{"domain", "private", "public"}

// FirewallRule is one rule. Empty fields match everything.
type FirewallRule struct {
	Name      string `json:"name"`
	Direction string `json:"direction"`
	Action    string `json:"action"`
	Protocol  string `json:"protocol"`
	// LocalPorts and RemotePorts are comma separated ports and ranges
	// (80,443,8000-8080), for TCP and UDP only.
	LocalPorts  string `json:"localPorts,omitempty"`
	RemotePorts string `json:"remotePorts,omitempty"`
	// RemoteAddresses are comma separated addresses, ranges and subnets
	// (192.168.1.0/24, 10.0.0.1-10.0.0.9), or LocalSubnet.
	RemoteAddresses string `json:"remoteAddresses,omitempty"`
	// Program is the full path of the program the rule is for.
	Program  string   `json:"program,omitempty"`
	Profiles []string `json:"profiles,omitempty"` // empty: all
}

// FirewallGroup is the Windows Firewall group of the rules FleetWarden makes.
const FirewallGroup = "FleetWarden"

// FirewallSettings adds firewall rules, in the group FirewallGroup. Rules
// the agent added are removed again when they are no longer configured.
type FirewallSettings struct {
	Rules []FirewallRule `json:"rules"`
}

// Device access levels of a device control configuration.
const (
	AccessAllow    = ""         // not managed: the device works as usual
	AccessReadOnly = "readonly" // files can be read but not written
	AccessBlock    = "block"    // the device cannot be used
	// AccessEncrypted (removable storage on Windows only): writing needs a
	// drive protected by BitLocker To Go; other drives are read-only.
	AccessEncrypted = "encrypted"
)

// DeviceControlSettings limits removable devices. Only storage classes are
// touched: mice, keyboards, headsets, webcams and other USB devices keep
// working. Empty fields are not managed.
type DeviceControlSettings struct {
	// RemovableStorage covers USB sticks, external disks and memory cards.
	RemovableStorage string `json:"removableStorage,omitempty"`
	// Phones covers phones, tablets and cameras that connect as portable
	// devices (MTP/PTP; Windows only).
	Phones string `json:"phones,omitempty"`
	// Optical covers CD, DVD and Blu-ray drives.
	Optical string `json:"optical,omitempty"`
	// BlockExecute stops programs from running from removable storage
	// (Windows).
	BlockExecute bool `json:"blockExecute,omitempty"`
	// DisableAutorun turns off AutoPlay and autorun for every drive
	// (Windows).
	DisableAutorun bool `json:"disableAutorun,omitempty"`
}

// DeviceAccessLevels lists the valid levels per device kind and platform.
var DeviceAccessLevels = map[string]map[string][]string{
	"windows": {
		"removableStorage": {AccessAllow, AccessReadOnly, AccessBlock, AccessEncrypted},
		"phones":           {AccessAllow, AccessReadOnly, AccessBlock},
		"optical":          {AccessAllow, AccessReadOnly, AccessBlock},
	},
	"linux": {
		"removableStorage": {AccessAllow, AccessReadOnly, AccessBlock},
		"optical":          {AccessAllow, AccessBlock},
	},
}

// Workstation choices.
const (
	ThemeLight = "light"
	ThemeDark  = "dark"

	TaskbarLeft   = "left"
	TaskbarCenter = "center"

	SearchHidden = "hidden"
	SearchIcon   = "icon"
	SearchBox    = "box"
)

// DesktopIcons shows (true) or hides (false) the standard desktop icons;
// nil leaves an icon to the user.
type DesktopIcons struct {
	ThisPC       *bool `json:"thisPc,omitempty"`
	RecycleBin   *bool `json:"recycleBin,omitempty"`
	UserFiles    *bool `json:"userFiles,omitempty"`
	Network      *bool `json:"network,omitempty"`
	ControlPanel *bool `json:"controlPanel,omitempty"`
}

// WorkstationSettings sets how the Windows desktop looks for every user.
// Empty fields are not managed. Most of them are user preferences that the
// agent puts back when they change; taskbar changes show after the next
// sign-in.
type WorkstationSettings struct {
	Theme          string       `json:"theme,omitempty"`
	TaskbarAlign   string       `json:"taskbarAlign,omitempty"`
	Search         string       `json:"search,omitempty"`
	HideTaskView   bool         `json:"hideTaskView,omitempty"`
	HideWidgets    bool         `json:"hideWidgets,omitempty"`
	DisableCopilot bool         `json:"disableCopilot,omitempty"`
	ShowExtensions bool         `json:"showExtensions,omitempty"`
	Icons          DesktopIcons `json:"icons,omitzero"`
	// Shortcuts are put on the desktop of every user (the public desktop).
	// Shortcuts the agent made are removed when they are no longer
	// configured.
	Shortcuts []Shortcut `json:"shortcuts,omitempty"`
}

// Shortcut is a desktop shortcut to a web address or a program.
type Shortcut struct {
	Name string `json:"name"` // file name without extension
	// Target is an http(s) address or the full path of a program or file.
	Target    string `json:"target"`
	Arguments string `json:"arguments,omitempty"` // programs only
	// Icon is an .ico or .exe file, optionally with ",index" (programs).
	Icon string `json:"icon,omitempty"`
}

// BitLocker encryption methods.
const (
	BitLockerXTS128 = "xts_aes128"
	BitLockerXTS256 = "xts_aes256"
)

// BitLockerSettings makes the agent turn BitLocker on. It never turns it
// off: a drive stays encrypted when the configuration goes. Recovery keys
// reach FleetWarden with the next security report (see security.go).
type BitLockerSettings struct {
	// EncryptOS encrypts the system drive with the TPM, without a PIN.
	EncryptOS bool `json:"encryptOs,omitempty"`
	// EncryptFixed encrypts the other internal drives with a recovery
	// password and unlocks them automatically; it needs EncryptOS.
	EncryptFixed bool   `json:"encryptFixed,omitempty"`
	Method       string `json:"method,omitempty"` // default xts_aes256
	// UsedSpaceOnly encrypts only the space in use (much faster; fine for
	// new PCs).
	UsedSpaceOnly bool `json:"usedSpaceOnly,omitempty"`
}

// Configuration states in a report.
const (
	ConfigApplied = "applied" // everything is as configured
	ConfigFailed  = "failed"
	ConfigWaiting = "waiting" // waits for a user to log on, or for the next run
	// ConfigUnsupported: the device cannot apply it (no such browser, ...).
	ConfigUnsupported = "unsupported"

	// Codes of ConfigItemStatus (followed by ":<area>").
	ConfigCodePausedIntune       = "paused_intune"        // left out whole: Intune owns the area
	ConfigCodePartlyPausedIntune = "partly_paused_intune" // the settings of one area left out
)

// ConfigStatus reports the state of every configuration in the policy.
type ConfigStatus struct {
	Policy string             `json:"policy"` // ConfigPolicy.Hash of the applied policy
	Items  []ConfigItemStatus `json:"items"`
	At     time.Time          `json:"at"`
}

// ConfigItemStatus is the state of one configuration on the device.
type ConfigItemStatus struct {
	ID       int64  `json:"id"`
	Revision int    `json:"revision"`
	State    string `json:"state"`
	Message  string `json:"message,omitempty"`
	// Code is a stable code next to Message for the UI to translate, ""
	// for none: ConfigCodePausedIntune or ConfigCodePartlyPausedIntune,
	// followed by ":" and the policy area (e.g. "paused_intune:bitlocker").
	Code string `json:"code,omitempty"`
	// Repaired counts settings that had been changed outside FleetWarden
	// and were put back in this run (another tool such as Group Policy, or
	// the user, may be changing them).
	Repaired  int       `json:"repaired,omitempty"`
	AppliedAt time.Time `json:"appliedAt,omitzero"`
	// Runs are the script runs since the last report, oldest first.
	Runs []ScriptRun `json:"runs,omitempty"`
}

// ScriptRun is the outcome of one script run.
type ScriptRun struct {
	At         time.Time `json:"at"`
	User       string    `json:"user,omitempty"` // for scripts that run as the user
	ExitCode   int       `json:"exitCode"`
	Output     string    `json:"output,omitempty"`
	DurationMs int64     `json:"durationMs"`
	Error      string    `json:"error,omitempty"` // the script could not run or timed out
}
