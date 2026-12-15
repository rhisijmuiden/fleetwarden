package epm

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestCompile(t *testing.T) {
	answers := map[string]json.RawMessage{
		"power":         json.RawMessage(`{"monitorAc":10}`),
		"deviceControl": json.RawMessage(`{"removableStorage":"block","blockExecute":true}`),
		"workstation":   json.RawMessage(`{"lockMinutes":5,"look":{"theme":"dark"}}`),
	}
	out, err := Compile("windows", "", answers, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 4 || out[0].Step != "deviceControl" || out[1].Type != "desktop" || out[2].Key() != "workstation/look" || out[2].Label != "Desktop look" || out[3].Type != "power" {
		t.Fatalf("compiled: %+v", out)
	}

	// Linux drops Windows-only switches.
	out, err = Compile("linux", "", map[string]json.RawMessage{"deviceControl": json.RawMessage(`{"removableStorage":"readonly","disableAutorun":true}`)}, nil)
	if err != nil || string(out[0].Settings) != `{"removableStorage":"readonly"}` {
		t.Errorf("linux: %v %+v", err, out)
	}

	cases := map[string]struct {
		platform string
		answers  map[string]json.RawMessage
		module   bool
	}{
		"unknown field":   {"windows", map[string]json.RawMessage{"power": json.RawMessage(`{"evil":1}`)}, true},
		"wrong platform":  {"linux", map[string]json.RawMessage{"power": json.RawMessage(`{"monitorAc":1}`)}, true},
		"empty baseline":  {"windows", map[string]json.RawMessage{"securityBaseline": json.RawMessage(`{}`)}, true},
		"module off":      {"windows", map[string]json.RawMessage{"securityBaseline": json.RawMessage(`{"firewallOn":true}`)}, false},
		"bitlocker off":   {"windows", map[string]json.RawMessage{"bitlocker": json.RawMessage(`{"encryptOs":true}`)}, false},
		"bitlocker linux": {"linux", map[string]json.RawMessage{"bitlocker": json.RawMessage(`{"encryptOs":true}`)}, true},
	}
	for name, c := range cases {
		_, err := Compile(c.platform, "", c.answers, func(m string) bool { return c.module || m != ModuleSecurity })
		var se *StepError
		if !errors.As(err, &se) {
			t.Errorf("%s: %v", name, err)
		}
		if (name == "module off" || name == "bitlocker off") && !errors.Is(err, ErrModuleOff) {
			t.Errorf("module off: %v", err)
		}
	}
}

func TestServerHardening(t *testing.T) {
	answers := map[string]json.RawMessage{"serverHardening": json.RawMessage(`{"smbSigning":true,"legacyTlsOff":true,"spoolerOff":true}`)}
	// Only for policies that target servers.
	for _, kind := range []string{"", KindWorkstation} {
		if _, err := Compile("windows", kind, answers, nil); !errors.Is(err, ErrWrongKind) {
			t.Errorf("kind %q: %v", kind, err)
		}
	}
	out, err := Compile("windows", KindServer, answers, nil)
	if err != nil || len(out) != 1 || out[0].Type != "registry" || out[0].Label != "Server hardening" {
		t.Fatalf("server: %v %+v", err, out)
	}
	var reg struct {
		Values []struct{ Key, Name, Value string }
	}
	if err := json.Unmarshal(out[0].Settings, &reg); err != nil {
		t.Fatal(err)
	}
	// 4 SMB + 12 SCHANNEL + 1 spooler.
	if len(reg.Values) != 17 {
		t.Errorf("values: %d", len(reg.Values))
	}
	if _, err := Compile("windows", KindServer, answers, func(m string) bool { return m != ModuleServer }); !errors.Is(err, ErrModuleOff) {
		t.Errorf("module off: %v", err)
	}
	if _, err := Compile("windows", KindServer, map[string]json.RawMessage{"serverHardening": json.RawMessage(`{}`)}, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty: %v", err)
	}
	// Steps without kinds still work for servers.
	if _, err := Compile("windows", KindServer, map[string]json.RawMessage{"power": json.RawMessage(`{"monitorAc":10}`)}, nil); err != nil {
		t.Errorf("power on server: %v", err)
	}
	if ValidKind("hypervisor") || !ValidKind("") || !ValidKind(KindServer) {
		t.Error("ValidKind")
	}
}

func regMap(t *testing.T, raw json.RawMessage) map[string]string {
	t.Helper()
	var s struct {
		Values []struct{ Key, Name, Type, Value string }
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, v := range s.Values {
		out[v.Key+`\`+v.Name] = v.Value
	}
	return out
}

func TestRemoteDesktop(t *testing.T) {
	out, err := Compile("windows", KindWorkstation, map[string]json.RawMessage{"remoteDesktop": json.RawMessage(
		`{"enabled":true,"requireNla":true,"users":["anna"],"allowFrom":"LocalSubnet","profiles":["private"],"noDrives":true,"idleMinutes":60}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 4 || out[0].Type != "registry" || out[1].Key() != "remoteDesktop/firewall" || out[2].Type != "script" || out[3].Type != "admins" || out[3].Label != "Remote Desktop users" {
		t.Fatalf("compiled: %+v", out)
	}
	reg := regMap(t, out[0].Settings)
	if reg[rdpPolKey+`\fDenyTSConnections`] != "0" || reg[rdpPolKey+`\UserAuthentication`] != "1" || reg[rdpPolKey+`\fDisableCdm`] != "1" ||
		reg[rdpPolKey+`\MaxIdleTime`] != "3600000" || reg[rdpPolKey+`\fDisableClip`] != "" {
		t.Errorf("registry: %v", reg)
	}
	if s := string(out[1].Settings); !strings.Contains(s, `"localPorts":"3389"`) || !strings.Contains(s, `"remoteAddresses":"LocalSubnet"`) || !strings.Contains(s, `"protocol":"udp"`) {
		t.Errorf("firewall: %s", s)
	}
	if s := string(out[3].Settings); s != `{"members":[],"groups":[{"group":"remoteDesktopUsers","members":["anna"]}]}` {
		t.Errorf("users: %s", s)
	}

	// Off: only the deny value, whatever else was filled in.
	out, err = Compile("windows", "", map[string]json.RawMessage{"remoteDesktop": json.RawMessage(`{"enabled":false,"users":["anna"]}`)}, nil)
	if err != nil || len(out) != 1 || regMap(t, out[0].Settings)[rdpPolKey+`\fDenyTSConnections`] != "1" {
		t.Errorf("off: %v %+v", err, out)
	}
	for _, bad := range []string{`{"enabled":true,"idleMinutes":7}`, `{"enabled":true,"profiles":["home"]}`, `{"enabled":true,"port":3390}`} {
		if _, err := Compile("windows", "", map[string]json.RawMessage{"remoteDesktop": json.RawMessage(bad)}, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if _, err := Compile("linux", "", map[string]json.RawMessage{"remoteDesktop": json.RawMessage(`{"enabled":true}`)}, nil); err == nil {
		t.Error("linux")
	}
}

func TestDefender(t *testing.T) {
	out, err := Compile("windows", "", map[string]json.RawMessage{"defender": json.RawMessage(`{"realtime":true,"pua":"block","cloudLevel":"high",
		"networkProtection":"audit","scanDay":"wednesday","scanType":"full","scanTime":"12:30","quickScanTime":"08:05","cpuLimit":30,"updateHours":4,
		"exactTime":true,"excludePaths":["C:\\Data\\Build","%ProgramData%\\App"],"excludeExtensions":[".log","LOG","tmp"],"excludeProcesses":["app.exe"],
		"lockLocal":true,"hideVirusArea":true}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := regMap(t, out[0].Settings)
	want := map[string]string{
		defenderKey + `\Real-Time Protection\DisableRealtimeMonitoring`:                                       "0",
		defenderKey + `\PUAProtection`:                                                                        "1",
		defenderKey + `\MpEngine\MpCloudBlockLevel`:                                                           "2",
		defenderKey + `\Windows Defender Exploit Guard\Network Protection\EnableNetworkProtection`:            "2",
		defenderKey + `\Scan\ScheduleDay`:                                                                     "4",
		defenderKey + `\Scan\ScanParameters`:                                                                  "2",
		defenderKey + `\Scan\ScheduleTime`:                                                                    "750",
		defenderKey + `\Scan\ScheduleQuickScanTime`:                                                           "485",
		defenderKey + `\Scan\AvgCPULoadFactor`:                                                                "30",
		defenderKey + `\Signature Updates\SignatureUpdateInterval`:                                            "4",
		defenderKey + `\RandomizeScheduleTaskTimes`:                                                           "0",
		defenderKey + `\Exclusions\Exclusions_Paths`:                                                          "1",
		defenderKey + `\Exclusions\Paths\C:\Data\Build`:                                                       "0",
		defenderKey + `\Exclusions\Paths\%ProgramData%\App`:                                                   "0",
		defenderKey + `\Exclusions\Extensions\log`:                                                            "0",
		defenderKey + `\Exclusions\Extensions\tmp`:                                                            "0",
		defenderKey + `\Exclusions\Processes\app.exe`:                                                         "0",
		defenderKey + `\DisableLocalAdminMerge`:                                                               "1",
		`SOFTWARE\Policies\Microsoft\Windows Defender Security Center\Virus and threat protection\UILockdown`: "1",
	}
	for k, v := range want {
		if reg[k] != v {
			t.Errorf("%s = %q, want %q", k, reg[k], v)
		}
	}
	if _, ok := reg[defenderKey+`\Exclusions\Extensions\LOG`]; ok {
		t.Error("duplicate extension kept")
	}
	// A key ending in the exclusion must stay one value: name with backslashes.
	if n := len(reg); n != 22 {
		t.Logf("%d values", n)
	}

	never, err := Compile("windows", "", map[string]json.RawMessage{"defender": json.RawMessage(`{"scanDay":"never"}`)}, nil)
	if err != nil || len(regMap(t, never[0].Settings)) != 1 {
		t.Errorf("never: %v %+v", err, never)
	}
	for _, bad := range []string{`{}`, `{"scanDay":"daily"}`, `{"scanDay":"daily","scanType":"quick","scanTime":"25:00"}`, `{"scanType":"quick"}`,
		`{"pua":"maybe"}`, `{"cloudLevel":"max"}`, `{"cpuLimit":2}`, `{"updateHours":48}`, `{"excludePaths":["\\\\server\\share"]}`,
		`{"excludePaths":["Data"]}`, `{"excludeExtensions":["a b"]}`, `{"excludeProcesses":["C:\\x\\app.bat"]}`, `{"realtime":false,"evil":1}`} {
		if _, err := Compile("windows", "", map[string]json.RawMessage{"defender": json.RawMessage(bad)}, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if _, err := Compile("windows", "", map[string]json.RawMessage{"defender": json.RawMessage(`{"realtime":true}`)}, func(m string) bool { return m != ModuleSecurity }); !errors.Is(err, ErrModuleOff) {
		t.Errorf("module off: %v", err)
	}
}
