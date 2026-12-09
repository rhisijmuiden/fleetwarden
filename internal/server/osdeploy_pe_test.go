package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
	"github.com/rhisijmuiden/fleetwarden/internal/peclient"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// fakePE is WinPE in a temporary folder.
type fakePE struct {
	root    string
	mu      sync.Mutex
	calls   []string
	hw      osdproto.Hardware
	applied string
}

func (f *fakePE) log(s string) { f.mu.Lock(); f.calls = append(f.calls, s); f.mu.Unlock() }
func (f *fakePE) LoadDrivers(context.Context) (int, error) {
	f.log("drvload")
	return 2, nil
}
func (f *fakePE) WaitNetwork(context.Context) error                   { return nil }
func (f *fakePE) Hardware(context.Context) (osdproto.Hardware, error) { return f.hw, nil }
func (f *fakePE) ExtractCab(context.Context, string, string) error    { return nil }
func (f *fakePE) Reboot() error                                       { return nil }
func (f *fakePE) Shell() error                                        { return nil }
func (f *fakePE) AddDrivers(_ context.Context, _ string, dir string) error {
	f.log("add-driver " + filepath.Base(dir))
	return nil
}
func (f *fakePE) MakeBootable(context.Context, string, string, bool) error {
	f.log("bcdboot")
	return nil
}
func (f *fakePE) Partition(_ context.Context, disk int, uefi bool) (string, string, error) {
	f.log("diskpart " + itoa(int64(disk)))
	sys, win := filepath.Join(f.root, "S"), filepath.Join(f.root, "W")
	os.MkdirAll(sys, 0o755)
	os.MkdirAll(win, 0o755)
	return sys, win, nil
}
func (f *fakePE) ApplyImage(_ context.Context, image string, index int, win string, progress func(int)) error {
	data, err := os.ReadFile(image)
	if err != nil {
		return err
	}
	f.applied = string(data[:4])
	progress(50)
	progress(100)
	f.log("dism apply " + itoa(int64(index)))
	return os.MkdirAll(filepath.Join(win, "Windows"), 0o755)
}

// scriptedUI answers the wizard.
type scriptedUI struct {
	*peclient.Console
	profile  int
	hostname string
	failures []string
}

func (u *scriptedUI) Header(osdproto.Config, osdproto.Hardware, string)  {}
func (u *scriptedUI) Status(string, string)                              {}
func (u *scriptedUI) Progress(string, int, string)                       {}
func (u *scriptedUI) ChooseProfile([]osdproto.ProfileChoice) (int, bool) { return u.profile, true }
func (u *scriptedUI) AskHostname(string) string                          { return u.hostname }
func (u *scriptedUI) ChooseDisk([]osdproto.Disk) (int, bool)             { return 0, true }
func (u *scriptedUI) ConfirmErase(osdproto.Disk, string) bool            { return true }
func (u *scriptedUI) Countdown(string, int) bool                         { return true }
func (u *scriptedUI) Failure(msg string) string {
	u.failures = append(u.failures, msg)
	return "reboot"
}

// TestOSDeployClientInstallsFromWizard runs the real WinPE client flow (with
// a fake machine) against the server: wizard, approval, install, enrollment.
func TestOSDeployClientInstallsFromWizard(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	agentDir := t.TempDir()
	os.WriteFile(filepath.Join(agentDir, "fleetwarden-agent_1.1.0_x64.msi"), []byte("MSI-agent"), 0o644)
	e.srv.cfg.AgentDir = agentDir
	src, m, key := osdSetup(t, e, admin)
	group := int64(1)
	var prof store.OSDProfile
	admin.do("POST", "/api/v1/osdeploy/profiles", osdProfileReq{Name: "Office", SourceID: src.ID, ImageIndex: 1, GroupID: &group,
		JoinType: "workgroup", AdminPasswordMode: "random", InWizard: true}, &prof)
	// A model driver that matches by manufacturer and model.
	drv := filepath.Join(e.srv.osdDriversDir())
	os.MkdirAll(drv, 0o750)
	zipData := makeZip(t, map[string]string{"net/e1d.inf": "[Version]"})
	sum := sha256hex(zipData)
	os.WriteFile(filepath.Join(drv, sum), zipData, 0o640)
	var d store.OSDDriver
	if code := admin.do("POST", "/api/v1/osdeploy/drivers", osdDriverReq{SHA256: sum, FileName: "lenovo-t14.zip", Name: "T14 pack", Usage: "os",
		Manufacturer: "LENOVO", Model: "21AH*"}, &d); code != 201 {
		t.Fatalf("driver: %d", code)
	}

	pe := &fakePE{root: t.TempDir(), hw: osdproto.Hardware{MACs: []string{"aa:bb:cc:00:00:01"}, Serial: "PF3ABC", Manufacturer: "LENOVO",
		Model: "21AH00FXMH", Firmware: "uefi", Disks: []osdproto.Disk{{Number: 0, SizeBytes: 1 << 40, Bus: "NVMe"}, {Number: 1, SizeBytes: 32 << 30, Bus: "USB", Removable: true}}}}
	ui := &scriptedUI{Console: peclient.NewConsole(strings.NewReader(""), &strings.Builder{}, "nl", ""), hostname: "pc-wizard1"}
	cfg := osdproto.Config{Server: e.ts.URL, BootKey: key, MediaID: m.ID}
	cl := peclient.NewClient(cfg)
	cl.HTTP = e.ts.Client()
	r := &peclient.Runner{Cfg: cfg, Client: cl, Sys: pe, UI: ui, Poll: 50 * time.Millisecond}

	// A technician approves while the client waits.
	go func() {
		for i := 0; i < 200; i++ {
			var list []store.OSDDeployment
			admin.do("GET", "/api/v1/osdeploy/deployments?active=1", nil, &list)
			if len(list) == 1 && list[0].State == osdproto.StatePending {
				admin.do("POST", "/api/v1/osdeploy/deployments/"+list[0].ID+"/approve", osdApproveReq{Hostname: list[0].Hostname, ProfileID: prof.ID}, nil)
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := r.Run(ctx); err != nil {
		t.Fatalf("run: %v (failures %v)", err, ui.failures)
	}
	if pe.applied != "WIM!" {
		t.Fatalf("image not applied: %q", pe.applied)
	}
	got := strings.Join(pe.calls, ",")
	for _, want := range []string{"drvload", "diskpart 0", "dism apply 1", "add-driver 0", "bcdboot"} {
		if !strings.Contains(got, want) {
			t.Errorf("calls %s lack %s", got, want)
		}
	}
	win := filepath.Join(pe.root, "W", "Windows")
	ua, _ := os.ReadFile(filepath.Join(win, "Panther", "unattend.xml"))
	msi, _ := os.ReadFile(filepath.Join(win, "Setup", "Scripts", "fleetwarden-agent.msi"))
	script, _ := os.ReadFile(filepath.Join(win, "Setup", "Scripts", "fleetwarden-install.cmd"))
	if !strings.Contains(string(ua), "<ComputerName>PC-WIZARD1</ComputerName>") || !strings.HasPrefix(string(msi), "MSI") || !strings.Contains(string(script), "TOKEN=fwe_") {
		t.Fatalf("files: unattend %d bytes, msi %q, script %q", len(ua), msi, script)
	}
	if _, err := os.Stat(filepath.Join(pe.root, "W", "fwdeploy")); !os.IsNotExist(err) {
		t.Error("the work folder with the image was left behind")
	}
	var list []store.OSDDeployment
	admin.do("GET", "/api/v1/osdeploy/deployments", nil, &list)
	if len(list) != 1 || list[0].State != osdproto.StateRebooting || list[0].Percent != 100 {
		t.Fatalf("deployment: %+v", list)
	}
}

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(data))
	}
	zw.Close()
	return buf.Bytes()
}

func sha256hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
