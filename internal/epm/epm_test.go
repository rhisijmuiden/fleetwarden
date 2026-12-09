package epm

import (
	"encoding/json"
	"errors"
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
