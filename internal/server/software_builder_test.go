package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
	"github.com/rhisijmuiden/fleetwarden/internal/swtemplates"
)

func TestSoftwareBuilder(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	ctx := context.Background()
	create := func(body map[string]any) (store.SoftwarePackage, int) {
		var p store.SoftwarePackage
		code := admin.do("POST", "/api/v1/software/packages", body, &p)
		return p, code
	}

	// A script package with a detection rule, and a vendor-link package.
	runtime, code := create(map[string]any{"name": "VC Runtime", "source": "url", "downloadUrl": "https://vendor.example/vc_redist.x64.exe",
		"installerKind": "burn", "successCodes": []int{1638},
		"detectRules": []map[string]any{{"type": "registry", "key": `HKLM\SOFTWARE\Microsoft\VisualStudio\14.0\VC\Runtimes\x64`, "value": "Installed", "op": "eq", "data": "1"}}})
	if code != 201 || !runtime.AnyHash || runtime.Platform != "windows" {
		t.Fatalf("url package: %d %+v", code, runtime)
	}
	old, _ := create(map[string]any{"name": "Tool 1", "source": "url", "downloadUrl": "https://vendor.example/tool1.msi", "installerKind": "msi",
		"detectName": "Tool", "uninstallArgs": "/quiet"})
	fonts, code := create(map[string]any{"name": "Company fonts", "source": "script", "script": "Copy-Item .\\fonts\\* $env:WINDIR\\Fonts\r\nexit 0",
		"detectRules": []map[string]any{{"type": "file", "path": `%WINDIR%\Fonts\corp.ttf`}}})
	if code != 201 || fonts.InstallerKind != "script" || !strings.Contains(fonts.Script, "\n") {
		t.Fatalf("script package: %d %+v", code, fonts)
	}

	// The package that ties it together.
	tool, code := create(map[string]any{"name": "Tool 2", "source": "url", "downloadUrl": "https://vendor.example/tool2.zip", "installerKind": "zip",
		"installCommand": `setup\install.cmd /silent`, "preScript": "Stop-Process -Name tool -ErrorAction SilentlyContinue", "postScript": "exit 0",
		"rebootCodes": []int{3011}, "requirements": map[string]any{"arch": []string{"amd64", "amd64"}, "minOsBuild": 19045, "minFreeMb": 500},
		"detectRules":  []map[string]any{{"type": "program", "name": "Tool", "op": "ge", "version": "2.0"}, {"type": "file", "path": `%ProgramFiles%\Tool\tool.exe`, "op": "ge", "version": "2.0"}},
		"dependencies": []int64{runtime.ID, fonts.ID}, "supersedes": []map[string]any{{"packageId": old.ID, "uninstall": true}}, "category": "utility"})
	if code != 201 || !slices.Equal(tool.Requirements.Arch, []string{"amd64"}) || len(tool.Dependencies) != 2 {
		t.Fatalf("builder package: %d %+v", code, tool)
	}

	bad := []map[string]any{
		{"name": "x1", "source": "url", "downloadUrl": "http://vendor.example/a.msi", "installerKind": "msi"},
		{"name": "x2", "source": "url", "downloadUrl": "https://vendor.example/a.zip", "installerKind": "zip"},
		{"name": "x3", "source": "script", "script": " ", "detectName": "x"},
		{"name": "x4", "source": "script", "script": "exit 0"},
		{"name": "x5", "source": "script", "script": "exit 0", "detectRules": []map[string]any{{"type": "registry", "key": `HKCU\Software\x`}}},
		{"name": "x6", "source": "script", "script": "exit 0", "detectRules": []map[string]any{{"type": "script", "script": "exit 0", "op": "ge"}}},
		{"name": "x7", "source": "script", "script": "exit 0", "detectName": "x", "requirements": map[string]any{"arch": []string{"sparc"}}},
		{"name": "x8", "source": "script", "script": "exit 0", "detectName": "x", "dependencies": []int64{999999}},
		{"name": "x9", "source": "apt", "aptPackage": "htop", "preScript": "echo"},
		{"name": "x10", "source": "script", "script": "exit 0", "detectName": "x", "successCodes": []int{0}},
		{"name": "x11", "source": "script", "script": "exit 0", "detectName": "x", "dependencies": []int64{runtime.ID}, "supersedes": []map[string]any{{"packageId": runtime.ID}}},
	}
	for i, b := range bad {
		if _, code := create(b); code != 400 {
			t.Errorf("bad package %d accepted: %d", i, code)
		}
	}
	// No cycles: the runtime may not depend on the tool that depends on it.
	runtime.Dependencies = []int64{tool.ID}
	var resp apiErr
	if code := admin.do("PUT", fmt.Sprintf("/api/v1/software/packages/%d", runtime.ID), runtime, &resp); code != 400 || resp.Error != "dependency_cycle" {
		t.Errorf("cycle: %d %+v", code, resp)
	}
	// Used packages cannot be deleted.
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/software/packages/%d", runtime.ID), nil, &resp); code != 409 || resp.Error != "package_in_use" || !strings.Contains(resp.Detail, "Tool 2") {
		t.Errorf("delete in use: %d %+v", code, resp)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/software/packages/%d", old.ID), nil, &resp); code != 409 {
		t.Errorf("delete replaced package: %d", code)
	}

	// The job the agent gets.
	job, err := e.srv.buildSoftwareJob(ctx, store.DueJob{JobID: 1, Arch: "amd64", Deployment: store.Deployment{Action: agentproto.ActionInstall, Name: "Tool 2"}, Package: &tool})
	if err != nil {
		t.Fatal(err)
	}
	if job.Installer.Kind != "zip" || job.Installer.Command != `setup\install.cmd /silent` || !job.Installer.AnyHash || !slices.Equal(job.Installer.RebootCodes, []int{3011}) ||
		job.PreScript == "" || job.Requirements == nil || job.Requirements.MinFreeMB != 500 || job.Detect == nil || len(job.Detect.Rules) != 2 {
		t.Errorf("job: %+v installer %+v", job, job.Installer)
	}
	if len(job.Dependencies) != 2 || job.Dependencies[0].Name != "VC Runtime" || !slices.Equal(job.Dependencies[0].Installer.SuccessCodes, []int{1638}) ||
		job.Dependencies[1].Installer.Kind != "script" || job.Dependencies[1].Detect == nil {
		t.Errorf("dependencies: %+v", job.Dependencies)
	}
	if len(job.Replaces) != 1 || job.Replaces[0].Name != "Tool" || !job.Replaces[0].Prefix || job.Replaces[0].Args != "/quiet" {
		t.Errorf("replaces: %+v", job.Replaces)
	}
	raw, _ := json.Marshal(job)
	var back agentproto.SoftwareJob
	_ = json.Unmarshal(raw, &back)
	if len(back.Dependencies) != 2 || back.Requirements.MinOSBuild != 19045 {
		t.Errorf("round trip: %s", raw)
	}

	// Templates: list, fill in, save own, export and import.
	var tv templatesView
	if code := admin.do("GET", "/api/v1/software/templates", nil, &tv); code != 200 || len(tv.Templates) < 15 {
		t.Fatalf("templates: %d %d", code, len(tv.Templates))
	}
	var fp store.SoftwarePackage
	if code := admin.do("POST", "/api/v1/software/templates/firefox-esr/package", map[string]any{"values": map[string]string{"language": ".nl", "noMaintenanceService": "false"}}, &fp); code != 200 ||
		fp.WingetID != "Mozilla.Firefox.ESR.nl" || !strings.Contains(fp.InstallArgs, "/DesktopShortcut=false") || strings.Contains(fp.InstallArgs, "MaintenanceService") || fp.TemplateKey != "firefox-esr" {
		t.Errorf("firefox package: %d %+v", code, fp)
	}
	if code := admin.do("POST", "/api/v1/software/templates/firefox-esr/package", map[string]any{"values": map[string]string{"language": "../x"}}, &resp); code != 400 || resp.Error != "invalid_option" {
		t.Errorf("bad option: %d %+v", code, resp)
	}
	if code := admin.do("POST", "/api/v1/software/templates/zoom/package", map[string]any{"values": map[string]string{"sso": "corp.zoom.us"}}, &fp); code != 200 || !strings.Contains(fp.InstallArgs, "zSSOHost=corp.zoom.us") {
		t.Errorf("zoom package: %d %+v", code, fp)
	}
	if code := admin.do("POST", "/api/v1/software/templates/zoom/package", map[string]any{"values": map[string]string{"sso": "a\" /evil"}}, nil); code != 400 {
		t.Errorf("zoom quote: %d", code)
	}
	own := swtemplates.FromPackage("tool", tool)
	var saved swtemplates.Template
	if code := admin.do("POST", "/api/v1/software/templates", own, &saved); code != 200 || saved.Key != "tool" || saved.Builtin {
		t.Fatalf("save template: %d %+v", code, saved)
	}
	copyOf, _ := swtemplates.BuiltinByKey("7zip")
	if code := admin.do("POST", "/api/v1/software/templates", copyOf, &saved); code != 200 || saved.Key != "7zip-own" {
		t.Errorf("copy of built-in: %d %+v", code, saved)
	}
	if code := admin.do("DELETE", "/api/v1/software/templates/7zip", nil, nil); code != 400 {
		t.Errorf("delete built-in: %d", code)
	}
	var ex swtemplates.Export
	if code := admin.do("GET", "/api/v1/software/templates/export", nil, &ex); code != 200 || ex.Format != swtemplates.ExportFormat || len(ex.Templates) != 2 {
		t.Fatalf("export: %d %+v", code, ex)
	}
	admin.do("DELETE", "/api/v1/software/templates/tool", nil, nil)
	ex.Templates = append(ex.Templates, swtemplates.Template{Key: "Bad Key", Name: "x", Source: "winget"})
	var ir templateImportResult
	if code := admin.do("POST", "/api/v1/software/templates/import", ex, &ir); code != 200 || len(ir.Imported) != 2 || len(ir.Failed) != 1 {
		t.Errorf("import: %d %+v", code, ir)
	}
	if code := admin.do("GET", "/api/v1/software/templates", nil, &tv); code != 200 || !slices.ContainsFunc(tv.Templates, func(t swtemplates.Template) bool { return t.Key == "tool" && !t.Builtin }) {
		t.Errorf("own template missing after import")
	}

	// Devices with a replaced program.
	var devs []store.InstalledDevice
	if code := admin.do("GET", fmt.Sprintf("/api/v1/software/packages/%d/superseded-devices", tool.ID), nil, &devs); code != 200 || devs == nil {
		t.Errorf("superseded devices: %d %v", code, devs)
	}
}

// TestBuiltinTemplates fills in every built-in template with its defaults.
func TestBuiltinTemplates(t *testing.T) {
	for _, tp := range swtemplates.Builtin() {
		p, err := tp.Package(nil)
		if err != nil {
			t.Errorf("%s: %v", tp.Key, err)
			continue
		}
		if p.Name == "" || p.TemplateKey != tp.Key || (p.Source == store.SourceWinget && p.WingetID == "") || (p.DetectName == "" && len(p.DetectRules) == 0 && p.Office == nil) {
			t.Errorf("%s: %+v", tp.Key, p)
		}
		if strings.Contains(p.InstallArgs+p.WingetID+p.DownloadURL, "{") {
			t.Errorf("%s: placeholder left: %+v", tp.Key, p)
		}
		if code := validRules(p.DetectRules); code != "" {
			t.Errorf("%s: rules %s", tp.Key, code)
		}
		if tp.Description["en"] == "" || tp.Description["nl"] == "" {
			t.Errorf("%s: description", tp.Key)
		}
	}
}
