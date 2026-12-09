package agentproto

import (
	"regexp"
	"time"
)

// Windows Server management: the roles and features of a server, a restart
// that is pending, and services the agent watches and restarts.
//
// The server sends a ServerConfig to every Windows Server when it connects
// and whenever the watched services change; an agent that got one sends a
// ServerReport after every inventory and when the server asks for one. Role
// and feature changes travel as ServerAction with ServerActionStatus answers,
// like the security actions. A watched service that stops is reported with a
// ServerServiceEvent.

// Message types.
const (
	// server -> agent
	TypeServerConfig  = "server.config"  // ServerConfig
	TypeServerRequest = "server.request" // collect and send a ServerReport now
	TypeServerAction  = "server.action"  // ServerAction
	// agent -> server
	TypeServerReport       = "server.report"
	TypeServerActionStatus = "server.action.status"
	TypeServerServiceEvent = "server.service.event"
)

// Server actions.
const (
	ServerInstallFeatures = "features.install"
	ServerRemoveFeatures  = "features.remove"
)

// Action states, the same words as the security actions.
const (
	ServerActionRunning   = "running"
	ServerActionCompleted = "completed"
	ServerActionFailed    = "failed"
)

// Service events.
const (
	ServiceEventStopped       = "stopped"        // stopped, no restart configured
	ServiceEventRestarted     = "restarted"      // stopped and started again
	ServiceEventRestartFailed = "restart_failed" // stopped and could not be started
	ServiceEventRecovered     = "recovered"      // running again after a stop
	ServiceEventMissing       = "missing"        // not installed
)

// MaxServerFeatures bounds the features of one report (Server 2025 lists
// about 270) and of one action.
const (
	MaxServerFeatures = 600
	MaxActionFeatures = 50
	MaxWatched        = 50
)

// featureNameRE matches the Name of a Windows feature (AD-Domain-Services,
// Web-Mgmt-Console, NET-Framework-45-Core, RSAT-AD-PowerShell).
var featureNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// ValidFeatureName reports whether n can be a feature name. Names are put in
// a PowerShell command, so this check is what keeps them safe.
func ValidFeatureName(n string) bool { return featureNameRE.MatchString(n) }

// ServerConfig tells an agent that it is a managed Windows Server and which
// services it watches.
type ServerConfig struct {
	Watch []WatchedService `json:"watch"`
}

// WatchedService is a service the agent keeps an eye on.
type WatchedService struct {
	Name string `json:"name"`
	// Restart starts the service again when it stops.
	Restart bool `json:"restart"`
}

// ServerReport is the state of a Windows Server.
type ServerReport struct {
	CollectedAt time.Time       `json:"collectedAt"`
	Features    []ServerFeature `json:"features"`
	// PendingReboot is set when Windows waits for a restart; Reasons says
	// why (cbs, windows-update, file-rename, computer-rename).
	PendingReboot  bool                  `json:"pendingReboot"`
	PendingReasons []string              `json:"pendingReasons,omitempty"`
	Services       []WatchedServiceState `json:"services"`
	Errors         []string              `json:"errors,omitempty"`
}

// ServerFeature is one row of Get-WindowsFeature.
type ServerFeature struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	// Type is role, role-service or feature.
	Type   string `json:"type"`
	Parent string `json:"parent,omitempty"`
	Depth  int    `json:"depth"`
	// State is installed, available, removed (payload removed from disk)
	// or install-pending / uninstall-pending until the next restart.
	State string `json:"state"`
}

// WatchedServiceState is the current state of a watched service.
type WatchedServiceState struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName,omitempty"`
	State       string `json:"state"` // as Service.State, or missing
	StartType   string `json:"startType,omitempty"`
}

// ServerAction installs or removes roles and features.
type ServerAction struct {
	ID     int64    `json:"id"`
	Action string   `json:"action"`
	Names  []string `json:"names"`
	// ManagementTools also installs the consoles and PowerShell modules.
	ManagementTools bool `json:"managementTools,omitempty"`
	// Restart lets Windows restart the server when the change needs it.
	Restart bool `json:"restart,omitempty"`
}

// ServerActionStatus reports on a ServerAction.
type ServerActionStatus struct {
	ID            int64  `json:"id"`
	State         string `json:"state"`
	Message       string `json:"message,omitempty"`
	RestartNeeded bool   `json:"restartNeeded,omitempty"`
}

// ServerServiceEvent reports a change of a watched service.
type ServerServiceEvent struct {
	Name    string    `json:"name"`
	Event   string    `json:"event"`
	Message string    `json:"message,omitempty"`
	At      time.Time `json:"at"`
}
