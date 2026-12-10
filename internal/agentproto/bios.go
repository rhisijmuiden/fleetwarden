package agentproto

import (
	"regexp"
	"time"
)

// Device management: the BIOS of Dell, HP and Lenovo business devices,
// through the management interface the vendor builds into the firmware
// (WMI on Windows). The agent reports whether the device can be managed,
// which BIOS passwords are set and the BIOS settings; the server sets,
// changes and removes the BIOS administrator password.
//
// Passwords travel only from the server to the agent, inside the signed
// session, and only in a BIOSAction. The agent never stores them and never
// reports them back. On Windows they reach PowerShell on standard input,
// never on a command line another process could read.

// Message types.
const (
	// server -> agent
	TypeBIOSRequest = "bios.request" // collect and send a BIOSReport now
	TypeBIOSAction  = "bios.action"  // run a BIOSAction
	// agent -> server
	TypeBIOSReport       = "bios.report"
	TypeBIOSActionStatus = "bios.action.status"
)

// BIOS management interfaces.
const (
	BIOSInterfaceDell   = "dell-wmi"   // root\dcim\sysman (Dell, 2018 and later)
	BIOSInterfaceHP     = "hp-wmi"     // root\HP\InstrumentedBIOS
	BIOSInterfaceLenovo = "lenovo-wmi" // root\wmi Lenovo_* classes
	// BIOSInterfaceSysfs is Linux: /sys/class/firmware-attributes of the
	// dell-wmi-sysman, thinklmi or hp-bioscfg kernel driver.
	BIOSInterfaceSysfs = "firmware-attributes"
	BIOSInterfaceNone  = ""
)

// BIOSReport is the BIOS management state of a device.
type BIOSReport struct {
	CollectedAt time.Time `json:"collectedAt"`
	// Vendor is dell, hp or lenovo (lower case), or empty for others.
	Vendor string `json:"vendor"`
	// Interface is the management interface found, empty when there is
	// none (an older model, another vendor, a virtual machine).
	Interface string `json:"interface"`
	// AdminPassword reports whether the BIOS administrator (setup,
	// supervisor) password is set; nil when the agent could not tell.
	AdminPassword *bool `json:"adminPassword,omitempty"`
	// PowerOnPassword reports whether a power-on (system) password is set.
	PowerOnPassword *bool `json:"powerOnPassword,omitempty"`
	// PasswordMinLength and PasswordMaxLength are the limits the firmware
	// reports for the administrator password (0 when unknown).
	PasswordMinLength int `json:"passwordMinLength,omitempty"`
	PasswordMaxLength int `json:"passwordMaxLength,omitempty"`
	// CanSetFirst reports whether a first administrator password can be
	// set from Windows. Lenovo only allows changing or removing one.
	CanSetFirst bool `json:"canSetFirst"`
	// Settings are the BIOS settings the interface exposes.
	Settings []BIOSSetting `json:"settings"`
	// PendingReboot reports BIOS changes that apply at the next restart
	// (Linux; Windows does not tell).
	PendingReboot bool `json:"pendingReboot,omitempty"`
	// Errors are the parts the agent could not read (English).
	Errors []string `json:"errors,omitempty"`
}

// BIOSSetting is one BIOS setting.
type BIOSSetting struct {
	Name     string   `json:"name"`
	Value    string   `json:"value"`
	Options  []string `json:"options,omitempty"` // possible values of a list setting
	ReadOnly bool     `json:"readOnly,omitempty"`
}

// BIOS actions.
const (
	// BIOSSetPassword sets the administrator password to New. Current is
	// the password set now, or empty when there is none.
	BIOSSetPassword = "password.set"
	// BIOSClearPassword removes the administrator password Current.
	BIOSClearPassword = "password.clear"
	// BIOSSetSettings changes BIOS settings. Current is the administrator
	// password, or empty when there is none.
	BIOSSetSettings = "settings.set"
)

// BIOSSettingValue is a BIOS setting to change.
type BIOSSettingValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// BIOSSettingResult is the outcome of one setting change. Code is one of
// the BIOS action failure codes.
type BIOSSettingResult struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// BIOSAction asks the agent to run one action. The answer is a
// BIOSActionStatus with the same ID.
type BIOSAction struct {
	ID      int64  `json:"id"`
	Action  string `json:"action"`
	Current string `json:"current,omitempty"`
	New     string `json:"new,omitempty"`
	// Settings are the changes of a settings.set action.
	Settings []BIOSSettingValue `json:"settings,omitempty"`
}

// BIOS action states, the same as security actions.
const (
	BIOSActionRunning   = "running"
	BIOSActionCompleted = "completed"
	BIOSActionFailed    = "failed"
)

// BIOSActionStatus reports on a BIOSAction. Code is a short machine code
// for a failure the server explains (access_denied: the current password is
// wrong; not_supported: the firmware refuses the change from Windows;
// first_password: Lenovo needs the first password set in the BIOS setup;
// busy: a reboot must apply earlier changes first).
type BIOSActionStatus struct {
	ID      int64  `json:"id"`
	State   string `json:"state"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	// Results are the outcomes per setting of a settings.set action.
	Results []BIOSSettingResult `json:"results,omitempty"`
}

// BIOS action failure codes.
const (
	BIOSCodeAccessDenied  = "access_denied"
	BIOSCodeNotSupported  = "not_supported"
	BIOSCodeFirstPassword = "first_password"
	BIOSCodeBusy          = "busy"
	BIOSCodeNoInterface   = "no_interface"
	BIOSCodeInvalid       = "invalid_password"
	BIOSCodeInvalidValue  = "invalid_value"   // the firmware refused the value
	BIOSCodeUnknownName   = "unknown_setting" // the firmware has no such setting
)

// BIOSSettingNameRE and BIOSSettingValueRE are what a BIOS setting name and
// value may hold: no separators the vendor interfaces use (Lenovo splits
// on commas, semicolons and colons) and no control characters.
var (
	BIOSSettingNameRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _\-./()&+']{0,99}$`)
	BIOSSettingValueRE = regexp.MustCompile(`^[^,;:\x00-\x1f\x7f"<>]{0,200}$`)
)
