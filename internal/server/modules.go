package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
)

const keyModules = "modules"

// loadModules reads the module overrides from the settings.
func (s *Server) loadModules(ctx context.Context) {
	if s.st == nil {
		return
	}
	var stored map[string]bool
	if err := s.st.GetSetting(ctx, keyModules, &stored); err != nil {
		stored = nil
	}
	s.mods.Set(stored)
}

// module guards a handler with a module: while the module is off the
// handler answers 404 module_disabled. Use it for the routes of new modules.
func (s *Server) module(key string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.mods.On(key) {
			apiError(w, http.StatusNotFound, "module_disabled")
			return
		}
		h.ServeHTTP(w, r)
	})
}

// moduleRule maps a path to the modules that serve it: the path is served
// while at least one of them is on. A "*" segment matches one segment; a
// rule matches the path itself and everything below it.
type moduleRule struct {
	prefix  []string
	methods string // only these methods (space separated); empty: all
	mods    []string
}

func rule(prefix string, mods ...string) moduleRule {
	return moduleRule{prefix: strings.Split(strings.Trim(prefix, "/"), "/"), mods: mods}
}

// coreRule exempts a path below a module's prefix from the module.
func coreRule(prefix string) moduleRule { return rule(prefix) }

// moduleRules covers the routes of the modules that were built before the
// module framework. The first matching rule wins.
var moduleRules = []moduleRule{
	// Patch management serves both Windows Update and Linux updates.
	rule("/api/v1/patches/windows", modules.WindowsUpdate),
	rule("/api/v1/patches", modules.WindowsUpdate, modules.LinuxUpdates),
	rule("/api/v1/devices/*/patches", modules.WindowsUpdate, modules.LinuxUpdates),
	rule(agentproto.PathWUCache, modules.WindowsUpdate),
	// The installed software is inventory: always on.
	coreRule("/api/v1/software/installed"),
	rule("/api/v1/software", modules.Software),
	rule("/api/v1/deployments", modules.Software),
	rule("/api/v1/devices/*/software-jobs", modules.Software),
	rule(agentproto.PathSoftware, modules.Software),
	rule("/api/v1/remote", modules.Remote),
	rule("/api/v1/devices/*/remote", modules.Remote),
	rule("/api/v1/settings/remote", modules.Remote),
	rule("/api/v1/devices/*/chat", modules.Remote),
	rule(agentproto.PathRemote, modules.Remote),
	rule("/api/v1/devices/*/manage", modules.Manage),
	rule("/api/v1/transfers", modules.Manage),
	rule(agentproto.PathTransfer, modules.Manage),
	rule("/api/v1/endpoint", modules.EndpointManagement),
	rule("/api/v1/configurations", modules.Configurations),
	rule("/api/v1/config-profiles", modules.Configurations),
	rule("/api/v1/devices/*/configurations", modules.Configurations),
	rule("/api/v1/drivers", modules.Drivers),
	rule("/api/v1/devices/*/drivers", modules.Drivers),
	rule("/api/v1/vulnerabilities", modules.Security),
	rule("/api/v1/devices/*/vulnerabilities", modules.Security),
	rule("/api/v1/security", modules.Security),
	rule("/api/v1/devices/*/security", modules.Security),
	rule("/api/v1/servers", modules.WindowsServer),
	rule("/api/v1/devices/*/server", modules.WindowsServer),
	rule("/api/v1/power", modules.Power),
	rule("/api/v1/devices/*/power", modules.Power),
	rule("/api/v1/assets", modules.Assets),
	rule("/api/v1/licenses", modules.Assets),
	rule("/api/v1/devices/*/asset", modules.Assets),
	rule("/api/v1/selfservice", modules.SelfService),
	rule("/api/v1/bios", modules.DeviceMgmt),
	rule("/api/v1/devices/*/bios", modules.DeviceMgmt),
	rule("/api/v1/osdeploy", modules.OSDeploy),
	rule(osdproto.PathPrefix, modules.OSDeploy),
	rule(agentproto.PathMigration, modules.OSDeploy),
	rule("/api/v1/mcp", modules.MCP),
	rule(mcpPath, modules.MCP),
	rule("/oauth", modules.MCP),
	rule("/.well-known/oauth-authorization-server", modules.MCP),
	rule("/.well-known/oauth-protected-resource", modules.MCP),
	rule("/api/v1/intune", modules.Intune),
	rule("/api/v1/devices/*/intune", modules.Intune),
}

func (m moduleRule) match(segs []string, method string) bool {
	if len(segs) < len(m.prefix) {
		return false
	}
	for i, p := range m.prefix {
		if p != "*" && p != segs[i] {
			return false
		}
	}
	return m.methods == "" || strings.Contains(" "+m.methods+" ", " "+method+" ")
}

// pathModules returns the modules that serve a path; nil for the core.
func pathModules(method, path string) []string {
	segs := strings.Split(strings.Trim(path, "/"), "/")
	for _, r := range moduleRules {
		if r.match(segs, method) {
			return r.mods
		}
	}
	return nil
}

// moduleGate answers 404 module_disabled for the routes of switched-off
// modules, before authentication, so a disabled module looks absent.
func (s *Server) moduleGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mods := pathModules(r.Method, r.URL.Path); len(mods) > 0 && !s.mods.AnyOn(mods...) {
			apiError(w, http.StatusNotFound, "module_disabled")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// patchModuleOn reports whether patching is on for a platform.
func (s *Server) patchModuleOn(platform string) bool {
	if platform == "linux" {
		return s.mods.On(modules.LinuxUpdates)
	}
	return s.mods.On(modules.WindowsUpdate)
}

// mcpToolModules maps MCP tools to their module; tools not listed belong
// to the core.
var mcpToolModules = map[string][]string{
	"list_software_packages":     {modules.Software},
	"list_deployments":           {modules.Software},
	"get_deployment":             {modules.Software},
	"deploy_software":            {modules.Software},
	"list_updates":               {modules.WindowsUpdate, modules.LinuxUpdates},
	"get_device_patches":         {modules.WindowsUpdate, modules.LinuxUpdates},
	"list_patch_runs":            {modules.WindowsUpdate, modules.LinuxUpdates},
	"set_update_decision":        {modules.WindowsUpdate, modules.LinuxUpdates},
	"install_updates":            {modules.WindowsUpdate, modules.LinuxUpdates},
	"list_vulnerabilities":       {modules.Security},
	"get_vulnerability":          {modules.Security},
	"get_device_vulnerabilities": {modules.Security},
	"list_security_status":       {modules.Security},
	"get_device_security":        {modules.Security},
	"get_device_asset":           {modules.Assets},
	"list_assets":                {modules.Assets},
	"list_licenses":              {modules.Assets},
	"list_power_actions":         {modules.Power},
	"wake_device":                {modules.Power},
	"restart_device":             {modules.Power},
	"list_processes":             {modules.Manage},
	"list_services":              {modules.Manage},
	"read_event_log":             {modules.Manage},
	"service_action":             {modules.Manage},
	"kill_process":               {modules.Manage},
}

// mcpToolOn reports whether a tool's module is on.
func (s *Server) mcpToolOn(name string) bool {
	mods, ok := mcpToolModules[name]
	return !ok || s.mods.AnyOn(mods...)
}

type moduleView struct {
	Key     string `json:"key"`
	Enabled bool   `json:"enabled"`
}

type modulesResponse struct {
	Modules []moduleView `json:"modules"`
	// Enabled lists every key that is on, planned modules included, so the
	// web interface can ask about modules that are not on the page yet.
	Enabled []string `json:"enabled"`
}

func (s *Server) modulesView() modulesResponse {
	av := modules.Available()
	out := modulesResponse{Modules: make([]moduleView, 0, len(av)), Enabled: s.mods.Enabled()}
	for _, d := range av {
		out.Modules = append(out.Modules, moduleView{Key: d.Key, Enabled: s.mods.On(d.Key)})
	}
	return out
}

func (s *Server) moduleRoutes(mux *http.ServeMux) {
	// Every signed-in user needs the list to build the menu.
	mux.Handle("GET /api/v1/modules", s.authed("", 0, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.modulesView())
	}))
	mux.Handle("PUT /api/v1/modules", s.authed(auth.PermSettingsManage, 0, s.handlePutModules))
}

// handlePutModules switches modules on or off: {"modules": {"remote": false}}.
// Modules that are not named keep their state.
func (s *Server) handlePutModules(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Modules map[string]bool `json:"modules"`
	}
	if !decode(w, r, &req) {
		return
	}
	if len(req.Modules) == 0 {
		apiError(w, http.StatusBadRequest, "no_modules")
		return
	}
	next := map[string]bool{}
	for _, d := range modules.Available() {
		next[d.Key] = s.mods.On(d.Key)
	}
	changed := map[string]any{}
	for k, on := range req.Modules {
		if !modules.Known(k) {
			apiError(w, http.StatusBadRequest, "unknown_module")
			return
		}
		if s.mods.On(k) != on {
			changed[k] = on
		}
		next[k] = on
	}
	// Only values that differ from a module's default are stored: false for
	// normal modules, true for default-off ones.
	stored := modules.Overrides(func(k string) bool { return next[k] })
	if err := s.st.PutSetting(r.Context(), keyModules, stored); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.mods.Set(stored)
	if len(changed) > 0 {
		s.audit(r, "settings.modules", "modules", true, changed)
		go s.modulesChanged(context.WithoutCancel(r.Context()), changed)
	}
	writeJSON(w, http.StatusOK, s.modulesView())
}

// modulesChanged brings online agents in line right away instead of on the
// next scheduler tick: they get the module list, and a switched-off patch
// module hands Windows Update back to Windows.
func (s *Server) modulesChanged(ctx context.Context, changed map[string]any) {
	if on, ok := changed[modules.Remote].(bool); ok && !on {
		s.endAllRemoteSessions(ctx)
	}
	if on, ok := changed[modules.WindowsServer].(bool); ok && on {
		defer s.winServerModuleOn(ctx)
	}
	defaults := s.loadScanSettings(ctx)
	devs, err := s.st.PatchDevices(ctx, s.hub.onlineIDs())
	if err != nil {
		return
	}
	for _, d := range devs {
		s.pushAgentConfig(d.ID, defaults.effective(d.InventoryMinutes, d.PatchScanMinutes))
	}
	s.pushAllPatchConfigs(ctx)
}
