package appliance

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseDpkgStatus(t *testing.T) {
	f, err := os.Open("testdata/dpkg-status")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pkgs, err := ParseDpkgStatus(f)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Package{}
	for _, p := range pkgs {
		got[p.Package] = p
	}
	if len(pkgs) != 5 {
		t.Fatalf("packages: %+v", pkgs)
	}
	if _, ok := got["oldpkg"]; ok {
		t.Error("deinstalled package listed")
	}
	want := map[string][2]string{
		"openssl":    {"openssl", "3.5.1-1"},
		"libssl3t64": {"openssl", "3.5.1-1"},
		"libc6":      {"glibc", "2.41-12"},
		"zlib1g":     {"zlib", "1:1.3.dfsg+really1.3.1-1"},
		"curl":       {"curl", "8.14.1-2"},
	}
	for name, w := range want {
		p := got[name]
		if p.Source != w[0] || p.SourceVersion != w[1] {
			t.Errorf("%s: source %q %q, want %v", name, p.Source, p.SourceVersion, w)
		}
	}
	if got["zlib1g"].Version != "1:1.3.dfsg+really1.3.1-1+b1" || got["curl"].Arch != "amd64" {
		t.Errorf("fields: %+v", got)
	}
	if s := SourcePackages(pkgs); strings.Join(s, ",") != "curl,glibc,openssl,zlib" {
		t.Errorf("source packages: %v", s)
	}
}

func TestParseOSRelease(t *testing.T) {
	f, err := os.Open("testdata/os-release")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	o, err := ParseOSRelease(f)
	if err != nil {
		t.Fatal(err)
	}
	if o.ID != "debian" || o.PrettyName != "Debian GNU/Linux 13 (trixie)" || o.Release() != "trixie" {
		t.Errorf("os-release: %+v", o)
	}
	u, _ := ParseOSRelease(strings.NewReader("ID=ubuntu\nVERSION_CODENAME=noble\n"))
	if u.Release() != "" {
		t.Errorf("ubuntu release: %q", u.Release())
	}
	d, _ := ParseOSRelease(strings.NewReader("ID=debian\nPRETTY_NAME='Debian GNU/Linux 12 (bookworm)'\n"))
	if d.Release() != "bookworm" {
		t.Errorf("release from pretty name: %q", d.Release())
	}
}

func TestMatchCVEs(t *testing.T) {
	installed := []Package{
		{Package: "openssl", Version: "3.5.1-1", Source: "openssl", SourceVersion: "3.5.1-1"},
		{Package: "libssl3t64", Version: "3.5.1-1", Source: "openssl", SourceVersion: "3.5.1-1"},
		{Package: "libc6", Version: "2.41-12", Source: "glibc", SourceVersion: "2.41-12"},
		{Package: "libcurl4t64", Version: "8.14.1-2", Source: "curl", SourceVersion: "8.14.1-2"},
	}
	adv := []Advisory{
		{Package: "openssl", CVE: "CVE-2025-0001", Status: "resolved", FixedVersion: "3.5.1-1+deb13u1", Urgency: "high"},
		{Package: "openssl", CVE: "CVE-2025-0002", Status: "resolved", FixedVersion: "3.5.1-1+deb13u2"}, // fix not offered yet
		{Package: "openssl", CVE: "CVE-2024-0003", Status: "resolved", FixedVersion: "3.0.0-1"},         // already fixed
		{Package: "glibc", CVE: "CVE-2025-0004", Status: "open", Urgency: "low"},
		{Package: "curl", CVE: "CVE-2025-0005", Status: "resolved", FixedVersion: "8.14.1-2+deb13u1"},
		{Package: "nginx", CVE: "CVE-2025-0006", Status: "resolved", FixedVersion: "9"},                 // not installed
		{Package: "openssl", CVE: "CVE-2025-0001", Status: "resolved", FixedVersion: "3.5.1-1+deb13u1"}, // duplicate
	}
	up := []Upgradable{
		{Package: "libssl3t64", Installed: "3.5.1-1", Candidate: "3.5.1-1+deb13u1", Security: true},
		{Package: "libcurl4t64", Installed: "8.14.1-2", Candidate: "8.14.1-2+deb13u1+b1"},
	}
	got := MatchCVEs(installed, adv, up)
	by := map[string]CVE{}
	for _, c := range got {
		by[c.CVE] = c
	}
	if len(got) != 4 {
		t.Fatalf("matches: %+v", got)
	}
	if c := by["CVE-2025-0001"]; !c.FixAvailable || c.Package != "openssl" || c.SourcePackage != "openssl" || c.Installed != "3.5.1-1" || c.Severity != "high" {
		t.Errorf("0001: %+v", c)
	}
	if c := by["CVE-2025-0002"]; c.FixAvailable || c.FixedVersion != "3.5.1-1+deb13u2" {
		t.Errorf("0002: %+v", c)
	}
	if c := by["CVE-2025-0004"]; c.FixAvailable || c.FixedVersion != "" || c.Package != "libc6" || c.Severity != "low" {
		t.Errorf("0004: %+v", c)
	}
	if c := by["CVE-2025-0005"]; !c.FixAvailable || c.Package != "libcurl4t64" || c.Severity != "unknown" {
		t.Errorf("0005 (binNMU candidate): %+v", c)
	}
	got[0].KEV = false
	got[1].CVSS = 9.8
	got[2].KEV = true
	SortCVEs(got)
	if !got[0].KEV || got[1].CVSS != 9.8 {
		t.Errorf("sort: %+v", got)
	}
}

func TestRequestRun(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	r := Request{ID: NewID(now), Action: ActionUpgrade, Mode: ModeSecurity, RequestedBy: "admin", RequestedAt: now}
	if !ValidID(r.ID) {
		t.Fatalf("id %q", r.ID)
	}
	if err := RequestRun(dir, Request{ID: "x", Action: ActionUpgrade, Mode: "everything"}, Status{}, now); err == nil {
		t.Error("bad mode accepted")
	}
	if err := RequestRun(dir, Request{ID: "../x", Action: ActionCheck}, Status{}, now); err == nil {
		t.Error("bad id accepted")
	}
	busy := Status{State: StateUpgrading, UpdatedAt: now.Add(-time.Minute)}
	if err := RequestRun(dir, r, busy, now); !errors.Is(err, ErrBusy) {
		t.Errorf("running: %v", err)
	}
	stale := Status{State: StateUpgrading, UpdatedAt: now.Add(-2 * time.Hour)}
	if err := RequestRun(dir, r, stale, now); err != nil {
		t.Fatal(err)
	}
	if !Pending(dir) {
		t.Error("not pending")
	}
	fi, _ := os.Stat(filepath.Join(dir, "request.json"))
	if fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", fi.Mode())
	}
	var back Request
	raw, _ := os.ReadFile(filepath.Join(dir, "request.json"))
	if err := json.Unmarshal(raw, &back); err != nil || back.Mode != ModeSecurity || back.Action != ActionUpgrade {
		t.Errorf("request: %s %v", raw, err)
	}
	if err := RequestRun(dir, Request{ID: "b", Action: ActionCheck}, Status{}, now); !errors.Is(err, ErrBusy) {
		t.Errorf("pending: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("leftover temp files: %v", entries)
	}
}

func TestReadFiles(t *testing.T) {
	dir := t.TempDir()
	if st, err := ReadState(dir); st != nil || err != nil {
		t.Errorf("missing state: %v %v", st, err)
	}
	if h, err := ReadHistory(dir); len(h) != 0 || h == nil || err != nil {
		t.Errorf("missing history: %v %v", h, err)
	}
	os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"release":"trixie","container":true,
		"upgradable":[{"package":"openssl","installed":"1","candidate":"2","origin":"Debian-Security:13/stable-security","security":true}]}`), 0o644)
	st, err := ReadState(dir)
	if err != nil || st.Release != "trixie" || !st.Container || len(st.Upgradable) != 1 || !st.Upgradable[0].Security || st.RebootPackages == nil {
		t.Errorf("state: %+v %v", st, err)
	}
	now := time.Now()
	s := Status{ID: "a", State: StateRebooting, UpdatedAt: now.Add(-5 * time.Minute)}
	if !s.RunningAt(now) || s.Settle(now.Add(-time.Minute)).State != StateCompleted || s.Settle(now.Add(-time.Hour)).State != StateRebooting {
		t.Errorf("rebooting status")
	}
	if LogPath(dir, "../../etc/passwd") != "" || LogPath(dir, "abc-1") != filepath.Join(dir, "logs", "abc-1.log") {
		t.Error("log path")
	}
}

func TestDueAutoRun(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 26, h, m, 0, 0, loc) }
	on := Settings{AutoSecurity: true, AutoTime: "03:30"}
	yesterday := at(3, 31).AddDate(0, 0, -1)
	today := at(3, 31)
	cases := []struct {
		name    string
		now     time.Time
		s       Settings
		last    *time.Time
		running bool
		want    bool
	}{
		{"off", at(3, 30), Settings{AutoTime: "03:30"}, nil, false, false},
		{"before", at(3, 29), on, nil, false, false},
		{"at time, never ran", at(3, 30), on, nil, false, true},
		{"at time, ran yesterday", at(3, 45), on, &yesterday, false, true},
		{"already ran today", at(3, 45), on, &today, false, false},
		{"running", at(3, 30), on, nil, true, false},
		{"window passed", at(4, 30), on, nil, false, false},
		{"bad time uses default", at(3, 30), Settings{AutoSecurity: true, AutoTime: "25:00"}, nil, false, true},
	}
	for _, c := range cases {
		if got := DueAutoRun(c.now, c.s, c.last, c.running); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
