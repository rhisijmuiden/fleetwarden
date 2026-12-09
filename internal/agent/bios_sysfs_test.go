package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// fakeSysfs builds a firmware-attributes tree with regular files.
func fakeSysfs(t *testing.T, driver string, adminSet bool) string {
	t.Helper()
	root := t.TempDir()
	attrs := filepath.Join(root, driver, "attributes")
	write := func(rel, v string, mode os.FileMode) {
		p := filepath.Join(attrs, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v+"\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	set := "0"
	if adminSet {
		set = "1"
	}
	write("authentication/Admin/role", "bios-admin", 0o444)
	write("authentication/Admin/is_enabled", set, 0o444)
	write("authentication/Admin/min_password_length", "4", 0o444)
	write("authentication/Admin/max_password_length", "32", 0o444)
	write("authentication/Admin/current_password", "", 0o200)
	write("authentication/Admin/new_password", "", 0o200)
	write("authentication/System/role", "power-on", 0o444)
	write("authentication/System/is_enabled", "0", 0o444)
	write("UsbBootSupport/type", "enumeration", 0o444)
	write("UsbBootSupport/current_value", "Enabled", 0o644)
	write("UsbBootSupport/possible_values", "Disabled;Enabled;", 0o444)
	write("SecureBoot/type", "enumeration", 0o444)
	write("SecureBoot/current_value", "Enabled", 0o444)
	write("pending_reboot", "1", 0o444)
	old := firmwareAttrRoot
	firmwareAttrRoot = root
	t.Cleanup(func() { firmwareAttrRoot = old })
	return attrs
}

func TestSysfsBIOSReport(t *testing.T) {
	fakeSysfs(t, "dell-wmi-sysman", true)
	rep, ok := collectSysfsBIOS()
	if !ok || rep.Vendor != "dell" || rep.Interface != agentproto.BIOSInterfaceSysfs || rep.AdminPassword == nil || !*rep.AdminPassword ||
		rep.PowerOnPassword == nil || *rep.PowerOnPassword || !rep.CanSetFirst || rep.PasswordMaxLength != 32 || !rep.PendingReboot {
		t.Fatalf("report: %+v", rep)
	}
	if len(rep.Settings) != 2 {
		t.Fatalf("settings: %+v", rep.Settings)
	}
	for _, s := range rep.Settings {
		switch s.Name {
		case "UsbBootSupport":
			if s.ReadOnly || s.Value != "Enabled" || len(s.Options) != 2 {
				t.Errorf("usb: %+v", s)
			}
		case "SecureBoot":
			if !s.ReadOnly {
				t.Errorf("secure boot writable: %+v", s)
			}
		}
	}
}

func TestSysfsBIOSActions(t *testing.T) {
	attrs := fakeSysfs(t, "dell-wmi-sysman", true)
	read := func(rel string) string { b, _ := os.ReadFile(filepath.Join(attrs, rel)); return string(b) }
	res := runSysfsBIOS(agentproto.BIOSAction{Action: agentproto.BIOSSetSettings, Current: "Old12345",
		Settings: []agentproto.BIOSSettingValue{{Name: "UsbBootSupport", Value: "Disabled"}, {Name: "NoSuch", Value: "1"}}})
	if res.OK || len(res.Results) != 2 || !res.Results[0].OK || res.Results[1].OK || res.Results[1].Code != agentproto.BIOSCodeUnknownName {
		t.Fatalf("settings: %+v", res)
	}
	if read("UsbBootSupport/current_value") != "Disabled\n" {
		t.Errorf("value: %q", read("UsbBootSupport/current_value"))
	}
	res = runSysfsBIOS(agentproto.BIOSAction{Action: agentproto.BIOSSetSettings,
		Settings: []agentproto.BIOSSettingValue{{Name: "x/../authentication", Value: "1"}, {Name: "..", Value: "1"}}})
	if res.OK || res.Results[0].OK || res.Results[1].OK {
		t.Errorf("path names: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(attrs, "authentication", "current_value")); err == nil {
		t.Error("wrote into authentication")
	}
	// The password does not stay in current_password.
	if got := read("authentication/Admin/current_password"); got != "\n" {
		t.Errorf("current_password left: %q", got)
	}
	res = runSysfsBIOS(agentproto.BIOSAction{Action: agentproto.BIOSSetPassword, Current: "Old12345", New: "New12345"})
	if !res.OK || read("authentication/Admin/new_password") != "New12345\n" {
		t.Errorf("set password: %+v %q", res, read("authentication/Admin/new_password"))
	}
	res = runSysfsBIOS(agentproto.BIOSAction{Action: agentproto.BIOSClearPassword, Current: "New12345"})
	if !res.OK || read("authentication/Admin/new_password") != "\n" {
		t.Errorf("clear password: %+v", res)
	}
}

func TestSysfsLenovoFirstPassword(t *testing.T) {
	fakeSysfs(t, "thinklmi", false)
	rep, _ := collectSysfsBIOS()
	if rep.Vendor != "lenovo" || rep.CanSetFirst {
		t.Fatalf("report: %+v", rep)
	}
	res := runSysfsBIOS(agentproto.BIOSAction{Action: agentproto.BIOSSetPassword, New: "New12345"})
	if res.OK || res.Code != agentproto.BIOSCodeFirstPassword {
		t.Errorf("first password: %+v", res)
	}
}

func TestHPPasswordTool(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "x", "tools"), 0o755)
	os.WriteFile(filepath.Join(dir, "x", "HpqPswd.exe"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "x", "tools", "HPQPswd64.exe"), nil, 0o644)
	if got := findHPPasswordTool(dir); got != filepath.Join(dir, "x", "tools", "HPQPswd64.exe") {
		t.Errorf("tool: %q", got)
	}
	if !isHPFlashTool(filepath.Join("x", "HpFirmwareUpdRec64.exe")) || !isHPFlashTool("HPBIOSUPDREC.exe") || isHPFlashTool("winuptp.exe") {
		t.Error("flash tool names")
	}
}

func TestParseBIOSResultSingleObject(t *testing.T) {
	r, err := parseBIOSResult([]byte(`{"ok":true,"results":{"name":"A","ok":true,"code":"weird"}}`))
	if err != nil || len(r.Results) != 1 || r.Results[0].Name != "A" || r.Results[0].Code != "" {
		t.Fatalf("%+v %v", r, err)
	}
}
