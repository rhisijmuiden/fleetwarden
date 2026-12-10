//go:build windows

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// TestConfigWindowsDeviceControl applies a device control configuration to a
// test key below HKCU, then removes it: the USB storage driver start type
// goes back to 3 instead of being deleted.
func TestConfigWindowsDeviceControl(t *testing.T) {
	root := `Software\FleetWardenTestDC`
	t.Cleanup(func() { _ = deleteKeyTree(registry.CURRENT_USER, root) })
	_ = deleteKeyTree(registry.CURRENT_USER, root)
	be := NewWindowsTestConfigBackend(root, t.TempDir())
	a := testConfigAgent(t, be)
	machine := root + `\Policies\Machine\`
	pol := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{
		{ID: 1, Revision: 1, Type: agentproto.ConfigDeviceControl, DeviceControl: &agentproto.DeviceControlSettings{
			RemovableStorage: agentproto.AccessBlock, Phones: agentproto.AccessReadOnly, DisableAutorun: true}},
		{ID: 2, Revision: 1, Type: agentproto.ConfigWorkstation, Workstation: &agentproto.WorkstationSettings{HideWidgets: true}},
	}}
	ctx := context.Background()
	a.applyConfig(ctx, pol, be.Users(), nil)
	for _, it := range lastStatus(t, a).Items {
		if it.State != agentproto.ConfigApplied {
			t.Errorf("item %d: %+v", it.ID, it)
		}
	}
	get := func(key, name string) (uint64, bool) {
		k, err := registry.OpenKey(registry.CURRENT_USER, machine+key, registry.READ)
		if err != nil {
			return 0, false
		}
		defer k.Close()
		v, _, err := k.GetIntegerValue(name)
		return v, err == nil
	}
	for _, c := range []struct {
		key, name string
		want      uint64
	}{
		{removableStorageKey + classRemovableDisk, "Deny_Read", 1},
		{removableStorageKey + classWPD1, "Deny_Write", 1},
		{usbStorServiceKey, "Start", 4},
		{explorerPolicyKey, "NoAutorun", 1},
		{widgetsPolicyKey, "AllowNewsAndInterests", 0},
	} {
		if v, ok := get(c.key, c.name); !ok || v != c.want {
			t.Errorf(`%s\%s = %d (%v), want %d`, c.key, c.name, v, ok, c.want)
		}
	}

	a.applyConfig(ctx, agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{}}, be.Users(), nil)
	if v, ok := get(usbStorServiceKey, "Start"); !ok || v != 3 {
		t.Errorf("USBSTOR Start after removal = %d (%v), want 3", v, ok)
	}
	if _, ok := get(removableStorageKey+classRemovableDisk, "Deny_Read"); ok {
		t.Error("Deny_Read still set after removal")
	}
}

// TestConfigWindowsShortcuts puts a web and a program shortcut on the
// (test) desktop, repairs a changed one and removes them again, leaving a
// shortcut the agent did not make alone. BitLocker is not supported by the
// test backend, so the machine running the test is never encrypted.
func TestConfigWindowsShortcuts(t *testing.T) {
	root := `Software\FleetWardenTestSC`
	t.Cleanup(func() { _ = deleteKeyTree(registry.CURRENT_USER, root) })
	dir := t.TempDir()
	be := NewWindowsTestConfigBackend(root, dir)
	a := testConfigAgent(t, be)
	desk := filepath.Join(dir, "Desktop")
	if err := os.MkdirAll(desk, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(desk, "Mine.url"), []byte("[InternetShortcut]\r\nURL=https://example.com\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(desk, "Other.url"), []byte("[InternetShortcut]\r\nURL=https://example.org\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	notepad := filepath.Join(os.Getenv("WINDIR"), "notepad.exe")
	pol := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{
		{ID: 1, Revision: 1, Type: agentproto.ConfigWorkstation, Workstation: &agentproto.WorkstationSettings{Shortcuts: []agentproto.Shortcut{
			{Name: "Intranet", Target: "https://intra.example"},
			{Name: "Notepad", Target: notepad, Arguments: "/A"},
			{Name: "Mine", Target: "https://intra.example/mine"},
		}}},
		{ID: 2, Revision: 1, Type: agentproto.ConfigBitLocker, BitLocker: &agentproto.BitLockerSettings{EncryptOS: true}},
	}}
	ctx := context.Background()
	a.applyConfig(ctx, pol, be.Users(), nil)
	st := lastStatus(t, a)
	if s := itemState(st, 1); s.State != agentproto.ConfigApplied {
		t.Fatalf("shortcuts: %+v", s)
	}
	if s := itemState(st, 2); s.State != agentproto.ConfigUnsupported {
		t.Errorf("bitlocker in tests: %+v", s)
	}
	if b, err := os.ReadFile(filepath.Join(desk, "Intranet.url")); err != nil || !strings.Contains(string(b), "URL=https://intra.example\r\n") {
		t.Errorf("url: %q %v", b, err)
	}
	ws := &shortcutStore{w: be.(*winConfig), dir: desk}
	lnk := filepath.Join(desk, "Notepad.lnk")
	if d := ws.readLnk(lnk); !strings.HasPrefix(d, ShortcutMarker+" ") {
		t.Errorf("lnk description: %q", d)
	}
	out, err := be.(*winConfig).output("$l = (New-Object -ComObject WScript.Shell).CreateShortcut(" + psq(lnk) + "); $l.TargetPath + '|' + $l.Arguments")
	if err != nil || !strings.EqualFold(strings.TrimSpace(out), notepad+"|/A") {
		t.Errorf("lnk target: %q %v", out, err)
	}

	// A changed web shortcut is repaired.
	_ = os.WriteFile(filepath.Join(desk, "Intranet.url"), []byte("[InternetShortcut]\r\nURL=https://evil.example\r\n[FleetWarden]\r\n"), 0o644)
	a.applyConfig(ctx, pol, be.Users(), nil)
	if s := itemState(lastStatus(t, a), 1); s.Repaired != 1 {
		t.Errorf("repaired: %+v", s)
	}

	a.applyConfig(ctx, agentproto.ConfigPolicy{}, be.Users(), nil)
	entries, _ := os.ReadDir(desk)
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	// Mine.url was replaced by the agent's own Mine shortcut, so it goes
	// too; Other.url is not the agent's and stays.
	if strings.Join(left, ",") != "Other.url" {
		t.Errorf("left on the desktop: %v", left)
	}
}
