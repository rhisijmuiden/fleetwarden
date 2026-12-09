// Package modules lists the parts of FleetWarden that an administrator can
// switch on or off, and keeps track of which ones are on.
//
// A module that is off disappears from the web interface, its API answers
// 404 module_disabled, the server stops its background work and agents get
// no jobs for it. Its data is kept, so switching it on again brings
// everything back. Every module is on unless an administrator turned it off.
//
// Adding a module: add its key below and a Def to All. A module whose code is
// not merged yet stays Planned: it is known (so code can ask On) but not
// shown on the Modules page.
package modules

import (
	"slices"
	"sync"
)

// Module keys. They are stored in settings and sent to agents, so never
// rename one.
const (
	WindowsUpdate      = "windows-update"
	LinuxUpdates       = "linux-updates"
	Software           = "software"
	Remote             = "remote"
	Manage             = "manage"
	Configurations     = "configurations"
	EndpointManagement = "endpoint-management"
	Browsers           = "browsers"
	Drivers            = "drivers"
	DeviceMgmt         = "devicemgmt"
	Security           = "security"
	OSDeploy           = "osdeploy"
	Power              = "power"
	Assets             = "assets"
	SelfService        = "selfservice"
	MCP                = "mcp"
	MacOS              = "macos"
	WindowsServer      = "windows-server"
)

// Def describes one module.
type Def struct {
	Key string `json:"key"`
	// Planned modules are known but not built yet: hidden on the Modules
	// page and always reported as on, so code merged early keeps working.
	Planned bool `json:"-"`
}

// All lists every module in the order of the Modules page. Names and
// descriptions live in the web interface's translations (modules.<key>).
var All = []Def{
	{Key: WindowsUpdate},
	{Key: LinuxUpdates},
	{Key: Software},
	{Key: Remote},
	{Key: Manage},
	{Key: Configurations},
	{Key: EndpointManagement, Planned: true},
	{Key: Browsers, Planned: true},
	{Key: Drivers},
	{Key: DeviceMgmt, Planned: true},
	{Key: Security},
	{Key: OSDeploy, Planned: true},
	{Key: Power},
	{Key: Assets},
	{Key: SelfService},
	{Key: MCP},
	{Key: MacOS, Planned: true},
	{Key: WindowsServer, Planned: true},
}

// Known reports whether key names a module.
func Known(key string) bool {
	return slices.ContainsFunc(All, func(d Def) bool { return d.Key == key })
}

// Available lists the modules that are built (not planned).
func Available() []Def {
	out := make([]Def, 0, len(All))
	for _, d := range All {
		if !d.Planned {
			out = append(out, d)
		}
	}
	return out
}

// State holds which modules are switched off. The zero value has every
// module on. It is safe for concurrent use.
type State struct {
	mu  sync.RWMutex
	off map[string]bool
}

// Set replaces the state with the stored overrides (key -> enabled).
// Unknown keys are ignored.
func (s *State) Set(overrides map[string]bool) {
	off := map[string]bool{}
	for k, on := range overrides {
		if !on && Known(k) {
			off[k] = true
		}
	}
	s.mu.Lock()
	s.off = off
	s.mu.Unlock()
}

// On reports whether the module is switched on. Planned modules are always
// on; unknown keys are off.
func (s *State) On(key string) bool {
	if s == nil {
		return Known(key)
	}
	for _, d := range All {
		if d.Key == key {
			if d.Planned {
				return true
			}
			s.mu.RLock()
			defer s.mu.RUnlock()
			return !s.off[key]
		}
	}
	return false
}

// AnyOn reports whether at least one of the modules is on.
func (s *State) AnyOn(keys ...string) bool {
	return slices.ContainsFunc(keys, s.On)
}

// Enabled lists the keys of the modules that are on, planned ones included,
// in the order of All. Agents get this list.
func (s *State) Enabled() []string {
	out := make([]string, 0, len(All))
	for _, d := range All {
		if s.On(d.Key) {
			out = append(out, d.Key)
		}
	}
	return out
}
