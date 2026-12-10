package agent

import (
	"testing"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

func TestParseWinBIOS(t *testing.T) {
	dell := `WARNING: something first
{"errors":[],"settings":[{"name":"UsbBootSupport","value":"Enabled","options":["Disabled","Enabled"],"ro":false},{"name":"AssetTag","value":"IJM-1","options":[],"ro":false},{"name":"AssetTag","value":"dup","options":[],"ro":false}],"manufacturer":"Dell Inc.","vendor":"dell","interface":"dell-wmi","admin":true,"poweron":false,"min":4,"max":32,"first":true}`
	rep, err := parseWinBIOS([]byte(dell))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Vendor != "dell" || rep.Interface != agentproto.BIOSInterfaceDell || rep.AdminPassword == nil || !*rep.AdminPassword ||
		rep.PowerOnPassword == nil || *rep.PowerOnPassword || !rep.CanSetFirst || rep.PasswordMaxLength != 32 || len(rep.Settings) != 2 ||
		len(rep.Settings[0].Options) != 2 {
		t.Fatalf("dell: %+v", rep)
	}

	// HP: one setting (an object, not an array), the current value starred,
	// options wrapped the way PowerShell 5.1 sometimes does.
	hp := `{"errors":{"value":["HP WMI: partial"],"Count":1},"settings":{"name":"Fast Boot","value":"Disable,*Enable","options":null,"ro":false},"vendor":"hp","interface":"hp-wmi","admin":false,"first":true}`
	rep, err = parseWinBIOS([]byte(hp))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Settings) != 1 || rep.Settings[0].Value != "Enable" || len(rep.Settings[0].Options) != 2 || len(rep.Errors) != 1 {
		t.Fatalf("hp: %+v", rep)
	}

	// No interface: password fields are dropped.
	rep, err = parseWinBIOS([]byte(`{"errors":"Lenovo WMI: Invalid namespace","settings":[],"vendor":"lenovo","admin":true}`))
	if err != nil || rep.Interface != "" || rep.AdminPassword != nil || len(rep.Errors) != 1 {
		t.Fatalf("none: %v %+v", err, rep)
	}
	if _, err := parseWinBIOS([]byte("nothing")); err == nil {
		t.Fatal("no error for garbage")
	}
}

func TestParseBIOSResult(t *testing.T) {
	r, err := parseBIOSResult([]byte(`{"ok":false,"code":"access_denied","message":"Access denied (status 3)"}`))
	if err != nil || r.OK || r.Code != agentproto.BIOSCodeAccessDenied {
		t.Fatalf("%v %+v", err, r)
	}
	r, _ = parseBIOSResult([]byte(`{"ok":false,"code":"weird","message":"x"}`))
	if r.Code != "" {
		t.Errorf("unknown code kept: %+v", r)
	}
	if got := scrubSecrets("bad password Secret99 here", "Secret99", ""); got != "bad password *** here" {
		t.Errorf("scrub: %q", got)
	}
}

func TestBIOSPasswordRE(t *testing.T) {
	for pw, ok := range map[string]bool{"bcdf2345ghjk": true, "Group-2026": true, "abc": false, "with,comma": false, "with:colon": false,
		"semi;colon": false, "spa ce12": false, "toolongtoolongtoolongtoolongtoolong": false} {
		if biosPasswordRE.MatchString(pw) != ok {
			t.Errorf("%q: want %v", pw, ok)
		}
	}
}
