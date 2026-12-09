// Package osdproto is the protocol between the FleetWarden server and the
// WinPE client on a FleetWarden boot medium (OS deployment).
//
// The boot medium carries config.json (Config): the server address and a
// boot key. The client says hello with the key and the hardware it runs on;
// the server answers with a session token, which authenticates every later
// call as "Authorization: Bearer <session>".
//
// A machine the server knows (registered by MAC address, serial number or
// SMBIOS UUID) gets its plan at once and installs unattended. Any other
// machine shows a wizard: the technician picks a profile and a host name, and
// the request waits for approval in the web interface unless the medium
// approves requests itself.
package osdproto

import (
	"regexp"
	"strings"
)

// Paths on the server. They live outside /api so the web interface's session
// and CSRF rules do not apply; the boot key and session token do.
const (
	PathPrefix   = "/osd"
	PathHello    = "/osd/v1/hello"
	PathRequest  = "/osd/v1/request"
	PathStatus   = "/osd/v1/status"
	PathProgress = "/osd/v1/progress"
	PathFiles    = "/osd/v1/files/" // image, agent.msi, client.exe, driver/{id}
)

// ConfigPath is where config.json lives inside the WinPE image.
const ConfigPath = `X:\fleetwarden\config.json`

// Config is written into the boot medium.
type Config struct {
	Server  string `json:"server"`
	BootKey string `json:"bootKey"`
	MediaID int64  `json:"mediaId"`
	Name    string `json:"name"`
	// CAPEM holds extra root certificates for a server behind an internal
	// certificate authority. Public roots are built into the client.
	CAPEM string `json:"caPem,omitempty"`
	// Accent is the house-style colour for the screen (#rrggbb).
	Accent      string `json:"accent,omitempty"`
	ProductName string `json:"productName,omitempty"`
	Language    string `json:"language,omitempty"` // en or nl
	// AllowShell offers a command prompt on the error screen. Off by default:
	// after a failure the disk may already hold the answer file.
	AllowShell bool `json:"allowShell,omitempty"`
}

// Disk is one disk WinPE sees.
type Disk struct {
	Number    int    `json:"number"`
	Model     string `json:"model"`
	SizeBytes int64  `json:"sizeBytes"`
	Bus       string `json:"bus"` // NVMe, SATA, USB, SCSI, RAID, ...
	Removable bool   `json:"removable"`
}

// Hardware describes the machine the client runs on.
type Hardware struct {
	MACs         []string `json:"macs"` // aa:bb:cc:dd:ee:ff, physical adapters first
	Serial       string   `json:"serial"`
	UUID         string   `json:"uuid"`
	Manufacturer string   `json:"manufacturer"`
	Model        string   `json:"model"`
	Firmware     string   `json:"firmware"` // uefi or bios
	MemoryBytes  int64    `json:"memoryBytes"`
	Disks        []Disk   `json:"disks"`
	ClientVer    string   `json:"clientVersion"`
}

// HelloRequest opens a session.
type HelloRequest struct {
	BootKey  string   `json:"bootKey"`
	Hardware Hardware `json:"hardware"`
}

// ProfileChoice is a profile the wizard may offer.
type ProfileChoice struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	OS          string `json:"os"`
	JoinType    string `json:"joinType"` // workgroup or domain
	Domain      string `json:"domain,omitempty"`
	// HostnameTemplate is the suggested name with {serial}, {mac} and {rand}
	// already filled in for this machine.
	SuggestedHostname string `json:"suggestedHostname"`
}

// Deployment states.
const (
	StateWizard     = "wizard"     // waiting for the technician at the machine
	StatePending    = "pending"    // waiting for approval in the web interface
	StateApproved   = "approved"   // the plan is ready
	StateInstalling = "installing" // the client is installing
	StateRebooting  = "rebooting"  // Windows is applied; setup runs after the restart
	StateCompleted  = "completed"  // the agent enrolled
	StateFailed     = "failed"
	StateRejected   = "rejected"
	StateCanceled   = "canceled"
)

// HelloResponse answers a hello.
type HelloResponse struct {
	Session      string          `json:"session"`
	DeploymentID string          `json:"deploymentId"`
	Code         string          `json:"code"` // short code shown on screen and in the web interface
	State        string          `json:"state"`
	Known        bool            `json:"known"` // a registration matched
	Hostname     string          `json:"hostname,omitempty"`
	Profiles     []ProfileChoice `json:"profiles,omitempty"`
	Plan         *Plan           `json:"plan,omitempty"`
	Message      string          `json:"message,omitempty"`
	// ClientSHA256 is the client the server ships; an older client on the
	// medium downloads it from PathFiles+"client.exe" and runs it instead.
	ClientSHA256 string `json:"clientSha256,omitempty"`
	ClientVer    string `json:"clientVersion,omitempty"`
}

// InstallRequest is what the technician chose in the wizard.
type InstallRequest struct {
	ProfileID int64  `json:"profileId"`
	Hostname  string `json:"hostname"`
	DiskNum   int    `json:"disk"`
}

// StatusResponse answers a status poll.
type StatusResponse struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	Plan    *Plan  `json:"plan,omitempty"`
}

// File is something the client downloads from the server.
type File struct {
	Name   string `json:"name"`
	URL    string `json:"url"` // relative to the server address
	SHA256 string `json:"sha256,omitempty"`
	Size   int64  `json:"size"`
}

// Plan is everything the client needs to install the machine.
type Plan struct {
	Hostname   string `json:"hostname"`
	Image      File   `json:"image"`
	ImageIndex int    `json:"imageIndex"`
	Disk       int    `json:"disk"` // -1: the client picks the first fixed internal disk
	// Unattend is written to Windows\Panther\unattend.xml.
	Unattend string `json:"unattend"`
	// InstallScript is Windows\Setup\Scripts\fleetwarden-install.cmd: it
	// installs the agent in the specialize pass (and again from
	// SetupComplete.cmd if that failed), then removes secrets.
	InstallScript string `json:"installScript"`
	// SetupComplete runs as SYSTEM at the end of Windows setup
	// (Windows\Setup\Scripts\SetupComplete.cmd). It installs the agent.
	SetupComplete string `json:"setupComplete"`
	AgentMSI      File   `json:"agentMsi"`
	// Drivers are .zip or .cab packages with .inf drivers, injected into the
	// applied image with DISM.
	Drivers []File `json:"drivers"`
}

// Progress reports a step.
type Progress struct {
	Step    string `json:"step"` // partition, download, apply, drivers, finish, reboot
	Percent int    `json:"percent"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
	Done    bool   `json:"done,omitempty"` // the client is about to restart into Windows
}

// Steps of an installation, in order.
var Steps = []string{"partition", "download", "apply", "drivers", "finish", "reboot"}

var macRe = regexp.MustCompile(`^[0-9a-f]{12}$`)

// NormalizeMAC returns aa:bb:cc:dd:ee:ff, or "" when v is no MAC address.
func NormalizeMAC(v string) string {
	v = strings.ToLower(v)
	v = strings.NewReplacer(":", "", "-", "", ".", "", " ", "").Replace(v)
	if !macRe.MatchString(v) || v == "000000000000" || v == "ffffffffffff" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < 12; i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(v[i : i+2])
	}
	return b.String()
}

// NormalizeUUID lower-cases an SMBIOS UUID and drops braces; placeholder
// values that many machines report are returned as "".
func NormalizeUUID(v string) string {
	v = strings.ToLower(strings.Trim(strings.TrimSpace(v), "{}"))
	switch v {
	case "", "00000000-0000-0000-0000-000000000000", "ffffffff-ffff-ffff-ffff-ffffffffffff", "03000200-0400-0500-0006-000700080009":
		return ""
	}
	return v
}

// placeholderSerials are values firmware reports when no serial number was set.
var placeholderSerials = map[string]bool{
	"": true, "0": true, "none": true, "default string": true, "to be filled by o.e.m.": true,
	"system serial number": true, "not specified": true, "not applicable": true, "0123456789": true, "n/a": true,
}

// NormalizeSerial trims a serial number and returns "" for placeholders.
func NormalizeSerial(v string) string {
	v = strings.TrimSpace(v)
	if placeholderSerials[strings.ToLower(v)] {
		return ""
	}
	return v
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,13}[A-Za-z0-9])?$`)

// ValidHostname reports whether v is a valid Windows computer name: 1-15
// letters, digits and hyphens, not only digits, no hyphen at either end.
func ValidHostname(v string) bool {
	if !hostRe.MatchString(v) {
		return false
	}
	return strings.Trim(v, "0123456789") != ""
}
