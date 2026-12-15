package server

// Dynamic group membership. A device keeps one static group and is also a
// member of every dynamic group whose rules it matches. The evaluator works
// out the memberships in Go and stores them in devices.group_ids:
//   - for one device after its inventory, an address change, enrollment or a
//     move (queued, a couple of seconds later);
//   - for all devices after a dynamic group was created, changed or deleted
//     (debounced) and every 15 minutes as a safety net.
// Devices whose groups changed get their configurations again and the
// changes go to the audit log.

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/grouprules"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	membershipDebounce = 2 * time.Second
	membershipSweep    = 15 * time.Minute
	// At most this many device changes are listed in one audit entry.
	membershipAuditMax = 200
	// Devices written per statement, so a sweep never holds the row locks
	// of the whole fleet at once.
	membershipBatch = 1000
)

type groupEvalState struct {
	mu        sync.Mutex
	pending   map[string]struct{}
	all       bool
	scheduled bool
	running   bool
	lastSweep time.Time
}

// queueMembership recomputes the dynamic groups of devices soon.
func (s *Server) queueMembership(ids ...string) {
	if len(ids) == 0 {
		return
	}
	e := &s.groupEval
	e.mu.Lock()
	if e.pending == nil {
		e.pending = map[string]struct{}{}
	}
	for _, id := range ids {
		e.pending[id] = struct{}{}
	}
	s.scheduleMembershipLocked()
	e.mu.Unlock()
}

// queueAllMemberships recomputes the dynamic groups of every device soon.
func (s *Server) queueAllMemberships() {
	e := &s.groupEval
	e.mu.Lock()
	e.all = true
	s.scheduleMembershipLocked()
	e.mu.Unlock()
}

func (s *Server) scheduleMembershipLocked() {
	e := &s.groupEval
	if e.scheduled || e.running || s.bgCtx == nil || s.bgCtx.Err() != nil {
		return
	}
	e.scheduled = true
	s.bgWG.Add(1)
	time.AfterFunc(membershipDebounce, func() {
		defer s.bgWG.Done()
		s.runQueuedMemberships()
	})
}

func (s *Server) runQueuedMemberships() {
	e := &s.groupEval
	e.mu.Lock()
	e.scheduled = false
	all, pending := e.all, e.pending
	e.all, e.pending, e.running = false, nil, true
	e.mu.Unlock()

	ctx, cancel := context.WithTimeout(s.bgCtx, 5*time.Minute)
	var err error
	switch {
	case all:
		_, err = s.recomputeMemberships(ctx, nil)
	case len(pending) > 0:
		ids := make([]string, 0, len(pending))
		for id := range pending {
			ids = append(ids, id)
		}
		_, err = s.recomputeMemberships(ctx, ids)
	}
	cancel()
	if err != nil && !canceled(err) {
		s.log.Warn("dynamic groups", "err", err)
	}

	e.mu.Lock()
	e.running = false
	if all {
		e.lastSweep = s.now()
	}
	if e.all || len(e.pending) > 0 {
		s.scheduleMembershipLocked()
	}
	e.mu.Unlock()
}

// membershipSweepTick recomputes all memberships every 15 minutes (called
// every minute by the workers).
func (s *Server) membershipSweepTick() {
	e := &s.groupEval
	e.mu.Lock()
	due := s.now().Sub(e.lastSweep) >= membershipSweep
	if due {
		e.lastSweep = s.now()
	}
	e.mu.Unlock()
	if due {
		s.queueAllMemberships()
	}
}

// compiledGroup is a dynamic group with its compiled rules.
type compiledGroup struct {
	store.DynamicGroup
	rules *grouprules.Compiled
}

func (s *Server) compiledDynamicGroups(ctx context.Context) ([]compiledGroup, error) {
	groups, err := s.st.DynamicGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]compiledGroup, 0, len(groups))
	for _, g := range groups {
		c, err := grouprules.Compile(g.Rules)
		if err != nil {
			// Rules are checked when saved; a group that no longer
			// compiles has no members.
			s.log.Warn("dynamic group rules", "group", g.Name, "err", err)
			c = nil
		}
		out = append(out, compiledGroup{DynamicGroup: g, rules: c})
	}
	return out, nil
}

// membershipFor works out the dynamic groups of a device and the patch
// policy they give it: that of the matching group with the lowest
// rule_priority (then lowest id) that has one.
func membershipFor(groups []compiledGroup, f store.GroupFacts) store.Membership {
	m := store.Membership{DeviceID: f.ID, Dynamic: []int64{}}
	var best *compiledGroup
	for i := range groups {
		g := &groups[i]
		if g.rules == nil || !g.rules.Match(f.Facts) {
			continue
		}
		m.Dynamic = append(m.Dynamic, g.ID)
		if g.PatchPolicy != nil && (best == nil || g.RulePriority < best.RulePriority || (g.RulePriority == best.RulePriority && g.ID < best.ID)) {
			best = g
		}
	}
	if best != nil {
		m.PatchOverride = best.PatchPolicy
	}
	return m
}

// recomputeMemberships evaluates the rules for the given devices (nil: all
// devices), stores the result and handles the devices whose groups changed.
func (s *Server) recomputeMemberships(ctx context.Context, ids []string) ([]store.MembershipChange, error) {
	groups, err := s.compiledDynamicGroups(ctx)
	if err != nil {
		return nil, err
	}
	facts, err := s.st.DeviceGroupFacts(ctx, store.Scope{All: true}, ids)
	if err != nil {
		return nil, err
	}
	// Only devices whose groups or patch policy differ from what is stored
	// are written, so a sweep that changes nothing locks no rows. The store
	// checks again under the row lock.
	var ms []store.Membership
	for _, f := range facts {
		if m := membershipFor(groups, f); membershipDiffers(f, m) {
			ms = append(ms, m)
		}
	}
	changes := []store.MembershipChange{}
	for chunk := range slices.Chunk(ms, membershipBatch) {
		c, err := s.st.SetDynamicMemberships(ctx, chunk)
		if err != nil {
			return nil, err
		}
		changes = append(changes, c...)
	}
	s.membershipChanged(ctx, groups, changes)
	return changes, nil
}

// membershipDiffers reports whether the outcome of the rules differs from
// the stored group_ids and patch policy override of a device.
func membershipDiffers(f store.GroupFacts, m store.Membership) bool {
	if (f.PatchOverride == nil) != (m.PatchOverride == nil) || (f.PatchOverride != nil && *f.PatchOverride != *m.PatchOverride) {
		return true
	}
	return !store.SameGroups(f.GroupIDs, append(slices.Clone(m.Dynamic), f.GroupID))
}

// membershipChanged sends new configurations to devices whose groups
// changed and writes one audit entry for the run.
func (s *Server) membershipChanged(ctx context.Context, groups []compiledGroup, changes []store.MembershipChange) {
	names := map[int64]string{}
	for _, g := range groups {
		names[g.ID] = g.Name
	}
	name := func(id int64) string {
		if n, ok := names[id]; ok {
			return n
		}
		return "#" + strconv.FormatInt(id, 10)
	}
	var moved []string
	var details []map[string]any
	for _, c := range changes {
		var added, removed []string
		for _, id := range c.New {
			if !slices.Contains(c.Old, id) {
				added = append(added, name(id))
			}
		}
		for _, id := range c.Old {
			if !slices.Contains(c.New, id) {
				removed = append(removed, name(id))
			}
		}
		if len(added) == 0 && len(removed) == 0 {
			continue // only the patch policy changed
		}
		moved = append(moved, c.DeviceID)
		if len(details) < membershipAuditMax {
			details = append(details, map[string]any{"device": c.Hostname, "deviceId": c.DeviceID, "added": added, "removed": removed})
		}
	}
	if len(moved) == 0 {
		return
	}
	if s.mods.On(modules.Configurations) {
		s.pushConfigPolicies(ctx, moved)
	}
	// Software sets and deployments reach new members through the software
	// tick (every minute, ExpandDeployments); no extra push needed.
	e := auditSystem("group.membership", strconv.Itoa(len(moved))+" devices", true, map[string]any{"devices": len(moved), "changes": details})
	if err := s.st.Audit(context.WithoutCancel(ctx), e); err != nil {
		s.log.Error("audit log write failed", "action", e.Action, "err", err)
	}
}

// touchDevice stores heartbeat values and recomputes the device's dynamic
// groups when an address (or another value rules test) changed.
func (s *Server) touchDevice(ctx context.Context, id, remoteIP, agentVersion, user string, localIPs []string, boot *time.Time) error {
	changed, err := s.st.TouchDeviceChanged(ctx, id, remoteIP, agentVersion, user, localIPs, boot)
	if err == nil && changed {
		s.queueMembership(id)
	}
	return err
}

// ---- API ----

type rulesPreviewReq struct {
	Rules grouprules.Rules `json:"rules"`
}

type rulesPreviewDevice struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
	OSName   string `json:"osName"`
	OSBuild  string `json:"osBuild"`
	IP       string `json:"ip"`
}

type rulesPreview struct {
	Count  int                  `json:"count"`
	Sample []rulesPreviewDevice `json:"sample"`
}

const rulesPreviewSample = 20

// handlePreviewRules shows which devices in the user's scope match rules.
func (s *Server) handlePreviewRules(w http.ResponseWriter, r *http.Request) {
	var req rulesPreviewReq
	if !decode(w, r, &req) {
		return
	}
	c, err := grouprules.Compile(req.Rules)
	if err != nil {
		apiErrorDetail(w, http.StatusBadRequest, "invalid_rules", rulesDetail(err))
		return
	}
	facts, err := s.st.DeviceGroupFacts(r.Context(), s.scope(r), nil)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := rulesPreview{Sample: []rulesPreviewDevice{}}
	for _, f := range facts {
		if !c.Match(f.Facts) {
			continue
		}
		out.Count++
		if len(out.Sample) < rulesPreviewSample {
			out.Sample = append(out.Sample, rulesPreviewDevice{ID: f.ID, Hostname: f.Hostname, OSName: f.OSName, OSBuild: f.OSBuild, IP: f.IP})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func rulesDetail(err error) string {
	if e, ok := err.(*grouprules.Error); ok {
		return e.Detail
	}
	return err.Error()
}

// applyGroupRules checks the rules of a group request and fills them in.
// Dynamic groups keep the defaults for the settings that only static groups
// use (ring, channel, window, consent, scan intervals). It answers the
// request itself when the rules are not valid.
func applyGroupRules(w http.ResponseWriter, req groupReq, g *store.DeviceGroup) bool {
	g.RulePriority = 100
	if req.RulePriority != nil {
		if *req.RulePriority < 0 || *req.RulePriority > 10000 {
			apiError(w, http.StatusBadRequest, "invalid_rule_priority")
			return false
		}
		g.RulePriority = *req.RulePriority
	}
	if req.Rules == nil {
		if req.Dynamic != nil && *req.Dynamic {
			apiErrorDetail(w, http.StatusBadRequest, "invalid_rules", "rules are needed for a dynamic group")
			return false
		}
		return true
	}
	if req.Dynamic != nil && !*req.Dynamic {
		apiError(w, http.StatusBadRequest, "invalid_rules")
		return false
	}
	rules := req.Rules.Normalize()
	if _, err := grouprules.Compile(rules); err != nil {
		apiErrorDetail(w, http.StatusBadRequest, "invalid_rules", rulesDetail(err))
		return false
	}
	g.Rules, g.Dynamic = &rules, true
	g.UpdateRing, g.AgentChannel, g.WindowStart, g.WindowEnd = 0, nil, nil, nil
	g.RemoteConsent, g.RemoteUnattended, g.InventoryMinutes, g.PatchScanMinutes = "auto", false, nil, nil
	return true
}
