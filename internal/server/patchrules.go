package server

// Patch rules per policy (patch group): the monthly schedule after Patch
// Tuesday, continuous installs outside the window, the weekly restart and
// exclusions. Test devices are an option per policy (autoapproval.go).

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	// scheduleLookDays covers a monthly window (Patch Tuesday + up to 27 days).
	scheduleLookDays   = 62
	maxPatchExclusions = 100
	rebootSlot         = time.Hour // a weekly restart starts within this hour
)

func defaultRules() store.PatchRules {
	return store.PatchRules{
		Schedule: store.ScheduleWeekly, Continuous: true, ContinuousCategories: []string{agentproto.CategoryDefinition},
		RebootUpdates: store.RebootUpdatesWindow, RebootDay: 3, RebootTime: 22 * 60, Exclusions: []string{},
	}
}

// validPatchRules cleans the rules and names the first bad field, or "".
func validPatchRules(r *store.PatchRules) string {
	if r.Schedule == "" {
		r.Schedule = store.ScheduleWeekly
	}
	if r.RebootUpdates == "" {
		r.RebootUpdates = store.RebootUpdatesWindow
	}
	if r.ContinuousCategories == nil {
		r.ContinuousCategories = []string{}
	}
	slices.Sort(r.ContinuousCategories)
	r.ContinuousCategories = slices.Compact(r.ContinuousCategories)
	ex := make([]string, 0, len(r.Exclusions))
	for _, e := range r.Exclusions {
		if e = cleanText(e, 200); e != "" && !slices.Contains(ex, e) {
			ex = append(ex, e)
		}
	}
	r.Exclusions = ex
	switch {
	case r.Schedule != store.ScheduleWeekly && r.Schedule != store.SchedulePatchTuesday:
		return "invalid_patch_schedule"
	case r.PatchTuesdayOffset < 0 || r.PatchTuesdayOffset > 27:
		return "invalid_patch_schedule"
	case r.RebootUpdates != store.RebootUpdatesWindow && r.RebootUpdates != store.RebootUpdatesInstall && r.RebootUpdates != store.RebootUpdatesImmediate:
		return "invalid_patch_rules"
	case r.RebootDay < 0 || r.RebootDay > 6 || r.RebootTime < 0 || r.RebootTime > 1439:
		return "invalid_patch_rules"
	case len(r.Exclusions) > maxPatchExclusions:
		return "invalid_patch_exclusions"
	}
	for _, c := range r.ContinuousCategories {
		// Drivers go through the repository; feature updates always need a restart.
		if !agentproto.ValidCategory(c) || c == agentproto.CategoryDriver || c == agentproto.CategoryFeature {
			return "invalid_patch_rules"
		}
	}
	for _, e := range r.Exclusions {
		if _, err := path.Match(strings.ToLower(e), ""); err != nil {
			return "invalid_patch_exclusions"
		}
	}
	return ""
}

// patchTuesday returns the second Tuesday of a month.
func patchTuesday(year int, month time.Month, loc *time.Location) time.Time {
	first := time.Date(year, month, 1, 0, 0, 0, 0, loc)
	offset := (int(time.Tuesday) - int(first.Weekday()) + 7) % 7
	return first.AddDate(0, 0, offset+7)
}

// windowDay reports whether a window starts on the day of t (in the
// policy's time zone).
func windowDay(p store.PatchPolicy, t time.Time) bool {
	if p.Rules.Schedule != store.SchedulePatchTuesday {
		return p.WindowDays&(1<<int(t.Weekday())) != 0
	}
	// The offset can push the window into the next month.
	for _, m := range []int{0, -1} {
		ref := time.Date(t.Year(), t.Month()+time.Month(m), 1, 0, 0, 0, 0, t.Location())
		day := patchTuesday(ref.Year(), ref.Month(), t.Location()).AddDate(0, 0, p.Rules.PatchTuesdayOffset)
		if day.Year() == t.Year() && day.YearDay() == t.YearDay() {
			return true
		}
	}
	return false
}

// patchExcluded reports whether an exclusion pattern matches the update's title,
// KB or id (the package name on Linux). Patterns are case-insensitive; *
// and ? are wildcards, and a pattern without them matches part of the text.
func patchExcluded(r store.PatchRules, row store.PatchRow) bool {
	if len(r.Exclusions) == 0 {
		return false
	}
	fields := []string{strings.ToLower(row.Title), strings.ToLower(row.KB), strings.ToLower(row.UpdateID)}
	if row.KB != "" && !strings.HasPrefix(fields[1], "kb") {
		fields = append(fields, "kb"+fields[1])
	}
	for _, e := range r.Exclusions {
		e = strings.ToLower(e)
		wild := strings.ContainsAny(e, "*?[")
		for _, f := range fields {
			if f == "" {
				continue
			}
			if wild {
				if ok, _ := path.Match(e, f); ok {
					return true
				}
			} else if strings.Contains(f, e) {
				return true
			}
		}
	}
	return false
}

// rebootSlotStart returns the start of this week's restart slot when now
// falls inside it.
func rebootSlotStart(p store.PatchPolicy, now time.Time) (time.Time, bool) {
	loc := policyLocation(p)
	t := now.In(loc)
	for back := 0; back <= 1; back++ {
		start := time.Date(t.Year(), t.Month(), t.Day()-back, p.Rules.RebootTime/60, p.Rules.RebootTime%60, 0, 0, loc)
		if int(start.Weekday()) == p.Rules.RebootDay && !t.Before(start) && t.Before(start.Add(rebootSlot)) {
			return start, true
		}
	}
	return time.Time{}, false
}

// nextReboot returns the next weekly restart of a policy, or nil.
func nextReboot(p store.PatchPolicy, now time.Time) *time.Time {
	if !p.Rules.ScheduledReboot {
		return nil
	}
	loc := policyLocation(p)
	t := now.In(loc)
	for d := 0; d <= 7; d++ {
		at := time.Date(t.Year(), t.Month(), t.Day()+d, p.Rules.RebootTime/60, p.Rules.RebootTime%60, 0, 0, loc)
		if int(at.Weekday()) == p.Rules.RebootDay && at.After(t) {
			return &at
		}
	}
	return nil
}

// continuousUpdates picks the approved updates a device may install outside
// the window, and whether one of them needs a restart.
func continuousUpdates(p store.PatchPolicy, gate *pilotGate, deviceID string, rows []store.PatchRow, now time.Time) ([]string, bool) {
	r := p.Rules
	var ids []string
	restart := false
	for _, row := range rows {
		if !slices.Contains(r.ContinuousCategories, row.Category) {
			continue
		}
		if ok, _ := gate.approval(p, deviceID, row, now); !ok {
			continue
		}
		if row.Reboot {
			if r.RebootUpdates == store.RebootUpdatesWindow {
				continue
			}
			restart = true
		}
		ids = append(ids, row.UpdateID)
	}
	slices.Sort(ids)
	return ids, restart
}

// patchOutsideWindow starts the jobs a policy allows outside its window: the
// weekly restart of devices that wait for one, and continuous installs. It
// reports whether a job started.
func (s *Server) patchOutsideWindow(ctx context.Context, d store.PatchDevice, pol *store.PatchPolicy, gate *pilotGate, now time.Time) bool {
	r := pol.Rules
	if d.Cluster != "" {
		if busy, err := s.st.ClusterBusy(ctx, d.Cluster, d.ID); err != nil || busy {
			return false
		}
	}
	if r.ScheduledReboot && d.RebootPending {
		if slot, ok := rebootSlotStart(*pol, now); ok && (d.LastRebootRunAt == nil || d.LastRebootRunAt.Before(slot)) {
			p := *pol
			if p.Reboot == agentproto.RebootNever {
				p.Reboot = agentproto.RebootAutomatic // the restart is what was planned
			}
			_, err := s.startPatchRun(ctx, d.ID, &p, nil, nil, "reboot", "schedule")
			return err == nil
		}
	}
	// One continuous job per scan: a failed update is tried again after the
	// next scan, not every minute.
	if !r.Continuous || d.ScanAt == nil || (d.LastContinuousAt != nil && !d.LastContinuousAt.Before(*d.ScanAt)) {
		return false
	}
	rows, err := s.st.DevicePatches(ctx, d.ID)
	if err != nil {
		return false
	}
	ids, restart := continuousUpdates(*pol, gate, d.ID, rows, now)
	if len(ids) == 0 {
		return false
	}
	p := *pol
	// Continuous installs run in the background: no progress screen or lock.
	p.UserScreen.Screen, p.UserScreen.Lock = agentproto.ScreenOff, agentproto.LockNever
	if !(restart && r.RebootUpdates == store.RebootUpdatesImmediate) {
		// The restart waits for the weekly restart or the next window.
		p.Reboot = agentproto.RebootNever
	}
	_, err = s.startPatchRun(ctx, d.ID, &p, ids, nil, "continuous", "")
	return err == nil
}
