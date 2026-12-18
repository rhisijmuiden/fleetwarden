package server

// Optional test devices for auto-approval. Test devices (named directly or
// through a group) get the automatically approved updates right away; the
// devices whose policy has "wait for test devices" on get an update once enough test devices installed it without
// errors and the wait time passed. An update no test device needs follows
// after a fallback period. The same settings hold "catch up": a device that
// was off during its maintenance window installs once it is online again.

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const keyAutoApproval = "auto-approval"

const maxTestDevices = 500

type autoApprovalSettings struct {
	Enabled       bool     `json:"enabled"` // no longer used: each policy chooses (rules.useTestDevices)
	TestDevices   []string `json:"testDevices"`
	TestGroups    []int64  `json:"testGroups"`
	Categories    []string `json:"categories"`    // the categories the test devices gate
	MinSuccess    int      `json:"minSuccess"`    // successful test installs needed
	WaitHours     int      `json:"waitHours"`     // after that, before the rest follows
	StopOnFailure bool     `json:"stopOnFailure"` // a failed test install holds the update
	FallbackDays  int      `json:"fallbackDays"`  // an update no test device needs follows after this (0 = never)
	CatchUp       bool     `json:"catchUp"`       // devices that missed their window install when back online
	CatchUpHours  int      `json:"catchUpHours"`  // how long after a missed window
}

func defaultAutoApproval() autoApprovalSettings {
	return autoApprovalSettings{
		TestDevices: []string{}, TestGroups: []int64{},
		Categories: []string{agentproto.CategorySecurity, agentproto.CategoryCritical, agentproto.CategoryCumulative, agentproto.CategoryOther},
		MinSuccess: 1, WaitHours: 24, StopOnFailure: true, FallbackDays: 7, CatchUp: true, CatchUpHours: 72,
	}
}

func (a autoApprovalSettings) normalized() autoApprovalSettings {
	if a.TestDevices == nil {
		a.TestDevices = []string{}
	}
	if a.TestGroups == nil {
		a.TestGroups = []int64{}
	}
	if a.Categories == nil {
		a.Categories = []string{}
	}
	slices.Sort(a.TestDevices)
	a.TestDevices = slices.Compact(a.TestDevices)
	slices.Sort(a.TestGroups)
	a.TestGroups = slices.Compact(a.TestGroups)
	slices.Sort(a.Categories)
	a.Categories = slices.Compact(a.Categories)
	return a
}

// validAutoApproval names the first bad field, or "".
func validAutoApproval(a autoApprovalSettings) string {
	switch {
	case len(a.TestDevices) > maxTestDevices || len(a.TestGroups) > 200:
		return "test_devices"
	case a.MinSuccess < 1 || a.MinSuccess > 100:
		return "min_success"
	case a.WaitHours < 0 || a.WaitHours > 30*24:
		return "wait_hours"
	case a.FallbackDays < 0 || a.FallbackDays > 90:
		return "fallback_days"
	case a.CatchUpHours < 1 || a.CatchUpHours > 14*24:
		return "catch_up_hours"
	}
	for _, id := range a.TestDevices {
		if id == "" || len(id) > 64 {
			return "test_devices"
		}
	}
	for _, c := range a.Categories {
		if !agentproto.ValidCategory(c) || c == agentproto.CategoryDriver {
			return "categories"
		}
	}
	return ""
}

func (s *Server) loadAutoApproval(ctx context.Context) autoApprovalSettings {
	a := defaultAutoApproval()
	if s.st != nil {
		_ = s.st.GetSetting(ctx, keyAutoApproval, &a)
	}
	return a.normalized()
}

// pilotGate decides auto-approval with test devices for one pass.
type pilotGate struct {
	set     autoApprovalSettings
	test    map[string]bool
	results map[string]store.PilotResult
	needed  map[string]bool // missing on a test device now
}

// loadPilotGate returns nil when there are no test devices. Test devices are
// optional: only policies with "wait for test devices" use them.
func (s *Server) loadPilotGate(ctx context.Context) *pilotGate {
	set := s.loadAutoApproval(ctx)
	if len(set.TestDevices) == 0 && len(set.TestGroups) == 0 {
		return nil
	}
	devs, err := s.st.TestDevices(ctx, set.TestDevices, set.TestGroups)
	if err != nil {
		s.log.Warn("auto-approval: test devices", "err", err)
		return &pilotGate{set: set, test: map[string]bool{}} // holds everything back, safe
	}
	g := &pilotGate{set: set, test: make(map[string]bool, len(devs))}
	ids := make([]string, 0, len(devs))
	for _, d := range devs {
		g.test[d.ID] = true
		ids = append(ids, d.ID)
	}
	if g.results, err = s.st.PilotResults(ctx, ids, set.MinSuccess); err != nil {
		s.log.Warn("auto-approval: results", "err", err)
		g.results = map[string]store.PilotResult{}
	}
	if g.needed, err = s.st.MissingOn(ctx, ids); err != nil {
		s.log.Warn("auto-approval: test scans", "err", err)
		g.needed = map[string]bool{}
	}
	return g
}

// gates reports whether the test devices decide about this update.
func (g *pilotGate) gates(p store.PatchPolicy, row store.PatchRow) bool {
	return g != nil && row.Decision == "" && slices.Contains(g.set.Categories, row.Category) &&
		approvalRule(p, row.Category).Mode == store.ApproveAuto && !patchExcluded(p.Rules, row)
}

// Pilot states of an update.
const (
	pilotTesting  = "testing"   // test devices still have to install it
	pilotFailed   = "failed"    // it failed on a test device
	pilotPassed   = "passed"    // the rest may install it from releaseAt
	pilotFallback = "fallback"  // no test device needs it; the rest follows after the fallback period
	pilotNoTest   = "notNeeded" // no test device needs it and there is no fallback
)

// status works out the pilot state and from when the other devices may
// install the update.
func (g *pilotGate) status(updateID string, firstSeen time.Time) (string, *time.Time) {
	r := g.results[updateID]
	if g.set.StopOnFailure && r.Failed > 0 {
		return pilotFailed, nil
	}
	wait := time.Duration(g.set.WaitHours) * time.Hour
	switch {
	case r.NthOK != nil && r.OK >= g.set.MinSuccess:
		at := r.NthOK.Add(wait)
		return pilotPassed, &at
	case r.OK > 0 && !g.needed[updateID] && r.LastOK != nil:
		// Every test device that needed it has it, even if fewer than asked.
		at := r.LastOK.Add(wait)
		return pilotPassed, &at
	case g.needed[updateID]:
		return pilotTesting, nil
	case g.set.FallbackDays > 0:
		at := firstSeen.Add(time.Duration(g.set.FallbackDays) * 24 * time.Hour)
		return pilotFallback, &at
	}
	return pilotNoTest, nil
}

// approval is approval() with the test devices: they install the updates of
// the gated categories at once, the other devices after the pilot.
func (g *pilotGate) approval(p store.PatchPolicy, deviceID string, row store.PatchRow, now time.Time) (bool, *time.Time) {
	if !g.gates(p, row) {
		return approval(p, row, now)
	}
	if g.test[deviceID] {
		return true, nil
	}
	if !p.Rules.UseTestDevices {
		return approval(p, row, now)
	}
	_, at := g.status(row.UpdateID, row.FirstSeenAt)
	if at == nil {
		return false, nil
	}
	return !now.Before(*at), at
}

// ---- catch up ----

// lastWindowStart returns the start of the most recent window that began
// before now (an open window included).
func lastWindowStart(p store.PatchPolicy, now time.Time) *time.Time {
	loc := policyLocation(p)
	t := now.In(loc)
	for back := 0; back <= scheduleLookDays; back++ {
		start := time.Date(t.Year(), t.Month(), t.Day()-back, p.WindowStart/60, p.WindowStart%60, 0, 0, loc)
		if windowDay(p, start) && !start.After(t) {
			return &start
		}
	}
	return nil
}

// missedWindow reports whether a device missed the last window of its
// policy (no window job since it started) and that window ended less than
// hours ago.
func missedWindow(p store.PatchPolicy, lastRun *time.Time, now time.Time, hours int) bool {
	start := lastWindowStart(p, now)
	if start == nil {
		return false
	}
	end := start.Add(time.Duration(p.WindowMinutes) * time.Minute)
	if now.Before(end) || now.Sub(end) > time.Duration(hours)*time.Hour {
		return false
	}
	return lastRun == nil || lastRun.Before(*start)
}

// ---- API ----

func (s *Server) autoApprovalRoutes(mux *http.ServeMux) {
	view := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermDevicesView, 0, h) }
	manage := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermPatchesManage, 0, h) }
	mux.Handle("GET /api/v1/patches/auto-approval", view(s.handleGetAutoApproval))
	mux.Handle("PUT /api/v1/patches/auto-approval", manage(s.handlePutAutoApproval))
}

type pilotUpdate struct {
	UpdateID   string     `json:"updateId"`
	Title      string     `json:"title"`
	KB         string     `json:"kb"`
	Category   string     `json:"category"`
	Platform   string     `json:"platform"`
	Devices    int        `json:"devices"`
	FirstSeen  time.Time  `json:"firstSeenAt"`
	State      string     `json:"state"`
	OK         int        `json:"ok"`
	Failed     int        `json:"failed"`
	ReleaseAt  *time.Time `json:"releaseAt"`
	Released   bool       `json:"released"`
	TestNeeded bool       `json:"testNeeded"`
}

type autoApprovalView struct {
	Settings    autoApprovalSettings  `json:"settings"`
	TestDevices []store.TestDeviceRow `json:"testDevices"`
	Updates     []pilotUpdate         `json:"updates"`
}

func (s *Server) handleGetAutoApproval(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	set := s.loadAutoApproval(ctx)
	out := autoApprovalView{Settings: set, TestDevices: []store.TestDeviceRow{}, Updates: []pilotUpdate{}}
	devs, err := s.st.TestDevices(ctx, set.TestDevices, set.TestGroups)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	sc := s.scope(r)
	for _, d := range devs {
		if sc.Allows(d.GroupID) {
			out.TestDevices = append(out.TestDevices, d)
		}
	}
	// The pilot is worked out even while off, so the page shows what would happen.
	g := &pilotGate{set: set, test: map[string]bool{}}
	ids := make([]string, 0, len(devs))
	for _, d := range devs {
		g.test[d.ID] = true
		ids = append(ids, d.ID)
	}
	if g.results, err = s.st.PilotResults(ctx, ids, set.MinSuccess); err != nil {
		s.internalError(w, r, err)
		return
	}
	if g.needed, err = s.st.MissingOn(ctx, ids); err != nil {
		s.internalError(w, r, err)
		return
	}
	list, err := s.st.ListUpdates(ctx, store.UpdateQuery{Scope: sc, Decision: "none"})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	now := s.now()
	for _, u := range list {
		if !slices.Contains(set.Categories, u.Category) {
			continue
		}
		state, at := g.status(u.UpdateID, u.FirstSeen)
		res := g.results[u.UpdateID]
		out.Updates = append(out.Updates, pilotUpdate{UpdateID: u.UpdateID, Title: u.Title, KB: u.KB, Category: u.Category, Platform: u.Platform,
			Devices: u.Devices, FirstSeen: u.FirstSeen, State: state, OK: res.OK, Failed: res.Failed, ReleaseAt: at,
			Released: at != nil && !now.Before(*at), TestNeeded: g.needed[u.UpdateID]})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutAutoApproval(w http.ResponseWriter, r *http.Request) {
	var req autoApprovalSettings
	if !decode(w, r, &req) {
		return
	}
	req = req.normalized()
	if f := validAutoApproval(req); f != "" {
		apiError(w, http.StatusBadRequest, "invalid_"+f)
		return
	}
	for _, id := range req.TestGroups {
		if _, err := s.st.GroupByID(r.Context(), id); err != nil {
			apiError(w, http.StatusBadRequest, "invalid_test_devices")
			return
		}
	}
	// The settings decide for every device, so only who sees all may change them.
	if !s.rulesAllowed(w, r) {
		return
	}
	if err := s.st.PutSetting(r.Context(), keyAutoApproval, req); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "settings.auto-approval", "", true, map[string]any{"enabled": req.Enabled, "testDevices": len(req.TestDevices),
		"testGroups": req.TestGroups, "categories": req.Categories, "minSuccess": req.MinSuccess, "waitHours": req.WaitHours,
		"stopOnFailure": req.StopOnFailure, "fallbackDays": req.FallbackDays, "catchUp": req.CatchUp, "catchUpHours": req.CatchUpHours})
	writeJSON(w, http.StatusOK, req)
}
