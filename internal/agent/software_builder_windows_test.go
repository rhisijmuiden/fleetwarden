//go:build windows

package agent

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// TestSoftwareBuilderWindows checks the package builder on a real Windows
// machine: detection rules, requirements, script and zip packages.
func TestSoftwareBuilderWindows(t *testing.T) {
	ctx := context.Background()
	be := winSoftware{}
	rules := []struct {
		r    agentproto.DetectRule
		want bool
	}{
		{agentproto.DetectRule{Type: agentproto.RuleRegistry, Key: `HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion`}, true},
		{agentproto.DetectRule{Type: agentproto.RuleRegistry, Key: `HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion`, Value: "CurrentBuild", Op: agentproto.OpAtLeast, Data: "10000"}, true},
		{agentproto.DetectRule{Type: agentproto.RuleRegistry, Key: `HKLM\SOFTWARE\FleetWarden\NoSuchKey`}, false},
		{agentproto.DetectRule{Type: agentproto.RuleFile, Path: `%SystemRoot%\System32\notepad.exe`}, true},
		{agentproto.DetectRule{Type: agentproto.RuleFile, Path: `%SystemRoot%\System32\kernel32.dll`, Op: agentproto.OpAtLeast, Version: "10.0"}, true},
		{agentproto.DetectRule{Type: agentproto.RuleFile, Path: `%SystemRoot%\System32\kernel32.dll`, Op: agentproto.OpAtLeast, Version: "99.0"}, false},
		{agentproto.DetectRule{Type: agentproto.RuleScript, Script: "exit 0"}, true},
		{agentproto.DetectRule{Type: agentproto.RuleScript, Script: "exit 1"}, false},
		{agentproto.DetectRule{Type: agentproto.RuleMSI, ProductCode: "{00000000-0000-0000-0000-000000000000}"}, false},
	}
	for _, c := range rules {
		got, v, err := be.CheckRule(ctx, c.r)
		if err != nil || got != c.want {
			t.Errorf("CheckRule(%+v) = %v %q %v, want %v", c.r, got, v, err, c.want)
		}
	}
	if why := be.Unmet(agentproto.Requirements{MinFreeMB: 1 << 30}); !strings.Contains(why, "MB free") {
		t.Errorf("Unmet(huge disk) = %q", why)
	}
	if why := be.Unmet(agentproto.Requirements{Arch: []string{"amd64", "arm64"}, MinOSBuild: 10240, MinFreeMB: 1}); why != "" {
		t.Errorf("Unmet = %q", why)
	}

	dir := t.TempDir()
	marker := filepath.Join(dir, "marker.txt")
	// Script package.
	script := filepath.Join(dir, "s", "install.ps1")
	_ = os.MkdirAll(filepath.Dir(script), 0o700)
	body := "Set-Content -Path '" + marker + "' -Value 'script'"
	_ = os.WriteFile(script, []byte(body), 0o600)
	if _, err := be.Install(ctx, agentproto.Installer{Kind: agentproto.KindScript, Script: body}, script); err != nil {
		t.Fatalf("script install: %v", err)
	}
	if raw, _ := os.ReadFile(marker); !strings.Contains(string(raw), "script") {
		t.Fatalf("script did not run: %q", raw)
	}
	// Zip package with a .cmd inside a folder.
	zdir := filepath.Join(dir, "z")
	_ = os.MkdirAll(zdir, 0o700)
	zfile := filepath.Join(zdir, "pkg.zip")
	f, _ := os.Create(zfile)
	w := zip.NewWriter(f)
	e, _ := w.Create("bin/install.cmd")
	_, _ = e.Write([]byte("@echo off\r\necho zip %1> \"" + marker + "\"\r\nexit /b 0\r\n"))
	_ = w.Close()
	_ = f.Close()
	if _, err := be.Install(ctx, agentproto.Installer{Kind: agentproto.KindZIP, Command: `bin\install.cmd hello`}, zfile); err != nil {
		t.Fatalf("zip install: %v", err)
	}
	if raw, _ := os.ReadFile(marker); !strings.Contains(string(raw), "zip hello") {
		t.Fatalf("zip command did not run: %q", raw)
	}
	// Scripts before and after.
	res, err := be.RunScript(ctx, "Write-Output 'pre ran'; exit 7", dir, "pre")
	if err != nil || res.ExitCode != 7 || !strings.Contains(res.Output, "pre ran") {
		t.Fatalf("RunScript = %+v %v", res, err)
	}
}
