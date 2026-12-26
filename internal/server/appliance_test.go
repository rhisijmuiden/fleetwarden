package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/appliance"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func TestApplianceDueAutoRun(t *testing.T) {
	now := time.Date(2026, 12, 26, 3, 31, 0, 0, time.Local)
	set := appliance.Settings{AutoSecurity: true, AutoTime: "03:30"}
	if !dueAutoRun(now, set, nil, false) {
		t.Error("not due at 03:31")
	}
	if dueAutoRun(now, set, &now, false) || dueAutoRun(now, set, nil, true) || dueAutoRun(now.Add(-2*time.Minute), set, nil, false) {
		t.Error("due when it should not be")
	}
}

// applianceEnv points the server at the testdata of internal/appliance and
// a fake helper.
func applianceEnv(t *testing.T) *env {
	e := newEnv(t)
	helper := filepath.Join(t.TempDir(), "fleetwarden-os-update")
	os.WriteFile(helper, []byte("#!/bin/sh\n"), 0o755)
	e.srv.cfg.OSUpdateHelper = helper
	e.srv.cfg.OSUpdateStatusDir = t.TempDir()
	e.srv.cfg.OSReleasePath = "../appliance/testdata/os-release"
	e.srv.cfg.DpkgStatusPath = "../appliance/testdata/dpkg-status"
	return e
}

func writeApplianceFile(t *testing.T, e *env, name string, v any) {
	t.Helper()
	raw, _ := json.Marshal(v)
	if err := os.WriteFile(filepath.Join(e.srv.cfg.OSUpdateStatusDir, name), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestApplianceAPI(t *testing.T) {
	e := applianceEnv(t)
	ctx := context.Background()
	admin, _ := e.signedInAdmin()

	// Tracker data for the installed openssl and glibc, CVSS from the NVD.
	if err := e.st.SaveDebian(ctx, []store.VulnDebian{
		{Release: "trixie", Package: "openssl", CVE: "CVE-2025-0001", Status: "resolved", FixedVersion: "3.5.1-1+deb13u1", Urgency: "high"},
		{Release: "trixie", Package: "glibc", CVE: "CVE-2025-0002", Status: "open", Urgency: "low"},
		{Release: "trixie", Package: "openssl", CVE: "CVE-2020-0003", Status: "resolved", FixedVersion: "1.1.1-1"},
		{Release: "bookworm", Package: "curl", CVE: "CVE-2025-0004", Status: "open"},
	}, map[string]string{"CVE-2025-0002": "glibc problem"}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SaveNVD(ctx, []store.VulnCVE{{ID: "CVE-2025-0001", Summary: "openssl problem", Score: 9.8, Severity: "critical"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetVulnSourceOK(ctx, vulnSourceDebian, 3, nil); err != nil {
		t.Fatal(err)
	}
	writeApplianceFile(t, e, "state.json", appliance.State{CheckedAt: time.Now(), Release: "trixie", Virtualization: "kvm",
		Upgradable: []appliance.Upgradable{
			{Package: "libssl3t64", Installed: "3.5.1-1", Candidate: "3.5.1-1+deb13u1", Origin: "Debian-Security:13/stable-security", Security: true},
			{Package: "curl", Installed: "8.14.1-2", Candidate: "8.14.1-3", Origin: "Debian:13.2/stable"},
		}})

	var v applianceView
	if code := admin.do("GET", "/api/v1/appliance", nil, &v); code != 200 {
		t.Fatalf("view: %d", code)
	}
	if !v.Supported || v.OS.Release != "trixie" || v.OS.Virtualization != "kvm" || v.Packages != 5 || v.CVESourceSyncedAt == nil {
		t.Errorf("view: %+v", v)
	}
	want := applianceSummary{Upgradable: 2, Security: 1, CVEs: 2, CVEsFixable: 1, Critical: 1}
	if v.Summary != want {
		t.Errorf("summary: %+v, want %+v", v.Summary, want)
	}

	var cves struct {
		Items []appliance.CVE `json:"items"`
		Total int             `json:"total"`
	}
	if code := admin.do("GET", "/api/v1/appliance/cves", nil, &cves); code != 200 || cves.Total != 2 || cves.Items[0].CVE != "CVE-2025-0001" {
		t.Fatalf("cves: %d %+v", code, cves)
	}
	if c := cves.Items[0]; !c.FixAvailable || c.CVSS != 9.8 || c.Severity != "critical" || c.Summary != "openssl problem" || c.Package != "openssl" {
		t.Errorf("cve: %+v", c)
	}
	if c := cves.Items[1]; c.FixAvailable || c.Severity != "low" || c.Summary != "glibc problem" {
		t.Errorf("open cve: %+v", c)
	}
	admin.do("GET", "/api/v1/appliance/cves?fixable=1", nil, &cves)
	if cves.Total != 1 {
		t.Errorf("fixable: %+v", cves)
	}
	admin.do("GET", "/api/v1/appliance/cves?q=GLIBC", nil, &cves)
	if cves.Total != 1 || cves.Items[0].SourcePackage != "glibc" {
		t.Errorf("search: %+v", cves)
	}

	// Upgrade: the mode is validated, then the request file is written.
	var apiE apiErr
	if code := admin.do("POST", "/api/v1/appliance/upgrade", map[string]string{"mode": "everything"}, &apiE); code != 400 || apiE.Error != "invalid_mode" {
		t.Errorf("bad mode: %d %+v", code, apiE)
	}
	if code := admin.do("POST", "/api/v1/appliance/upgrade", map[string]string{"mode": "security"}, &v); code != 202 || !v.Pending {
		t.Fatalf("upgrade: %d %+v", code, v)
	}
	reqPath := filepath.Join(e.srv.cfg.OSUpdateRequestDir(), "request.json")
	var req appliance.Request
	raw, _ := os.ReadFile(reqPath)
	if err := json.Unmarshal(raw, &req); err != nil || req.Action != "upgrade" || req.Mode != "security" || req.RequestedBy != "admin" || !appliance.ValidID(req.ID) {
		t.Errorf("request: %s %v", raw, err)
	}
	if code := admin.do("POST", "/api/v1/appliance/check", nil, &apiE); code != 409 || apiE.Error != "appliance_busy" {
		t.Errorf("pending: %d %+v", code, apiE)
	}
	// The helper took the request and is busy.
	os.Remove(reqPath)
	writeApplianceFile(t, e, "status.json", appliance.Status{ID: req.ID, Action: "upgrade", Mode: "security", State: "upgrading", UpdatedAt: time.Now()})
	if code := admin.do("POST", "/api/v1/appliance/reboot", nil, &apiE); code != 409 || apiE.Error != "appliance_busy" {
		t.Errorf("running: %d %+v", code, apiE)
	}

	// The run fails: audited once, administrators get a mail.
	writeApplianceFile(t, e, "status.json", appliance.Status{ID: req.ID, Action: "upgrade", Mode: "security", State: "failed",
		Message: "E: Unable to locate package", UpdatedAt: time.Now()})
	admins, _ := e.st.ListUsers(ctx)
	e.st.UpdateProfile(ctx, admins[0].ID, "Admin", "admin@example.com", "administrator", false)
	e.srv.applianceTick(ctx)
	e.srv.applianceTick(ctx)
	var mails []store.Mail
	admin.do("GET", "/api/v1/mail/log", nil, &mails)
	if len(mails) != 1 || mails[0].Kind != "appliance_failed" {
		t.Errorf("mails: %+v", mails)
	}
	var audit []store.AuditEntry
	admin.do("GET", "/api/v1/audit", nil, &audit)
	results := 0
	for _, a := range audit {
		if a.Action == "appliance.result" {
			results++
		}
	}
	if results != 1 {
		t.Errorf("appliance.result audited %d times", results)
	}

	// Reboot is refused in a container.
	writeApplianceFile(t, e, "state.json", appliance.State{Release: "trixie", Virtualization: "lxc", Container: true})
	if code := admin.do("POST", "/api/v1/appliance/reboot", nil, &apiE); code != 409 || apiE.Error != "container" {
		t.Errorf("container reboot: %d %+v", code, apiE)
	}

	// Settings.
	if code := admin.do("PUT", "/api/v1/appliance/settings", map[string]any{"autoSecurity": true, "autoTime": "3:30"}, &apiE); code != 400 || apiE.Error != "invalid_time" {
		t.Errorf("bad time: %d %+v", code, apiE)
	}
	if code := admin.do("PUT", "/api/v1/appliance/settings", map[string]any{"autoSecurity": true, "autoTime": "04:15", "autoReboot": true}, &v); code != 200 ||
		!v.Settings.AutoSecurity || v.Settings.AutoTime != "04:15" || !v.Settings.AutoReboot {
		t.Errorf("settings: %d %+v", code, v.Settings)
	}

	// Logs: only valid ids, served as plain text.
	os.MkdirAll(filepath.Join(e.srv.cfg.OSUpdateStatusDir, "logs"), 0o755)
	os.WriteFile(filepath.Join(e.srv.cfg.OSUpdateStatusDir, "logs", req.ID+".log"), []byte("<script>apt</script>\n"), 0o644)
	res, body := admin.raw("GET", "/api/v1/appliance/logs/"+req.ID, nil)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/plain; charset=utf-8" || res.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(string(body), "apt") {
		t.Errorf("log: %d %v %q", res.StatusCode, res.Header, body)
	}
	for _, id := range []string{"..%2f..%2fstate.json", "a.b", "missing"} {
		if res, _ := admin.raw("GET", "/api/v1/appliance/logs/"+id, nil); res.StatusCode == 200 {
			t.Errorf("log %s: %d", id, res.StatusCode)
		}
	}

	// Not Debian: shown, but nothing can be requested.
	ubuntu := filepath.Join(t.TempDir(), "os-release")
	os.WriteFile(ubuntu, []byte("ID=ubuntu\nPRETTY_NAME=\"Ubuntu 24.04\"\n"), 0o644)
	e.srv.cfg.OSReleasePath = ubuntu
	writeApplianceFile(t, e, "status.json", appliance.Status{})
	admin.do("GET", "/api/v1/appliance", nil, &v)
	if v.Supported || v.UnsupportedReason != "not_debian" || v.Summary.CVEs != 0 {
		t.Errorf("ubuntu: %+v", v)
	}
	if code := admin.do("POST", "/api/v1/appliance/check", nil, &apiE); code != 409 || apiE.Error != "not_supported" {
		t.Errorf("unsupported check: %d %+v", code, apiE)
	}
	e.srv.cfg.OSReleasePath = "../appliance/testdata/os-release"
	e.srv.cfg.OSUpdateHelper = filepath.Join(t.TempDir(), "missing")
	admin.do("GET", "/api/v1/appliance", nil, &v)
	if v.Supported || v.UnsupportedReason != "helper_missing" {
		t.Errorf("helper missing: %+v", v)
	}
}

func TestAppliancePermission(t *testing.T) {
	e := applianceEnv(t)
	admin, _ := e.signedInAdmin()
	var created userWithPassword
	if code := admin.do("POST", "/api/v1/users", createUserReq{Username: "tech", Role: "technician"}, &created); code != 201 {
		t.Fatalf("create technician: %d", code)
	}
	tech := e.client()
	tech.login("tech", created.OneTimePassword)
	if code := tech.do("POST", "/api/v1/me/password", map[string]string{"current": created.OneTimePassword, "new": "another-secret-pass"}, nil); code != 200 {
		t.Fatalf("technician password change: %d", code)
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/appliance"}, {"GET", "/api/v1/appliance/cves"}, {"POST", "/api/v1/appliance/check"},
		{"POST", "/api/v1/appliance/upgrade"}, {"POST", "/api/v1/appliance/reboot"}, {"PUT", "/api/v1/appliance/settings"},
		{"GET", "/api/v1/appliance/logs/abc"},
	} {
		if code := tech.do(c.method, c.path, map[string]string{"mode": "all"}, nil); code != 403 {
			t.Errorf("technician %s %s: %d, want 403", c.method, c.path, code)
		}
	}
	if appliance.Pending(e.srv.cfg.OSUpdateRequestDir()) {
		t.Error("a technician wrote a request")
	}
}

func TestApplianceAutoRun(t *testing.T) {
	e := applianceEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 3, 31, 0, 0, time.Local)
	e.srv.now = func() time.Time { return now }
	a := applianceStored{Settings: appliance.Settings{AutoSecurity: true, AutoTime: "03:30", AutoReboot: true}}
	if err := e.st.PutSetting(ctx, keyAppliance, a); err != nil {
		t.Fatal(err)
	}
	e.srv.applianceTick(ctx)
	var req appliance.Request
	raw, _ := os.ReadFile(filepath.Join(e.srv.cfg.OSUpdateRequestDir(), "request.json"))
	if err := json.Unmarshal(raw, &req); err != nil || req.Action != "upgrade" || req.Mode != "security" || req.RequestedBy != "system" {
		t.Fatalf("automatic request: %s %v", raw, err)
	}
	got := e.srv.loadAppliance(ctx)
	if got.AutoRunID != req.ID || got.LastAutoRun == nil {
		t.Fatalf("stored: %+v", got)
	}
	// The helper finishes; a reboot is required, so the server asks for one.
	os.Remove(filepath.Join(e.srv.cfg.OSUpdateRequestDir(), "request.json"))
	writeApplianceFile(t, e, "state.json", appliance.State{Release: "trixie", RebootRequired: true})
	writeApplianceFile(t, e, "status.json", appliance.Status{ID: req.ID, Action: "upgrade", Mode: "security", State: "completed", UpdatedAt: now})
	now = now.Add(5 * time.Minute)
	e.srv.applianceTick(ctx)
	raw, _ = os.ReadFile(filepath.Join(e.srv.cfg.OSUpdateRequestDir(), "request.json"))
	if err := json.Unmarshal(raw, &req); err != nil || req.Action != "reboot" {
		t.Errorf("automatic reboot: %s %v", raw, err)
	}
}

// The cached CVE matches follow the dpkg database, the upgrade candidates
// and the vuln sources.
func TestApplianceCacheInvalidation(t *testing.T) {
	e := applianceEnv(t)
	ctx := context.Background()
	raw, err := os.ReadFile(e.srv.cfg.DpkgStatusPath)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.cfg.DpkgStatusPath = filepath.Join(t.TempDir(), "status")
	os.WriteFile(e.srv.cfg.DpkgStatusPath, raw, 0o644)
	if err := e.st.SaveDebian(ctx, []store.VulnDebian{
		{Release: "trixie", Package: "openssl", CVE: "CVE-2025-0001", Status: "resolved", FixedVersion: "3.5.1-1+deb13u1", Urgency: "high"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	e.st.SetVulnSourceOK(ctx, vulnSourceDebian, 1, nil)
	fixed := appliance.Upgradable{Package: "libssl3t64", Installed: "3.5.1-1", Candidate: "3.5.1-1+deb13u1", Security: true}
	writeApplianceFile(t, e, "state.json", appliance.State{Release: "trixie", Upgradable: []appliance.Upgradable{fixed}})
	view := func() applianceSummary {
		t.Helper()
		v, err := e.srv.applianceView(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v.Summary
	}
	if sm := view(); sm.CVEs != 1 || sm.CVEsFixable != 1 {
		t.Fatalf("start: %+v", sm)
	}
	// A new check no longer offers the fix.
	writeApplianceFile(t, e, "state.json", appliance.State{Release: "trixie", Upgradable: []appliance.Upgradable{}})
	if sm := view(); sm.CVEs != 1 || sm.CVEsFixable != 0 {
		t.Errorf("candidates changed: %+v", sm)
	}
	// The NVD rejects the CVE (seen after that source's sync).
	time.Sleep(time.Millisecond) // a later synced_at
	e.st.SaveNVD(ctx, []store.VulnCVE{{ID: "CVE-2025-0001", Rejected: true}})
	e.st.SetVulnSourceOK(ctx, vulnSourceNVD, 1, nil)
	if sm := view(); sm.CVEs != 0 {
		t.Errorf("rejected: %+v", sm)
	}
	// The tracker sync brings a CVE of curl.
	time.Sleep(time.Millisecond)
	e.st.SaveDebian(ctx, []store.VulnDebian{{Release: "trixie", Package: "curl", CVE: "CVE-2025-0005", Status: "open"}}, nil)
	e.st.SetVulnSourceOK(ctx, vulnSourceDebian, 1, nil)
	if sm := view(); sm.CVEs != 1 {
		t.Errorf("tracker sync: %+v", sm)
	}
	// curl is removed (dpkg rewrites its status file).
	var kept []string
	for _, block := range strings.Split(string(raw), "\n\n") {
		if !strings.HasPrefix(block, "Package: curl\n") {
			kept = append(kept, block)
		}
	}
	os.WriteFile(e.srv.cfg.DpkgStatusPath, []byte(strings.Join(kept, "\n\n")), 0o644)
	if v, _ := e.srv.applianceView(ctx); v.Summary.CVEs != 0 || v.Packages != 4 {
		t.Errorf("dpkg changed: %d packages, %+v", v.Packages, v.Summary)
	}
}
