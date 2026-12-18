package server

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// wuFakePatches reports a Windows build and a WSUS conflict with its scans.
type wuFakePatches struct{ *fakePatches }

func (f wuFakePatches) Scan(ctx context.Context) (agentproto.PatchScanResult, error) {
	r, err := f.fakePatches.Scan(ctx)
	r.OSBuild, r.OSVersion = "10.0.26100.2605", "24H2"
	r.Conflicts = []string{agentproto.ConflictWSUS, "made-up"}
	return r, err
}

func (f wuFakePatches) config() agentproto.PatchConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

func TestWindowsUpdateTakeover(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	var pv policyView
	if code := admin.do("POST", "/api/v1/patches/policies", allDayPolicy("Workstations"), &pv); code != 201 {
		t.Fatalf("create policy: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/groups/1", map[string]any{"name": "Default", "updateRing": 1, "patchPolicyId": pv.ID}, nil); code != 200 {
		t.Fatalf("assign policy: %d", code)
	}
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-WU", false)
	fp := wuFakePatches{&fakePatches{missing: []agentproto.PatchUpdate{
		{ID: "aaaa-1", Title: "2026-12 Cumulative Update (KB5060001)", KB: "KB5060001", Category: "security", Severity: "Critical"},
		{ID: "bbbb-2", Title: "2026-12 .NET update", Category: "security", Severity: "Important"},
		{ID: "cccc-3", Title: "Some tool", Category: "other"},
	}}}
	a.Patches, a.Notify, a.Minute = fp, &fakeNotifier{}, 10*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "PC-WU")
	setPlatform(t, d.ID, "windows")

	// Settings: defaults, validation, and the agent gets them.
	var ws wuSettings
	if code := admin.do("GET", "/api/v1/patches/windows/settings", nil, &ws); code != 200 || ws.Conflicts != "report" || ws.MicrosoftUpdate {
		t.Fatalf("default settings: %d %+v", code, ws)
	}
	if code := admin.do("PUT", "/api/v1/patches/windows/settings", map[string]any{"pinVersion": "latest"}, nil); code != 400 {
		t.Errorf("bad pin: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/patches/windows/settings", map[string]any{"microsoftUpdate": true, "hideCheckForUpdates": true,
		"pinVersion": "24h2", "conflicts": "override"}, &ws); code != 200 || ws.PinVersion != "24H2" || ws.PinProduct != "Windows 11" {
		t.Fatalf("save settings: %d %+v", code, ws)
	}
	waitFor(t, "takeover settings on the agent", func() bool {
		c := fp.config()
		return c.Managed && c.MicrosoftUpdate && c.HideCheckForUpdates && c.PinVersion == "24H2" && c.OverrideConflicts
	})

	// The Devices tab shows build, conflicts and counts after a scan.
	admin.do("POST", "/api/v1/devices/"+d.ID+"/patches/scan", nil, nil) // a scan with the new settings
	var devs []store.PatchDeviceRow
	waitFor(t, "device row", func() bool {
		admin.do("GET", "/api/v1/patches/devices", nil, &devs)
		return len(devs) == 1 && devs[0].ScanAt != nil
	})
	r := devs[0]
	if r.OSBuild != "10.0.26100.2605" || r.OSVersion != "24H2" || !slices.Equal(r.Conflicts, []string{"wsus"}) ||
		r.Critical != 1 || r.Security != 1 || r.Other != 1 || r.PolicyName != "Workstations" || !r.Online {
		t.Errorf("device row: %+v", r)
	}
	if code := admin.do("GET", "/api/v1/patches/devices?platform=linux", nil, &devs); code != 200 || len(devs) != 0 {
		t.Errorf("linux filter: %d %d", code, len(devs))
	}
	// Group filter: the device's group (or a dynamic group it is in) shows it, another group not.
	if code := admin.do("GET", fmt.Sprintf("/api/v1/patches/devices?group=%d", d.GroupID), nil, &devs); code != 200 || len(devs) != 1 {
		t.Errorf("group filter: %d %d", code, len(devs))
	}
	if code := admin.do("GET", fmt.Sprintf("/api/v1/patches/devices?group=%d", d.GroupID+1000), nil, &devs); code != 200 || len(devs) != 0 {
		t.Errorf("other group filter: %d %d", code, len(devs))
	}
	if code := admin.do("GET", "/api/v1/patches/devices?group=abc", nil, nil); code != 400 {
		t.Errorf("bad group filter: %d", code)
	}
	var gsum patchSummary
	if code := admin.do("GET", fmt.Sprintf("/api/v1/patches/summary?group=%d", d.GroupID+1000), nil, &gsum); code != 200 || gsum.Stats.Devices != 0 {
		t.Errorf("summary other group: %d %+v", code, gsum.Stats)
	}
	if code := admin.do("GET", fmt.Sprintf("/api/v1/patches/summary?group=%d", d.GroupID), nil, &gsum); code != 200 || gsum.Stats.Devices != 1 {
		t.Errorf("summary group: %d %+v", code, gsum.Stats)
	}

	// Emergency stop: no jobs, the agent hears about it, and it ends again.
	if code := admin.do("PUT", "/api/v1/patches/pause", map[string]any{"days": 40}, nil); code != 400 {
		t.Errorf("pause too long: %d", code)
	}
	var pause pauseView
	if code := admin.do("PUT", "/api/v1/patches/pause", map[string]any{"reason": "bad cumulative update"}, &pause); code != 200 ||
		!pause.Active || pause.Until == nil || pause.Until.Sub(time.Now()) < 6*24*time.Hour {
		t.Fatalf("pause: %d %+v", code, pause)
	}
	waitFor(t, "pause on the agent", func() bool { return !fp.config().PausedUntil.IsZero() })
	var errBody map[string]string
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/patches/install", map[string]any{}, &errBody); code != 409 || errBody["error"] != "updates_paused" {
		t.Errorf("install while paused: %d %v", code, errBody)
	}
	e.srv.patchTick(ctx)
	var runs []store.PatchRun
	if admin.do("GET", "/api/v1/patches/runs?device="+d.ID, nil, &runs); len(runs) != 0 {
		t.Errorf("runs while paused: %+v", runs)
	}
	if code := admin.do("DELETE", "/api/v1/patches/pause", nil, nil); code != 204 {
		t.Fatalf("resume: %d", code)
	}
	waitFor(t, "pause off on the agent", func() bool { return fp.config().PausedUntil.IsZero() })
	if admin.do("GET", "/api/v1/patches/pause", nil, &pause); pause.Active {
		t.Errorf("still paused: %+v", pause)
	}

	// With the Windows Update module off its settings are gone, Linux updates stay.
	if code := admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"windows-update": false}}, nil); code != 200 {
		t.Fatalf("module off: %d", code)
	}
	if code := admin.do("GET", "/api/v1/patches/windows/settings", nil, nil); code != 404 {
		t.Errorf("settings with module off: %d", code)
	}
	if code := admin.do("GET", "/api/v1/patches/devices", nil, &devs); code != 200 || len(devs) != 0 {
		t.Errorf("devices with module off: %d %d", code, len(devs))
	}
	waitFor(t, "Windows Update handed back", func() bool { c := fp.config(); return !c.Managed && !c.MicrosoftUpdate })
}
