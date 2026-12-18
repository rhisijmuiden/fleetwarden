package server

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func TestPilotGate(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	hour := time.Hour
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	p := defaultPatchPolicy()
	p.Rules.UseTestDevices = true
	set := defaultAutoApproval()
	set.MinSuccess, set.WaitHours = 2, 24
	g := &pilotGate{set: set, test: map[string]bool{"t1": true, "t2": true},
		results: map[string]store.PilotResult{
			"passed":  {OK: 2, NthOK: at(-30 * hour), LastOK: at(-30 * hour)},
			"waiting": {OK: 2, NthOK: at(-2 * hour), LastOK: at(-2 * hour)},
			"oneOK":   {OK: 1, NthOK: nil, LastOK: at(-48 * hour)},
			"failed":  {OK: 1, Failed: 1, LastOK: at(-48 * hour)},
			"partial": {OK: 1, LastOK: at(-48 * hour)},
		},
		needed: map[string]bool{"testing": true, "partial": true},
	}
	row := func(id, cat string, seen time.Duration) store.PatchRow {
		return store.PatchRow{UpdateID: id, Category: cat, FirstSeenAt: now.Add(seen)}
	}
	cases := []struct {
		name, device string
		row          store.PatchRow
		want         bool
	}{
		{"test device installs at once (no category delay)", "t1", row("testing", "cumulative", 0), true},
		{"others wait while testing", "x", row("testing", "security", -100*hour), false},
		{"passed and waited", "x", row("passed", "security", 0), true},
		{"passed, still in wait time", "x", row("waiting", "security", 0), false},
		{"every test device that needed it has it", "x", row("oneOK", "security", 0), true},
		{"a test device still needs it", "x", row("partial", "security", 0), false},
		{"failure stops it", "x", row("failed", "security", -1000*hour), false},
		{"fallback after 7 days", "x", row("unknown", "security", -8*24*hour), true},
		{"fallback not yet", "x", row("unknown", "security", -2*24*hour), false},
		{"definitions are not gated", "x", row("testing", "definition", 0), true},
		{"manual decision wins", "x", store.PatchRow{UpdateID: "testing", Category: "security", Decision: "approved"}, true},
		{"feature stays never", "t1", row("testing", "feature", 0), false},
	}
	for _, c := range cases {
		if got, _ := g.approval(p, c.device, c.row, now); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	// Test devices are optional: a policy without them follows its own rules.
	own := p
	own.Rules.UseTestDevices = false
	if got, _ := g.approval(own, "x", row("testing", "security", 0), now); !got {
		t.Error("policy without test devices: security is approved at once")
	}
	if got, _ := g.approval(own, "t1", row("testing", "cumulative", 0), now); !got {
		t.Error("a test device still goes first")
	}
	excl := p
	excl.Rules.Exclusions = []string{"Cumulative"}
	if got, _ := g.approval(excl, "t1", store.PatchRow{UpdateID: "testing", Title: "2026-12 Cumulative Update", Category: "cumulative", FirstSeenAt: now}, now); got {
		t.Error("an excluded update is never approved automatically")
	}
	var none *pilotGate
	if got, _ := none.approval(p, "x", row("a", "cumulative", 0), now); got {
		t.Error("without a gate the category delay applies")
	}
	set.StopOnFailure = false
	g.set = set
	if got, _ := g.approval(p, "x", row("failed", "security", 0), now); !got {
		t.Error("without stop on failure the successful install counts")
	}
}

func TestMissedWindow(t *testing.T) {
	// Every day 20:00-24:00 UTC.
	p := store.PatchPolicy{WindowDays: 127, WindowStart: 20 * 60, WindowMinutes: 240, TimeZone: "UTC"}
	at := func(s string) time.Time {
		v, _ := time.Parse("2006-01-02 15:04", s)
		return v
	}
	ran := at("2026-12-16 20:05")
	cases := []struct {
		name    string
		now     string
		lastRun *time.Time
		want    bool
	}{
		{"morning after a missed window", "2026-12-17 08:00", nil, true},
		{"ran in the window", "2026-12-17 08:00", &ran, false},
		{"window still open", "2026-12-17 21:00", nil, false},
		{"old run", "2026-12-18 08:00", &ran, true},
	}
	for _, c := range cases {
		if got := missedWindow(p, c.lastRun, at(c.now), 72); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	// Only on Mondays; on Friday the Monday window is more than 72 hours ago.
	mon := store.PatchPolicy{WindowDays: 1 << 1, WindowStart: 20 * 60, WindowMinutes: 60, TimeZone: "UTC"}
	if missedWindow(mon, nil, at("2026-12-18 09:00"), 72) {
		t.Error("too long ago")
	}
	if !missedWindow(mon, nil, at("2026-12-15 09:00"), 72) {
		t.Error("Monday window missed, Tuesday morning")
	}
}

func TestValidAutoApproval(t *testing.T) {
	a := defaultAutoApproval()
	if f := validAutoApproval(a); f != "" {
		t.Fatalf("defaults: %s", f)
	}
	a.TestGroups = []int64{1}
	a.Categories = []string{"driver"}
	if f := validAutoApproval(a); f != "categories" {
		t.Errorf("driver category: %q", f)
	}
}

func TestAutoApprovalWithTestDevices(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	pol := allDayPolicy("All day")
	pol["reboot"], pol["notifyUsers"] = "never", false
	pol["rules"] = map[string]any{"useTestDevices": true}
	var pv policyView
	if code := admin.do("POST", "/api/v1/patches/policies", pol, &pv); code != 201 {
		t.Fatalf("create policy: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/groups/1", map[string]any{"name": "Default", "updateRing": 1, "patchPolicyId": pv.ID}, nil); code != 200 {
		t.Fatalf("assign policy: %d", code)
	}
	var lab store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Lab", UpdateRing: 1}, &lab)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	start := func(group int64, host string) (*fakePatches, store.Device) {
		_, info := e.createToken(admin, group)
		a := newTestAgent(t, e, info.Token, host, false)
		fp := &fakePatches{missing: []agentproto.PatchUpdate{{ID: "cu-2026-12", Title: "2026-12 Cumulative Update", Category: "cumulative"}}}
		a.Patches, a.Notify, a.Minute = fp, &fakeNotifier{}, 10*time.Millisecond
		go a.Run(ctx) //nolint:errcheck
		return fp, e.onlineDevice(admin, host)
	}
	testFP, test := start(1, "PC-TEST")
	prodFP, prod := start(1, "PC-PROD")
	_, nopol := start(lab.ID, "PC-NOPOLICY")

	// A new device is scanned right away, also without a patch policy.
	var dp devicePatchesView
	for _, d := range []store.Device{test, prod, nopol} {
		waitFor(t, d.Hostname+" scanned on enrollment", func() bool {
			admin.do("GET", "/api/v1/devices/"+d.ID+"/patches", nil, &dp)
			return dp.ScanAt != nil && len(dp.Updates) == 1
		})
	}

	set := defaultAutoApproval()
	set.WaitHours = 0
	set.TestDevices = []string{test.ID}
	if code := admin.do("PUT", "/api/v1/patches/auto-approval", set, nil); code != 200 {
		t.Fatalf("save auto-approval: %d", code)
	}
	approvedOn := func(d store.Device) bool {
		admin.do("GET", "/api/v1/devices/"+d.ID+"/patches", nil, &dp)
		return len(dp.Updates) == 1 && dp.Updates[0].Approved
	}
	if !approvedOn(test) || !dp.TestDevice {
		t.Errorf("test device: the cumulative update is approved at once: %+v", dp)
	}
	if approvedOn(prod) || dp.TestDevice {
		t.Errorf("other device: waits for the test device: %+v", dp)
	}
	var view autoApprovalView
	if code := admin.do("GET", "/api/v1/patches/auto-approval", nil, &view); code != 200 || len(view.TestDevices) != 1 || len(view.Updates) != 1 || view.Updates[0].State != pilotTesting {
		t.Fatalf("pilot view: %d %+v", code, view)
	}

	// The window is open: only the test device installs.
	e.srv.patchTick(ctx)
	waitFor(t, "test install", func() bool { return len(testFP.installs()) == 1 })
	var runs []store.PatchRun
	waitFor(t, "test job done", func() bool {
		admin.do("GET", "/api/v1/patches/runs?device="+test.ID, nil, &runs)
		return len(runs) == 1 && runs[0].State == agentproto.PatchCompleted
	})
	if len(prodFP.installs()) != 0 {
		t.Fatal("the other device installed before the test")
	}
	waitFor(t, "pilot passed", func() bool {
		admin.do("GET", "/api/v1/patches/auto-approval", nil, &view)
		return len(view.Updates) == 1 && view.Updates[0].State == pilotPassed && view.Updates[0].Released && view.Updates[0].OK == 1
	})
	// Now the rest follows.
	e.srv.patchTick(ctx)
	waitFor(t, "other device installs after the pilot", func() bool { return len(prodFP.installs()) == 1 })
}

func TestCatchUpMissedWindow(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	// A window of 30 minutes that ended a while ago today (or yesterday).
	now := time.Now().UTC()
	startMin := (now.Hour()*60 + now.Minute() - 120 + 1440) % 1440
	pol := allDayPolicy("Short window")
	pol["windowStart"], pol["windowMinutes"], pol["timeZone"], pol["reboot"], pol["notifyUsers"] = startMin, 30, "UTC", "never", false
	var pv policyView
	if code := admin.do("POST", "/api/v1/patches/policies", pol, &pv); code != 201 || pv.WindowOpen {
		t.Fatalf("create policy: %d %+v", code, pv)
	}
	admin.do("PUT", "/api/v1/groups/1", map[string]any{"name": "Default", "updateRing": 1, "patchPolicyId": pv.ID}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-LATE", false)
	fp := &fakePatches{missing: []agentproto.PatchUpdate{{ID: "sec-1", Title: "Security update", Category: "security"}}}
	a.Patches, a.Notify, a.Minute = fp, &fakeNotifier{}, 10*time.Millisecond
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "PC-LATE")
	waitFor(t, "scan", func() bool {
		var dp devicePatchesView
		admin.do("GET", "/api/v1/devices/"+d.ID+"/patches", nil, &dp)
		return dp.ScanAt != nil && len(dp.Updates) == 1
	})
	// The update was first seen after the window: nothing to catch up.
	e.srv.patchTick(ctx)
	time.Sleep(200 * time.Millisecond)
	if len(fp.installs()) != 0 {
		t.Fatal("installed an update that was not approved during the window")
	}
	// Seen before the window: the device catches up.
	pool, err := pgxpool.New(ctx, os.Getenv("FW_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "UPDATE device_patches SET first_seen_at = now() - interval '1 day'"); err != nil {
		t.Fatal(err)
	}
	e.srv.patchTick(ctx)
	waitFor(t, "catch-up install", func() bool { return len(fp.installs()) == 1 })
	var runs []store.PatchRun
	admin.do("GET", "/api/v1/patches/runs?device="+d.ID, nil, &runs)
	if len(runs) != 1 || runs[0].RequestedBy != catchUpBy || runs[0].Trigger != "window" {
		t.Errorf("run: %+v", runs)
	}
	// Off: nothing more.
	set := defaultAutoApproval()
	set.CatchUp = false
	if code := admin.do("PUT", "/api/v1/patches/auto-approval", set, nil); code != 200 {
		t.Fatalf("save: %d", code)
	}
}
