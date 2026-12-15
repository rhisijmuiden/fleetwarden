package server

import (
	"slices"
	"testing"

	"github.com/rhisijmuiden/fleetwarden/internal/modules"
)

func TestPathModules(t *testing.T) {
	cases := []struct {
		method, path string
		want         []string
	}{
		{"GET", "/api/v1/devices", nil},
		{"GET", "/api/v1/devices/abc", nil},
		{"GET", "/api/v1/devices/abc/software", nil},
		{"GET", "/api/v1/software/installed", nil},
		{"GET", "/api/v1/software/installed/devices", nil},
		{"GET", "/api/v1/software/packages", []string{modules.Software}},
		{"POST", "/api/v1/deployments/3/retry", []string{modules.Software}},
		{"GET", "/api/v1/devices/abc/software-jobs", []string{modules.Software}},
		{"GET", "/api/v1/patches/summary", []string{modules.WindowsUpdate, modules.LinuxUpdates}},
		{"POST", "/api/v1/devices/abc/patches/scan", []string{modules.WindowsUpdate, modules.LinuxUpdates}},
		{"POST", "/api/v1/devices/abc/remote", []string{modules.Remote}},
		{"GET", "/api/v1/remote/sessions/x/ws", []string{modules.Remote}},
		{"GET", "/agent/v1/remote/x/key", []string{modules.Remote}},
		{"GET", "/api/v1/devices/abc/chat", []string{modules.Remote}},
		{"GET", "/api/v1/vulnerabilities/cve/CVE-2024-1", []string{modules.Security}},
		{"GET", "/api/v1/security/keys", []string{modules.Security}},
		{"GET", "/api/v1/licenses", []string{modules.Assets}},
		{"POST", "/mcp", []string{modules.MCP}},
		{"GET", "/.well-known/oauth-protected-resource/mcp", []string{modules.MCP}},
		{"GET", "/api/v1/osdeploy/media", []string{modules.OSDeploy}},
		{"POST", "/osd/v1/hello", []string{modules.OSDeploy}},
		{"GET", "/osdx", nil},
		{"GET", "/api/v1/modules", nil},
		{"GET", "/api/v1/settings/mail", nil},
		{"GET", "/api/v1/softwarex", nil},
		{"GET", "/api/v1/intune/devices", []string{modules.Intune}},
		{"GET", "/api/v1/devices/abc/intune", []string{modules.Intune}},
	}
	for _, c := range cases {
		if got := pathModules(c.method, c.path); !slices.Equal(got, c.want) {
			t.Errorf("%s %s: %v, want %v", c.method, c.path, got, c.want)
		}
	}
	for name := range mcpToolModules {
		if !mcpToolNames()[name] {
			t.Errorf("unknown MCP tool %s", name)
		}
	}
}

func TestModulesAPI(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()

	var got modulesResponse
	if code := admin.do("GET", "/api/v1/modules", nil, &got); code != 200 || len(got.Modules) != len(modules.Available()) {
		t.Fatalf("list: %d %+v", code, got)
	}
	for _, m := range got.Modules {
		if m.Enabled == modules.IsDefaultOff(m.Key) {
			t.Errorf("%s: enabled=%v by default", m.Key, m.Enabled)
		}
	}
	if code := e.client().do("GET", "/api/v1/modules", nil, nil); code != 401 {
		t.Errorf("anonymous list: %d", code)
	}
	if code := e.client().do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"remote": false}}, nil); code != 401 && code != 403 {
		t.Errorf("anonymous change: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"bogus": false}}, nil); code != 400 {
		t.Errorf("unknown module: %d", code)
	}

	if code := admin.do("GET", "/api/v1/software/packages", nil, nil); code != 200 {
		t.Fatalf("software on: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"software": false, "remote": false}}, &got); code != 200 {
		t.Fatalf("switch off: %d", code)
	}
	var ae apiErr
	if code := admin.do("GET", "/api/v1/software/packages", nil, &ae); code != 404 || ae.Error != "module_disabled" {
		t.Errorf("software off: %d %+v", code, ae)
	}
	if code := admin.do("GET", "/api/v1/software/installed", nil, nil); code != 200 {
		t.Errorf("inventory must stay: %d", code)
	}
	if slices.Contains(got.Enabled, modules.Software) || !slices.Contains(got.Enabled, modules.Security) {
		t.Errorf("enabled: %v", got.Enabled)
	}

	// The state survives a restart, and other modules keep theirs.
	if code := admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"software": true}}, nil); code != 200 {
		t.Fatal("switch on")
	}
	e.srv.mods = &modules.State{}
	e.srv.loadModules(t.Context())
	if !e.srv.mods.On(modules.Software) || e.srv.mods.On(modules.Remote) {
		t.Errorf("reloaded: software=%v remote=%v", e.srv.mods.On(modules.Software), e.srv.mods.On(modules.Remote))
	}
	if e.srv.mcpToolOn("list_processes") != true || e.srv.mcpToolOn("deploy_software") != true {
		t.Error("tool of a module that is on is hidden")
	}
	admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"manage": false}}, nil)
	if e.srv.mcpToolOn("list_processes") || !e.srv.mcpToolOn("list_devices") {
		t.Error("MCP tools do not follow the modules")
	}

	// A default-off module can be switched on, survives a restart and can
	// be switched off again.
	var ae2 apiErr
	if code := admin.do("GET", "/api/v1/intune/settings", nil, &ae2); code != 404 || ae2.Error != "module_disabled" {
		t.Errorf("intune off by default: %d %+v", code, ae2)
	}
	if code := admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"intune": true}}, &got); code != 200 || !slices.Contains(got.Enabled, modules.Intune) {
		t.Fatalf("intune on: %d %v", code, got.Enabled)
	}
	e.srv.mods = &modules.State{}
	e.srv.loadModules(t.Context())
	if !e.srv.mods.On(modules.Intune) || e.srv.mods.On(modules.Manage) {
		t.Errorf("reloaded: intune=%v manage=%v", e.srv.mods.On(modules.Intune), e.srv.mods.On(modules.Manage))
	}
	if code := admin.do("GET", "/api/v1/intune/settings", nil, nil); code != 200 {
		t.Errorf("intune settings: %d", code)
	}
	admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"intune": false}}, nil)
	e.srv.mods = &modules.State{}
	e.srv.loadModules(t.Context())
	if e.srv.mods.On(modules.Intune) {
		t.Error("intune still on")
	}
}
