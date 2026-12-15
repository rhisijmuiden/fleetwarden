// Package modules lists the parts of FleetWarden that an administrator can
// switch on or off, and keeps track of which ones are on.
//
// A module that is off disappears from the web interface, its API answers
// 404 module_disabled, the server stops its background work and agents get
// no jobs for it. Its data is kept, so switching it on again brings
// everything back. Every module is on unless an administrator turned it off,
// except DefaultOff modules (optional integrations), which are off until an
// administrator turns them on.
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
	Intune             = "intune"
)

// Def describes one module.
type Def struct {
	Key string `json:"key"`
	// Planned modules are known but not built yet: hidden on the Modules
	// page and always reported as on, so code merged early keeps working.
	Planned bool `json:"-"`
	// DefaultOff modules are off unless the stored settings switch them on.
	DefaultOff bool `json:"-"`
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
	{Key: EndpointManagement},
	{Key: Browsers},
	{Key: Drivers},
	{Key: DeviceMgmt},
	{Key: Security},
	{Key: OSDeploy},
	{Key: Power},
	{Key: Assets},
	{Key: SelfService},
	{Key: MCP},
	{Key: MacOS, Planned: true},
	{Key: WindowsServer},
	{Key: Intune, DefaultOff: true},
}

// Known reports whether key names a module.
func Known(key string) bool {
	_, ok := find(key)
	return ok
}

func find(key string) (Def, bool) {
	for _, d := range All {
		if d.Key == key {
			return d, true
		}
	}
	return Def{}, false
}

// IsDefaultOff reports whether a module is off unless switched on.
func IsDefaultOff(key string) bool {
	d, _ := find(key)
	return d.DefaultOff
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

// State holds the stored overrides: which modules are switched off, and
// which default-off modules are switched on. The zero value has every module
// in its default state. It is safe for concurrent use.
type State struct {
	mu  sync.RWMutex
	set map[string]bool // key -> enabled, only keys that differ from the default
}

// Set replaces the state with the stored overrides (key -> enabled).
// Unknown keys and values equal to the default are ignored.
func (s *State) Set(overrides map[string]bool) {
	set := map[string]bool{}
	for k, on := range overrides {
		d, ok := find(k)
		if ok && on == d.DefaultOff {
			set[k] = on
		}
	}
	s.mu.Lock()
	s.set = set
	s.mu.Unlock()
}

// On reports whether the module is switched on. Planned modules are always
// on; unknown keys are off.
func (s *State) On(key string) bool {
	d, ok := find(key)
	if !ok {
		return false
	}
	if d.Planned {
		return true
	}
	if s == nil {
		return !d.DefaultOff
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if on, ok := s.set[key]; ok {
		return on
	}
	return !d.DefaultOff
}

// Overrides returns what must be stored to keep the given state: off for
// normal modules, on for default-off modules. Unknown keys are dropped.
func Overrides(on func(key string) bool) map[string]bool {
	out := map[string]bool{}
	for _, d := range Available() {
		if v := on(d.Key); v == d.DefaultOff {
			out[d.Key] = v
		}
	}
	return out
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
