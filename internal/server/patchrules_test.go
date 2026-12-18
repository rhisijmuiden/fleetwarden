package server

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func TestPatchTuesdaySchedule(t *testing.T) {
	utc := time.UTC
	for _, c := range []struct {
		year  int
		month time.Month
		want  int
	}{{2026, time.December, 8}, {2027, time.January, 12}, {2026, time.September, 8}, {2027, time.June, 8}} {
		if got := patchTuesday(c.year, c.month, utc); got.Day() != c.want || got.Weekday() != time.Tuesday {
			t.Errorf("%d-%d: %v", c.year, c.month, got)
		}
	}
	// Two days after Patch Tuesday, 22:00-02:00.
	p := store.PatchPolicy{WindowStart: 22 * 60, WindowMinutes: 240, TimeZone: "UTC",
		Rules: store.PatchRules{Schedule: store.SchedulePatchTuesday, PatchTuesdayOffset: 2}}
	at := func(s string) time.Time {
		v, _ := time.Parse("2006-01-02 15:04", s)
		return v
	}
	if next := nextWindow(p, at("2026-12-01 10:00")); next == nil || !next.Equal(at("2026-12-10 22:00")) {
		t.Errorf("next window: %v", next)
	}
	if next := nextWindow(p, at("2026-12-11 10:00")); next == nil || !next.Equal(at("2027-01-14 22:00")) {
		t.Errorf("next window after December: %v", next)
	}
	if start, open := windowOpen(p, at("2026-12-11 01:00")); !open || !start.Equal(at("2026-12-10 22:00")) {
		t.Errorf("open past midnight: %v %v", start, open)
	}
	if _, open := windowOpen(p, at("2026-12-17 23:00")); open {
		t.Error("only once a month")
	}
	if last := lastWindowStart(p, at("2026-12-20 10:00")); last == nil || !last.Equal(at("2026-12-10 22:00")) {
		t.Errorf("last window: %v", last)
	}
	// An offset that runs into the next month.
	late := p
	late.Rules.PatchTuesdayOffset = 25
	if next := nextWindow(late, at("2026-12-20 10:00")); next == nil || !next.Equal(at("2027-01-02 22:00")) {
		t.Errorf("offset into the next month: %v", next)
	}
}

func TestPatchExclusionsAndRules(t *testing.T) {
	r := store.PatchRules{Exclusions: []string{"Visual C++", "KB5034441", "nginx*"}}
	for _, c := range []struct {
		row  store.PatchRow
		want bool
	}{
		{store.PatchRow{Title: "Microsoft Visual C++ 2015 Redistributable"}, true},
		{store.PatchRow{Title: "Windows Recovery Environment", KB: "5034441"}, true},
		{store.PatchRow{UpdateID: "nginx-common"}, true},
		{store.PatchRow{UpdateID: "openssl", Title: "openssl"}, false},
	} {
		if got := patchExcluded(r, c.row); got != c.want {
			t.Errorf("%+v: %v", c.row, got)
		}
	}
	ok := defaultRules()
	if f := validPatchRules(&ok); f != "" {
		t.Fatalf("defaults: %s", f)
	}
	for _, bad := range []store.PatchRules{
		{Schedule: "monthly"},
		{Schedule: store.SchedulePatchTuesday, PatchTuesdayOffset: 30},
		{ContinuousCategories: []string{agentproto.CategoryFeature}},
		{RebootUpdates: "later"},
		{RebootDay: 7},
		{Exclusions: []string{"[bad"}},
	} {
		if f := validPatchRules(&bad); f == "" {
			t.Errorf("accepted %+v", bad)
		}
	}
	// Continuous picks: approved, in a continuous category, restarts per rule.
	now := time.Now()
	p := defaultPatchPolicy()
	p.Rules.ContinuousCategories = []string{agentproto.CategoryDefinition, agentproto.CategorySecurity}
	rows := []store.PatchRow{
		{UpdateID: "def", Category: "definition", FirstSeenAt: now},
		{UpdateID: "sec", Category: "security", Reboot: true, FirstSeenAt: now},
		{UpdateID: "cu", Category: "cumulative", FirstSeenAt: now.Add(-30 * 24 * time.Hour)},
		{UpdateID: "declined", Category: "definition", Decision: "declined", FirstSeenAt: now},
	}
	if ids, restart := continuousUpdates(p, nil, "d", rows, now); !slices.Equal(ids, []string{"def"}) || restart {
		t.Errorf("restart updates wait for the window: %v %v", ids, restart)
	}
	p.Rules.RebootUpdates = store.RebootUpdatesInstall
	if ids, restart := continuousUpdates(p, nil, "d", rows, now); !slices.Equal(ids, []string{"def", "sec"}) || !restart {
		t.Errorf("install now: %v %v", ids, restart)
	}
}

func TestContinuousInstallAndScheduledReboot(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	now := time.Now().UTC()
	pol := allDayPolicy("Workstations")
	// No window at all: everything here happens outside it.
	pol["windowDays"], pol["timeZone"], pol["reboot"], pol["notifyUsers"] = 0, "UTC", "automatic", false
	rules := map[string]any{"continuous": true, "continuousCategories": []string{"definition", "security"}, "rebootUpdates": "window",
		"scheduledReboot": true, "rebootDay": int(now.Add(-48 * time.Hour).Weekday()), "rebootTime": 0}
	pol["rules"] = rules
	var pv policyView
	if code := admin.do("POST", "/api/v1/patches/policies", pol, &pv); code != 201 || pv.NextReboot == nil {
		t.Fatalf("create policy: %d %+v", code, pv)
	}
	admin.do("PUT", "/api/v1/groups/1", map[string]any{"name": "Default", "updateRing": 1, "patchPolicyId": pv.ID}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-CONT", false)
	fp := &fakePatches{missing: []agentproto.PatchUpdate{
		{ID: "def-1", Title: "Defender definitions", Category: "definition"},
		{ID: "sec-1", Title: "Security update", Category: "security", RebootRequired: true},
		{ID: "cu-1", Title: "Cumulative update", Category: "cumulative"},
	}}
	a.Patches, a.Notify, a.Minute = fp, &fakeNotifier{}, 10*time.Millisecond
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "PC-CONT")
	var dp devicePatchesView
	waitFor(t, "scan", func() bool {
		admin.do("GET", "/api/v1/devices/"+d.ID+"/patches", nil, &dp)
		return dp.ScanAt != nil && len(dp.Updates) == 3
	})
	runs := func() []store.PatchRun {
		var out []store.PatchRun
		admin.do("GET", "/api/v1/patches/runs?device="+d.ID, nil, &out)
		return out
	}
	done := func(n int) func() bool {
		return func() bool {
			r := runs()
			return len(r) == n && r[0].FinishedAt != nil
		}
	}
	rescan := func() {
		before := *dp.ScanAt
		admin.do("POST", "/api/v1/devices/"+d.ID+"/patches/scan", nil, nil)
		waitFor(t, "rescan", func() bool {
			admin.do("GET", "/api/v1/devices/"+d.ID+"/patches", nil, &dp)
			return dp.ScanAt != nil && dp.ScanAt.After(before)
		})
	}

	// Outside the window only the definitions install; the security update
	// needs a restart and waits.
	e.srv.patchTick(ctx)
	waitFor(t, "continuous install", func() bool { return len(fp.installs()) == 1 })
	if got := fp.installs()[0]; !slices.Equal(got, []string{"def-1"}) {
		t.Fatalf("installed %v", got)
	}
	waitFor(t, "continuous job done", done(1))
	if r := runs()[0]; r.Trigger != "continuous" {
		t.Errorf("trigger %q", r.Trigger)
	}
	// Without a new scan nothing starts again.
	e.srv.patchTick(ctx)
	time.Sleep(200 * time.Millisecond)
	if len(runs()) != 1 {
		t.Fatal("a second continuous job before the next scan")
	}

	// Install now, restart later: the security update installs without a restart.
	rules["rebootUpdates"] = "install"
	if code := admin.do("PUT", "/api/v1/patches/policies/"+itoa(pv.ID), pol, nil); code != 200 {
		t.Fatalf("update policy: %d", code)
	}
	rescan()
	e.srv.patchTick(ctx)
	waitFor(t, "security install", func() bool { return len(fp.installs()) == 2 })
	if got := fp.installs()[1]; !slices.Equal(got, []string{"sec-1"}) {
		t.Fatalf("installed %v", got)
	}
	waitFor(t, "second job done", done(2))
	if fp.reboots != 0 {
		t.Fatal("restarted outside the scheduled restart")
	}

	// The weekly restart: now inside the slot.
	rules["rebootDay"], rules["rebootTime"] = int(time.Now().UTC().Weekday()), time.Now().UTC().Hour()*60
	if code := admin.do("PUT", "/api/v1/patches/policies/"+itoa(pv.ID), pol, nil); code != 200 {
		t.Fatalf("update policy: %d", code)
	}
	rescan()
	if !dp.RebootPending {
		t.Fatalf("restart pending: %+v", dp)
	}
	e.srv.patchTick(ctx)
	waitFor(t, "scheduled restart", func() bool {
		r := runs()
		return len(r) == 3 && r[0].Trigger == "reboot"
	})
	waitFor(t, "restarted", func() bool {
		fp.mu.Lock()
		defer fp.mu.Unlock()
		return fp.reboots == 1
	})
	if len(fp.installs()) != 2 {
		t.Error("the restart job installs nothing")
	}
}
