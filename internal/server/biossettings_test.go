package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func TestBIOSCompare(t *testing.T) {
	rep := agentproto.BIOSReport{Vendor: "hp", Settings: []agentproto.BIOSSetting{
		{Name: "USB Storage Boot", Value: "Enable", Options: []string{"Disable", "Enable"}},
		{Name: "Fast Boot", Value: "Disable", Options: []string{"Disable", "Enable"}},
		{Name: "Asset Tracking Number", Value: "X1"},
		{Name: "Secure Boot", Value: "Enable", ReadOnly: true},
	}}
	rules := []store.BIOSSettingRule{
		{Vendor: "hp", Name: "usb_storage_boot", Value: "disable"}, // other spelling and case
		{Vendor: "hp", Name: "Fast Boot", Value: "Disable"},
		{Vendor: "hp", Name: "Asset Tracking Number", Value: "IJM-1"},
		{Vendor: "hp", Name: "Secure Boot", Value: "Disable"},
		{Vendor: "hp", Name: "Fast Boot Mode", Value: "x"},
		{Vendor: "hp", Name: "Fast Boot", Value: "Maybe"}, // not one of the options
		{Vendor: "dell", Name: "UsbBootSupport", Value: "Disabled"},
	}
	got := biosCompare(rep, rules[:5])
	want := []string{biosSettingDiffers, biosSettingOK, biosSettingDiffers, biosSettingReadOnly, biosSettingMissing}
	if len(got) != len(want) {
		t.Fatalf("states: %+v", got)
	}
	for i, w := range want {
		if got[i].Status != w {
			t.Errorf("%s: %s, want %s", got[i].Name, got[i].Status, w)
		}
	}
	if st := biosCompare(rep, rules[5:6]); st[0].Status != biosSettingInvalid {
		t.Errorf("value not offered: %+v", st)
	}
	if st := biosCompare(rep, rules[6:]); len(st) != 0 {
		t.Errorf("other vendor: %+v", st)
	}
	changes := biosChanges(got)
	// The device's own spelling of the name and of the option goes out.
	if len(changes) != 2 || changes[0] != (agentproto.BIOSSettingValue{Name: "USB Storage Boot", Value: "Disable"}) ||
		changes[1] != (agentproto.BIOSSettingValue{Name: "Asset Tracking Number", Value: "IJM-1"}) {
		t.Errorf("changes: %+v", changes)
	}
}

func TestBIOSSettings(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-SET", false)
	fb := &fakeBIOS{vendor: "dell", firstOK: true, password: "Known123"}
	a.BIOS, a.BIOSRun = fb.collect, fb.run
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "PC-SET")
	waitFor(t, "bios report", func() bool { return biosView(t, admin, d.ID).Reported })

	// Bad rules are refused.
	for _, bad := range []map[string]any{
		{"rules": []map[string]string{{"vendor": "acer", "name": "X", "value": "1"}}},
		{"rules": []map[string]string{{"vendor": "dell", "name": "X", "value": "a,b"}}},
		{"rules": []map[string]string{{"vendor": "dell", "name": "../x", "value": "1"}}},
		{"rules": []map[string]string{{"vendor": "dell", "name": "X", "value": "1"}, {"vendor": "dell", "name": "x", "value": "2"}}},
	} {
		if code := admin.do("PUT", "/api/v1/bios/settings/1", bad, nil); code != 400 {
			t.Errorf("rules %v: %d", bad, code)
		}
	}
	var view biosSettingsView
	if code := admin.do("PUT", "/api/v1/bios/settings/1", map[string]any{"settingsRepair": false, "rules": []map[string]string{
		{"vendor": "dell", "name": "UsbBootSupport", "value": "Disabled"},
		{"vendor": "dell", "name": "AssetTag", "value": "IJM-0042"},
		{"vendor": "hp", "name": "Fast Boot", "value": "Disable"},
	}}, &view); code != 200 {
		t.Fatalf("save rules: %d", code)
	}
	if len(view.Rules) != 3 || len(view.Devices) != 1 || view.Devices[0].State != biosSettingDiffers || view.Devices[0].Differs != 1 ||
		view.Devices[0].Locked != true || view.Devices[0].PasswordKnown || len(view.Known["dell"]) != 2 {
		t.Fatalf("view: %+v", view)
	}
	// Locked with a password FleetWarden does not know: no settings change.
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "settings"}, nil); code != 409 {
		t.Errorf("settings without the password: %d", code)
	}
	// Take the password over, then change the settings.
	var act store.BIOSAction
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "takeover", "password": "Known123"}, &act); code != 202 {
		t.Fatalf("takeover: %d", code)
	}
	waitBIOSAction(t, admin, d.ID, act.ID, "completed")
	pw, _ := fb.state()
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "settings"}, &act); code != 202 {
		t.Fatalf("settings: %d", code)
	}
	got := waitBIOSAction(t, admin, d.ID, act.ID, "completed")
	_, runs := fb.state()
	last := runs[len(runs)-1]
	if last.Action != agentproto.BIOSSetSettings || last.Current != pw || len(last.Settings) != 1 || last.Settings[0].Name != "UsbBootSupport" ||
		last.Settings[0].Value != "Disabled" {
		t.Fatalf("run: %+v", last)
	}
	var results []agentproto.BIOSSettingResult
	_ = json.Unmarshal(got.Results, &results)
	if len(results) != 1 || !results[0].OK {
		t.Errorf("results: %s", got.Results)
	}
	// The settings change left the password alone.
	v := biosView(t, admin, d.ID)
	if p := activePassword(v); p == nil || revealBIOS(t, admin, p.ID) != pw {
		t.Fatalf("password after settings: %+v", v.Passwords)
	}
	waitFor(t, "settings in line", func() bool {
		for _, s := range biosView(t, admin, d.ID).Settings {
			if s.Name == "UsbBootSupport" {
				return s.Status == biosSettingOK
			}
		}
		return false
	})
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "settings"}, nil); code != 409 {
		t.Errorf("nothing to change: %d", code)
	}

	// Automatic repair: the device drifts, the policy changes it back once
	// and waits a day before the next try.
	fb.mu.Lock()
	fb.values["UsbBootSupport"] = "Enabled"
	fb.mu.Unlock()
	admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/refresh", nil, nil)
	waitFor(t, "drift reported", func() bool {
		for _, s := range biosView(t, admin, d.ID).Settings {
			if s.Name == "UsbBootSupport" {
				return s.Status == biosSettingDiffers
			}
		}
		return false
	})
	e.srv.biosTick(ctx) // repair is off
	time.Sleep(200 * time.Millisecond)
	if _, r := fb.state(); len(r) != len(runs) {
		t.Fatalf("repaired while repair is off")
	}
	admin.do("PUT", "/api/v1/bios/settings/1", map[string]any{"settingsRepair": true, "rules": view.Rules}, nil)
	e.srv.biosTick(ctx) // the last settings action is less than a day old
	time.Sleep(200 * time.Millisecond)
	if _, r := fb.state(); len(r) != len(runs) {
		t.Fatalf("repaired within a day of the last change")
	}
	e.srv.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	e.srv.biosTick(ctx)
	waitFor(t, "repaired by policy", func() bool { fb.mu.Lock(); defer fb.mu.Unlock(); return fb.values["UsbBootSupport"] == "Disabled" })
	e.srv.now = time.Now
	// A refused password stops automatic repair until the password changes.
	fb.mu.Lock()
	fb.values["UsbBootSupport"] = "Enabled"
	fb.failNext = agentproto.BIOSCodeAccessDenied
	fb.mu.Unlock()
	admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/refresh", nil, nil)
	waitFor(t, "drift again", func() bool {
		for _, s := range biosView(t, admin, d.ID).Settings {
			if s.Name == "UsbBootSupport" {
				return s.Status == biosSettingDiffers
			}
		}
		return false
	})
	e.srv.now = func() time.Time { return time.Now().Add(50 * time.Hour) }
	e.srv.biosTick(ctx)
	waitFor(t, "denied", func() bool {
		list, _ := e.st.BIOSRepairDevices(ctx)
		return len(list) == 1 && list[0].Denied
	})
	e.srv.now = time.Now
	// A password policy is unaffected by settings actions.
	var pols []store.BIOSPolicy
	admin.do("GET", "/api/v1/bios/policies", nil, &pols)
	if len(pols) == 0 || !pols[0].SettingsRepair || pols[0].Rules != 3 || pols[0].Mode != "none" {
		t.Errorf("policies: %+v", pols)
	}
}

func TestBIOSUpdatePassword(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-FLASH", true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var list deviceList
	admin.do("GET", "/api/v1/devices?search=PC-FLASH", nil, &list)
	id := list.Items[0].ID
	jobs := []agentproto.DriverInstall{
		{ID: "driver:1", Kind: agentproto.DriverKindFirmware, Installer: agentproto.InstallerDell},
		{ID: "driver:2", Kind: agentproto.DriverKindDriver, Installer: agentproto.InstallerDell},
		{ID: "driver:3", Kind: agentproto.DriverKindFirmware, Installer: agentproto.InstallerLenovo},
	}
	if got := e.srv.withBIOSPassword(ctx, id, jobs); got[0].BIOSPassword != "" {
		t.Fatalf("password without one stored: %+v", got)
	}
	yes, no := true, false
	if err := e.st.SaveBIOS(ctx, store.BIOSUpdate{DeviceID: id, CollectedAt: time.Now(), Vendor: "dell", Interface: agentproto.BIOSInterfaceDell,
		Admin: &no, Report: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	sealed, _ := e.srv.box.Seal("Flash123")
	if _, err := e.st.ClaimBIOSPassword(ctx, id, store.NewBIOSPassword{Sealed: sealed, Source: "unique"}); err != nil {
		t.Fatal(err)
	}
	// An open BIOS does not need the password.
	if got := e.srv.withBIOSPassword(ctx, id, jobs); got[0].BIOSPassword != "" {
		t.Fatalf("password for an open BIOS: %+v", got)
	}
	e.st.SaveBIOS(ctx, store.BIOSUpdate{DeviceID: id, CollectedAt: time.Now(), Vendor: "dell", Interface: agentproto.BIOSInterfaceDell,
		Admin: &yes, Report: json.RawMessage(`{}`)})
	got := e.srv.withBIOSPassword(ctx, id, jobs)
	if got[0].BIOSPassword != "Flash123" || got[1].BIOSPassword != "" || got[2].BIOSPassword != "" || jobs[0].BIOSPassword != "" {
		t.Fatalf("jobs: %+v", got)
	}
	if strings.Contains(jsonStr(jobs), "Flash123") {
		t.Fatal("the caller's jobs changed")
	}
}
