package agent

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// fakeBuilder is a software backend with the package builder extras.
type fakeBuilder struct {
	mu        sync.Mutex
	installed map[string]string // name -> version
	files     map[string]bool   // file rule paths that exist
	log       []string
	unmet     string
	failPost  bool
}

func (f *fakeBuilder) Find(_ context.Context, d agentproto.Detect) (bool, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.installed[d.Name]
	return ok, v, nil
}

func (f *fakeBuilder) Install(_ context.Context, in agentproto.Installer, file string) (RunResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := in.Args // the tests put the program name in Args
	f.log = append(f.log, "install "+name)
	f.installed[name] = "2.0"
	if in.Kind == agentproto.KindScript {
		raw, err := os.ReadFile(file)
		if err != nil || string(raw) != in.Script {
			f.log = append(f.log, "script file wrong")
		}
	}
	return RunResult{Ran: true}, nil
}

func (f *fakeBuilder) Uninstall(_ context.Context, u agentproto.Uninstall) (RunResult, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, "remove "+u.Name)
	_, ok := f.installed[u.Name]
	delete(f.installed, u.Name)
	return RunResult{}, ok, nil
}

func (f *fakeBuilder) CheckRule(_ context.Context, r agentproto.DetectRule) (bool, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Type {
	case agentproto.RuleProgram:
		v, ok := f.installed[r.Name]
		return compareFound(ok, v, r.Op, r.Version), v, nil
	case agentproto.RuleFile:
		return f.files[r.Path], "", nil
	}
	return false, "", nil
}

func (f *fakeBuilder) Unmet(agentproto.Requirements) string { return f.unmet }

func (f *fakeBuilder) RunScript(_ context.Context, script, dir, name string) (RunResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, name+" "+script)
	if name == "post" && f.failPost {
		return RunResult{Ran: true, ExitCode: 3}, nil
	}
	return RunResult{Ran: true}, nil
}

func runBuilderJob(t *testing.T, f *fakeBuilder, job agentproto.SoftwareJob, client *http.Client) agentproto.SoftwareStatus {
	t.Helper()
	if msg := checkSoftwareJob(job); msg != "" {
		t.Fatal(msg)
	}
	a := &Agent{StateDir: t.TempDir(), Software: f, Minute: time.Millisecond, HTTP: client}
	a.init()
	var last agentproto.SoftwareStatus
	a.patch.sendFn = func(typ string, v any) bool {
		if st, ok := v.(agentproto.SoftwareStatus); ok {
			last = st
		}
		return true
	}
	a.runSoftwareJob(context.Background(), job)
	return last
}

func TestSoftwareBuilderJob(t *testing.T) {
	body := []byte("installer")
	sum := sha256.Sum256(body)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	inst := func(name string) agentproto.Installer {
		return agentproto.Installer{Kind: agentproto.KindEXE, URL: srv.URL + "/setup.exe", SHA256: hex.EncodeToString(sum[:]), Args: name}
	}
	job := func() agentproto.SoftwareJob {
		return agentproto.SoftwareJob{JobID: 3, Action: agentproto.ActionInstall, Name: "App", TimeoutMinutes: 5,
			Installer:    ptr(inst("App")),
			Detect:       &agentproto.Detect{Rules: []agentproto.DetectRule{{Type: agentproto.RuleProgram, Name: "App", Op: agentproto.OpAtLeast, Version: "2.0"}}},
			PreScript:    "Stop-Service x",
			PostScript:   "Start-Service x",
			Requirements: &agentproto.Requirements{MinFreeMB: 100},
			Dependencies: []agentproto.SoftwarePart{
				{Name: "Runtime", Installer: inst("Runtime"), Detect: &agentproto.Detect{Name: "Runtime"}},
				{Name: "Present", Installer: inst("Present"), Detect: &agentproto.Detect{Name: "Present"}},
			},
			Replaces: []agentproto.Uninstall{{Name: "App Old"}},
		}
	}

	t.Run("full flow", func(t *testing.T) {
		f := &fakeBuilder{installed: map[string]string{"Present": "1.0", "App Old": "1.0", "App": "1.5"}}
		last := runBuilderJob(t, f, job(), srv.Client())
		if last.State != agentproto.SoftwareCompleted || last.Message != "" || last.Version != "2.0" {
			t.Fatalf("status %+v", last)
		}
		want := []string{"remove App Old", "install Runtime", "pre Stop-Service x", "install App", "post Start-Service x"}
		if !slices.Equal(f.log, want) {
			t.Fatalf("log %q, want %q", f.log, want)
		}
	})
	t.Run("already installed", func(t *testing.T) {
		f := &fakeBuilder{installed: map[string]string{"App": "2.1"}}
		if last := runBuilderJob(t, f, job(), srv.Client()); last.State != agentproto.SoftwareSkipped || len(f.log) != 0 {
			t.Fatalf("status %+v log %q", last, f.log)
		}
	})
	t.Run("requirements", func(t *testing.T) {
		f := &fakeBuilder{installed: map[string]string{}, unmet: "only 5 MB free"}
		last := runBuilderJob(t, f, job(), srv.Client())
		if last.State != agentproto.SoftwareSkipped || !strings.Contains(last.Message, "not applicable: only 5 MB free") || len(f.log) != 0 {
			t.Fatalf("status %+v log %q", last, f.log)
		}
	})
	t.Run("post script fails", func(t *testing.T) {
		f := &fakeBuilder{installed: map[string]string{"Runtime": "1", "Present": "1"}, failPost: true}
		last := runBuilderJob(t, f, job(), srv.Client())
		if last.State != agentproto.SoftwareFailed || !strings.Contains(last.Message, "post script: exit code 3") {
			t.Fatalf("status %+v", last)
		}
	})
	t.Run("script package", func(t *testing.T) {
		f := &fakeBuilder{installed: map[string]string{}, files: map[string]bool{}}
		j := agentproto.SoftwareJob{JobID: 4, Action: agentproto.ActionInstall, Name: "Fonts", TimeoutMinutes: 5,
			Installer: &agentproto.Installer{Kind: agentproto.KindScript, Script: "Copy-Item fonts", Args: "Fonts"},
			Detect:    &agentproto.Detect{Rules: []agentproto.DetectRule{{Type: agentproto.RuleFile, Path: `C:\x`}}}}
		last := runBuilderJob(t, f, j, srv.Client())
		if last.State != agentproto.SoftwareCompleted || !strings.Contains(last.Message, "detection does not find") || slices.Contains(f.log, "script file wrong") {
			t.Fatalf("status %+v log %q", last, f.log)
		}
	})
	t.Run("backend without extras", func(t *testing.T) {
		f := &fakeBrowserHost{installed: map[string]string{}}
		a := &Agent{StateDir: t.TempDir(), Software: f, Processes: f, Notify: f, Minute: time.Millisecond, HTTP: srv.Client()}
		a.init()
		var last agentproto.SoftwareStatus
		a.patch.sendFn = func(_ string, v any) bool {
			if st, ok := v.(agentproto.SoftwareStatus); ok {
				last = st
			}
			return true
		}
		a.runSoftwareJob(context.Background(), job())
		if last.State != agentproto.SoftwareFailed || !strings.Contains(last.Message, "does not support") {
			t.Fatalf("status %+v", last)
		}
	})
}

func TestSoftwareBuilderChecks(t *testing.T) {
	bad := []agentproto.SoftwareJob{
		{Action: agentproto.ActionInstall, Installer: &agentproto.Installer{Kind: agentproto.KindScript}},
		{Action: agentproto.ActionInstall, Installer: &agentproto.Installer{Kind: agentproto.KindScript, Script: "x", URL: "https://a/b"}},
		{Action: agentproto.ActionInstall, Installer: &agentproto.Installer{Kind: agentproto.KindZIP, File: strings.Repeat("a", 64), SHA256: strings.Repeat("a", 64)}},
		{Action: agentproto.ActionInstall, Installer: &agentproto.Installer{Kind: agentproto.KindScript, Script: "x"},
			Dependencies: []agentproto.SoftwarePart{{Name: "d", Installer: agentproto.Installer{Kind: agentproto.KindScript, Script: "y"}}}},
		{Action: agentproto.ActionInstall, Installer: &agentproto.Installer{Kind: agentproto.KindScript, Script: "x"}, Replaces: []agentproto.Uninstall{{}}},
	}
	for i, j := range bad {
		if checkSoftwareJob(j) == "" {
			t.Errorf("job %d accepted", i)
		}
	}
	ok, v, err := evalRules(context.Background(), []agentproto.DetectRule{{Type: "a"}, {Type: "b"}}, func(_ context.Context, r agentproto.DetectRule) (bool, string, error) {
		return true, map[string]string{"a": "", "b": "4.1"}[r.Type], nil
	})
	if !ok || v != "4.1" || err != nil {
		t.Errorf("evalRules = %v %q %v", ok, v, err)
	}
	cases := []struct {
		got, op, want string
		ok            bool
	}{
		{"1.2.3", agentproto.OpAtLeast, "1.2", true},
		{"1.1", agentproto.OpAtLeast, "1.2", false},
		{"1.2.0", agentproto.OpEqual, "1.2", true},
		{"Enabled", agentproto.OpEqual, "enabled", true},
		{"anything", agentproto.OpExists, "", true},
		{"", agentproto.OpAtLeast, "1", false},
	}
	for _, c := range cases {
		if compareFound(true, c.got, c.op, c.want) != c.ok {
			t.Errorf("compareFound(%q %s %q) != %v", c.got, c.op, c.want, c.ok)
		}
	}
}

func TestZipCommand(t *testing.T) {
	const ps, msi, cmd = `C:\ps.exe`, `C:\msiexec.exe`, `C:\cmd.exe`
	cases := []struct{ in, exe, cl string }{
		{`setup.exe /S`, `D:\u\setup.exe`, `"D:\u\setup.exe" /S`},
		{`"sub dir/install.ps1" -Mode Full`, ps, `"C:\ps.exe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "D:\u\sub dir\install.ps1" -Mode Full`},
		{`go.cmd a`, cmd, `"C:\cmd.exe" /d /c ""D:\u\go.cmd" a"`},
		{`app.msi ALLUSERS=1`, msi, `"C:\msiexec.exe" /i "D:\u\app.msi" /qn /norestart ALLUSERS=1`},
	}
	for _, c := range cases {
		exe, cl, err := zipCommand(c.in, `D:\u`, ps, msi, cmd)
		if err != nil || exe != c.exe || cl != c.cl {
			t.Errorf("zipCommand(%q) = %q %q %v", c.in, exe, cl, err)
		}
	}
	for _, bad := range []string{`..\x.exe`, `C:\x.exe`, `\x.exe`, `"x.exe`, ``} {
		if _, _, err := zipCommand(bad, `D:\u`, ps, msi, cmd); err == nil {
			t.Errorf("zipCommand(%q) accepted", bad)
		}
	}
}

func TestUnzip(t *testing.T) {
	dir := t.TempDir()
	mk := func(name string, files ...string) string {
		p := filepath.Join(dir, name)
		f, _ := os.Create(p)
		w := zip.NewWriter(f)
		for _, n := range files {
			e, _ := w.Create(n)
			_, _ = e.Write([]byte("x"))
		}
		_ = w.Close()
		_ = f.Close()
		return p
	}
	out := filepath.Join(dir, "out")
	if err := unzip(mk("ok.zip", "setup.exe", "sub/file.txt"), out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "sub", "file.txt")); err != nil {
		t.Error(err)
	}
	if err := unzip(mk("evil.zip", "../evil.txt"), filepath.Join(dir, "out2")); err == nil {
		t.Error("zip slip accepted")
	}
}

func TestUninstallTargetsPrefix(t *testing.T) {
	entries := []arpEntry{{Key: "{A}", DisplayName: "Tool 1.0"}, {Key: "k", DisplayName: "Tool"}, {Key: "{B}", DisplayName: "Other"}}
	if got := uninstallTargets(entries, agentproto.Uninstall{Name: "tool", Prefix: true}); len(got) != 2 {
		t.Errorf("prefix: %+v", got)
	}
	if got := uninstallTargets(entries, agentproto.Uninstall{Name: "tool"}); len(got) != 1 || got[0].Key != "k" {
		t.Errorf("exact: %+v", got)
	}
	if got := uninstallTargets(entries, agentproto.Uninstall{ProductCode: "{b}"}); len(got) != 1 || got[0].DisplayName != "Other" {
		t.Errorf("product code: %+v", got)
	}
}

func TestLeadingVersion(t *testing.T) {
	for in, want := range map[string]string{
		"10.0.26100.1 (WinBuild.160101.0800)": "10.0.26100.1",
		"1, 2, 3, 4":                          "1.2.3.4",
		"v1.2":                                "",
		"8.9.":                                "8.9",
	} {
		if got := leadingVersion(in); got != want {
			t.Errorf("leadingVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCompareFoundContains(t *testing.T) {
	ids := "O365ProPlusRetail,VisioProRetail"
	if !compareFound(true, ids, agentproto.OpContains, "visioproretail") {
		t.Error("contains Visio")
	}
	if compareFound(true, ids, agentproto.OpContains, "ProjectProRetail") || compareFound(true, ids, agentproto.OpContains, "O365") {
		t.Error("partial or missing item matched")
	}
	if msg := checkInstaller(&agentproto.Installer{Kind: agentproto.KindODT, URL: "https://evil.example/setup.exe", AnyHash: true, Config: "<Configuration/>"}); msg == "" {
		t.Error("ODT from another host accepted")
	}
	if msg := checkInstaller(&agentproto.Installer{Kind: agentproto.KindODT, URL: agentproto.ODTURL, AnyHash: true, Config: "<Configuration/>"}); msg != "" {
		t.Errorf("ODT refused: %s", msg)
	}
}
