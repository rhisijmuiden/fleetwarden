package server

// Microsoft Intune integration (part 3): enrollment in Intune, Intune remote
// actions and policy ownership. The API contract is in
// docs/intune-contract.md, "Part 3".
//
//   - Enrollment (POST /api/v1/intune/enroll) runs as jobs: "mdm" and
//     "autopilot-reset" are carried out by the agent (message intune.enroll,
//     progress in intune.enroll.status), "reinstall" registers an OS
//     deployment with a profile that hands the PC to Autopilot. A job is
//     enrolled when the device appears in Intune at a sync or reports an MDM
//     enrollment; it ends with error timeout after 24 hours, a reinstall
//     after 7 days (someone has to boot the PC from the network). A final
//     status the agent reports after that still counts.
//   - Remote actions call Graph on the matched managed device.
//   - Policy ownership: areas set to "intune" go to MDM-enrolled devices in
//     the agent config (intuneOwned); the agent pauses them. Only devices
//     that Intune lists as managed devices count as enrolled: an enrollment
//     the PC reports without that (mdm.inIntune false) can be faked by a
//     local administrator and pauses nothing. Conflicts are
//     areas FleetWarden enforces on a device that reports MDM policies for
//     them too.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/intune"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	intuneMaxEnroll     = 100
	intuneEnrollTimeout = 24 * time.Hour
	// intuneReinstallTimeout is the timeout of a reinstall: the PC must be
	// booted from the network by hand, which can take days.
	intuneReinstallTimeout = 7 * 24 * time.Hour
	// intuneEnrollCheckEvery is how often the workers look for jobs that
	// timed out.
	intuneEnrollCheckEvery = 5 * time.Minute

	ownerReport      = "report"
	ownerFleetWarden = "fleetwarden"
	ownerIntune      = "intune"

	enrollMethodReinstall = "reinstall"
)

func (s *Server) intuneEnrollRoutes(mux *http.ServeMux) {
	view := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermIntuneView, 0, h) }
	actions := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermIntuneActions, 0, h) }
	mux.Handle("POST /api/v1/intune/enroll", actions(s.handleIntuneEnroll))
	mux.Handle("GET /api/v1/intune/enroll/jobs", view(s.handleIntuneEnrollJobs))
	mux.Handle("GET /api/v1/intune/conflicts", view(s.handleIntuneConflicts))
	mux.Handle("POST /api/v1/devices/{id}/intune/actions", actions(s.handleIntuneAction))
}

// ---- policy ownership ----

// ownership returns the owner of every area, "report" where none is set.
func (c intuneSettings) ownership() map[string]string {
	out := make(map[string]string, len(agentproto.IntuneAreas))
	for _, a := range agentproto.IntuneAreas {
		out[a] = ownerReport
		if v := c.Ownership[a]; v != "" {
			out[a] = v
		}
	}
	return out
}

// cleanOwnership checks an ownership map from the API: known areas, known
// owners. Areas left out are "report".
func cleanOwnership(in map[string]string) (map[string]string, bool) {
	out := map[string]string{}
	for a, o := range in {
		if !agentproto.ValidIntuneArea(a) {
			return nil, false
		}
		switch o {
		case ownerReport, ownerFleetWarden, ownerIntune:
		default:
			return nil, false
		}
		out[a] = o
	}
	return intuneSettings{Ownership: out}.ownership(), true
}

// intuneOwnedAreas lists the areas set to "intune" (nil for none).
func (c intuneSettings) intuneOwnedAreas() []string {
	var out []string
	own := c.ownership()
	for _, a := range agentproto.IntuneAreas {
		if own[a] == ownerIntune {
			out = append(out, a)
		}
	}
	return out
}

// intuneManagedDevice reports whether the device may leave areas to Intune:
// it last reported an MDM enrollment and the Intune sync lists it as a
// managed device (store.MDMManagedDevices). An enrollment the PC reports on
// its own is not enough: a local administrator can fake it (a made-up
// Enrollments key) to have the agent pause Defender, the firewall or
// BitLocker. The set is kept in memory (loaded once, updated with every MDM
// report and after every sync), as the agent config is built for every
// device every minute.
func (s *Server) intuneManagedDevice(ctx context.Context, id string) bool {
	st := &s.intune
	st.mu.Lock()
	loaded := st.mdmLoaded
	st.mu.Unlock()
	if !loaded {
		ids, err := s.st.MDMManagedDevices(ctx, nil)
		if err != nil {
			s.log.Warn("intune mdm devices", "err", err)
			return false
		}
		st.mu.Lock()
		if !st.mdmLoaded {
			st.mdmManaged = make(map[string]bool, len(ids))
			for _, d := range ids {
				st.mdmManaged[d] = true
			}
			st.mdmLoaded = true
		}
		st.mu.Unlock()
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.mdmManaged[id]
}

func (s *Server) setIntuneManaged(id string, on bool) {
	st := &s.intune
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.mdmLoaded {
		return // loaded from the database on first use
	}
	if on {
		st.mdmManaged[id] = true
	} else {
		delete(st.mdmManaged, id)
	}
}

// refreshIntuneManaged reloads the set of intuneManagedDevice after a sync
// (one statement over the MDM-enrolled devices) and sends the agent config
// to the online agents whose devices entered or left it.
func (s *Server) refreshIntuneManaged(ctx context.Context) {
	ids, err := s.st.MDMManagedDevices(ctx, nil)
	if err != nil {
		s.log.Warn("intune mdm devices", "err", err)
		return
	}
	now := make(map[string]bool, len(ids))
	for _, d := range ids {
		now[d] = true
	}
	st := &s.intune
	st.mu.Lock()
	before, loaded := st.mdmManaged, st.mdmLoaded
	st.mdmManaged, st.mdmLoaded = now, true
	st.mu.Unlock()
	if !loaded {
		return // no agent config was built from the set yet
	}
	var changed []string
	for d := range now {
		if !before[d] {
			changed = append(changed, d)
		}
	}
	for d := range before {
		if !now[d] {
			changed = append(changed, d)
		}
	}
	if len(changed) == 0 || !s.mods.On(modules.Intune) {
		return
	}
	if c, err := s.cachedIntune(ctx); err != nil || len(c.intuneOwnedAreas()) == 0 {
		return // nothing to pause or resume
	}
	var online []string
	for _, d := range changed {
		if s.hub.online(d) {
			online = append(online, d)
		}
	}
	if len(online) == 0 {
		return
	}
	devs, err := s.st.PatchDevices(ctx, online)
	if err != nil {
		s.log.Warn("intune ownership", "err", err)
		return
	}
	defaults := s.loadScanSettings(ctx)
	for _, d := range devs {
		s.pushAgentConfig(d.ID, defaults.effective(d.InventoryMinutes, d.PatchScanMinutes))
	}
}

// intuneOwnedFor returns the areas the agent of a device must leave to
// Intune: the areas set to "intune", only for a device that reports an MDM
// enrollment and that Intune lists as a managed device
// (intuneManagedDevice), and only while the module is on.
func (s *Server) intuneOwnedFor(id string) []string {
	if !s.mods.On(modules.Intune) {
		return nil
	}
	ctx, cancel := context.WithTimeout(s.bgCtx, 10*time.Second)
	defer cancel()
	c, err := s.cachedIntune(ctx)
	if err != nil {
		return nil
	}
	owned := c.intuneOwnedAreas()
	if len(owned) == 0 || !s.intuneManagedDevice(ctx, id) {
		return nil
	}
	return owned
}

// pushIntuneOwnership sends the agent config to the online agents, so they
// pause or resume the areas at once.
func (s *Server) pushIntuneOwnership(ctx context.Context) {
	defaults := s.loadScanSettings(ctx)
	devs, err := s.st.PatchDevices(ctx, s.hub.onlineIDs())
	if err != nil {
		s.log.Warn("intune ownership", "err", err)
		return
	}
	for _, d := range devs {
		s.pushAgentConfig(d.ID, defaults.effective(d.InventoryMinutes, d.PatchScanMinutes))
	}
}

// saveMDMReading stores the MDM state of an inventory. A change of the
// enrollment (one Intune lists, see intuneManagedDevice) changes the areas
// the agent leaves to Intune.
func (s *Server) saveMDMReading(ctx context.Context, deviceID string, in agentproto.MDMInfo) error {
	clean := func(list []string) []string {
		out := []string{}
		for _, a := range agentproto.IntuneAreas {
			for _, v := range list {
				if v == a {
					out = append(out, a)
					break
				}
			}
		}
		return out
	}
	r := store.MDMReading{Enrolled: in.Enrolled, Provider: cleanText(in.Provider, 100), UPN: cleanText(in.UPN, 256),
		PolicyAreas: clean(in.PolicyAreas), Enforced: clean(in.Enforced)}
	if in.EnrolledAt != nil {
		r.EnrolledAt = validTime(*in.EnrolledAt)
	}
	before := s.intuneManagedDevice(ctx, deviceID)
	if err := s.st.SaveDeviceMDM(ctx, deviceID, r); err != nil {
		return err
	}
	// A device already in the set stays until the next sync says otherwise;
	// one that is not is looked up in the Intune rows (one indexed
	// statement), so a new enrollment counts as soon as Intune knows it.
	after := r.Enrolled && before
	if r.Enrolled && !before {
		ids, err := s.st.MDMManagedDevices(ctx, []string{deviceID})
		if err != nil {
			return err
		}
		after = len(ids) == 1
	}
	s.setIntuneManaged(deviceID, after)
	if after != before {
		if d, err := s.st.PatchDevices(ctx, []string{deviceID}); err == nil && len(d) == 1 {
			s.pushAgentConfig(deviceID, s.loadScanSettings(ctx).effective(d[0].InventoryMinutes, d[0].PatchScanMinutes))
		}
	}
	if r.Enrolled {
		// Only this device's jobs: one indexed statement per inventory,
		// not a pass over every open job.
		s.finishEnrolledJobs(ctx, deviceID)
	}
	return nil
}

// ---- conflicts ----

// conflictOwners maps each area that can conflict to its owner: every area
// not left to Intune (whose enforcement the agent pauses).
func (c intuneSettings) conflictOwners() map[string]string {
	out := map[string]string{}
	for a, o := range c.ownership() {
		if o != ownerIntune {
			out[a] = o
		}
	}
	return out
}

func (s *Server) handleIntuneConflicts(w http.ResponseWriter, r *http.Request) {
	c, err := s.loadIntune(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// deviceId (optional) narrows the list to one device.
	q := store.IntuneConflictQuery{Scope: s.scope(r), Owners: c.conflictOwners(), DeviceID: r.URL.Query().Get("deviceId")}
	if !pageParams(w, r, &q.Limit, &q.Offset) {
		return
	}
	list, total, err := s.st.IntuneConflicts(r.Context(), q)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conflicts": list, "total": total})
}

// pageParams reads the optional limit (1..intuneMaxPage) and offset; false
// after answering 400.
func pageParams(w http.ResponseWriter, r *http.Request, limit, offset *int) bool {
	q := r.URL.Query()
	for _, p := range []struct {
		name string
		dst  *int
		max  int
	}{{"limit", limit, intuneMaxPage}, {"offset", offset, 1 << 30}} {
		if v := q.Get(p.name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > p.max {
				apiError(w, http.StatusBadRequest, "bad_request")
				return false
			}
			*p.dst = n
		}
	}
	return true
}

// deviceMDMView is the part-3 addition to GET /api/v1/devices/{id}/intune.
type deviceMDMView struct {
	MDM       *store.DeviceMDMState  `json:"mdm"`
	Conflicts []store.IntuneConflict `json:"conflicts"`
}

func (s *Server) deviceMDMView(ctx context.Context, deviceID string) (deviceMDMView, error) {
	v := deviceMDMView{Conflicts: []store.IntuneConflict{}}
	var err error
	if v.MDM, err = s.st.DeviceMDM(ctx, deviceID); err != nil || v.MDM == nil {
		return v, err
	}
	if v.MDM.Enrolled {
		// Read now, not from the in-memory set: the page shows the match of
		// the last sync even before the next MDM report.
		ids, err := s.st.MDMManagedDevices(ctx, []string{deviceID})
		if err != nil {
			return v, err
		}
		v.MDM.InIntune = len(ids) == 1
	}
	c, err := s.loadIntune(ctx)
	if err != nil {
		return v, err
	}
	v.Conflicts, _, err = s.st.IntuneConflicts(ctx, store.IntuneConflictQuery{Scope: store.Scope{All: true},
		Owners: c.conflictOwners(), DeviceID: deviceID})
	return v, err
}

// ---- enrollment ----

type intuneEnrollReq struct {
	DeviceIDs []string `json:"deviceIds"`
	Method    string   `json:"method"`
	// Confirm: "<hostname>" for one device, "<n> devices" for more
	// (autopilot-reset).
	Confirm string `json:"confirm"`
	// ProfileID is the OS deployment profile of a reinstall (not in the
	// contract); without it the only profile with Autopilot hand-over.
	ProfileID int64 `json:"profileId"`
}

type intuneEnrollSkip struct {
	DeviceID string `json:"deviceId"`
	Reason   string `json:"reason"`
}

// intuneFeatureGate answers 409 when a feature switch is off and, when
// Graph is needed, without a connection.
func (s *Server) intuneFeatureGate(w http.ResponseWriter, r *http.Request, on func(intuneSettings) bool, code string, needGraph bool) (intuneSettings, bool) {
	c, err := s.loadIntune(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return c, false
	}
	if !on(c) {
		apiError(w, http.StatusConflict, code)
		return c, false
	}
	if needGraph && (!c.Enabled || !c.configured()) {
		apiError(w, http.StatusConflict, "not_configured")
		return c, false
	}
	return c, true
}

func (s *Server) handleIntuneEnroll(w http.ResponseWriter, r *http.Request) {
	var req intuneEnrollReq
	if !decode(w, r, &req) {
		return
	}
	if _, ok := s.intuneFeatureGate(w, r, func(c intuneSettings) bool { return c.Enrollment }, "enrollment_disabled", false); !ok {
		return
	}
	switch req.Method {
	case agentproto.EnrollMDM, agentproto.EnrollAutopilotReset, enrollMethodReinstall:
	default:
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
	ids := uniqueDeviceIDs(req.DeviceIDs)
	if len(ids) == 0 {
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if len(ids) > intuneMaxEnroll {
		apiError(w, http.StatusBadRequest, "too_many")
		return
	}
	var profile store.OSDProfile
	if req.Method == enrollMethodReinstall {
		if !s.mods.On(modules.OSDeploy) {
			apiError(w, http.StatusConflict, "osdeploy_off")
			return
		}
		p, code := s.handoverProfile(r, req.ProfileID)
		if code != "" {
			apiError(w, http.StatusBadRequest, code)
			return
		}
		profile = p
	}
	cands, err := s.st.EnrollCandidates(r.Context(), ids)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	byID := make(map[string]store.EnrollCandidate, len(cands))
	for _, c := range cands {
		byID[c.ID] = c
	}
	sc := s.scope(r)
	// The reset wipes the devices: the request names them.
	if req.Method == agentproto.EnrollAutopilotReset {
		need, want := true, fmt.Sprintf("%d devices", len(ids))
		if len(ids) == 1 {
			// A device out of scope is skipped below: nothing to confirm.
			// A device without a host name cannot be confirmed, so it is
			// never reset without one.
			c, ok := byID[ids[0]]
			need, want = ok && sc.Allows(c.GroupID), c.Hostname
		}
		if need && (want == "" || req.Confirm != want) {
			apiError(w, http.StatusBadRequest, "confirm_required")
			return
		}
	}
	inScope := []string{}
	for _, id := range ids {
		if c, ok := byID[id]; ok && sc.Allows(c.GroupID) {
			inScope = append(inScope, id)
		}
	}
	clash := map[string]bool{}
	if !sc.All {
		list, err := s.st.AutopilotScopeConflicts(r.Context(), sc, inScope)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		for _, id := range list {
			clash[id] = true
		}
		if len(list) > 0 {
			s.audit(r, "intune.enroll", "intune", false, map[string]any{"method": req.Method, "error": "identifier_conflict", "deviceIds": list})
		}
	}
	u, _ := currentUser(r)
	skipped := []intuneEnrollSkip{}
	var create []store.EnrollJob
	byJob := map[string]store.EnrollCandidate{}
	for _, id := range ids {
		c, ok := byID[id]
		reason := ""
		switch {
		case !ok || !sc.Allows(c.GroupID):
			reason = "out_of_scope"
		case clash[id]:
			reason = "identifier_conflict"
		case c.Platform != "windows":
			reason = "not_windows"
		case c.InIntune || c.MDMEnrolled:
			reason = "already_enrolled"
		case req.Method == agentproto.EnrollMDM && !c.EntraJoined:
			reason = "not_entra_joined"
		case req.Method != agentproto.EnrollMDM && !c.InAutopilot:
			reason = "not_in_autopilot"
		case req.Method != enrollMethodReinstall && !s.hub.online(c.ID):
			reason = "offline"
		case c.OpenJob:
			reason = "job_running"
		}
		if reason != "" {
			skipped = append(skipped, intuneEnrollSkip{DeviceID: id, Reason: reason})
			continue
		}
		byJob[c.ID] = c
		create = append(create, store.EnrollJob{DeviceID: c.ID, Method: req.Method, CreatedBy: u.Username})
	}
	jobs, err := s.st.CreateEnrollJobs(r.Context(), create)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i := range jobs {
		s.startEnrollJob(r.Context(), &jobs[i], byJob[jobs[i].DeviceID], profile)
	}
	details := map[string]any{"method": req.Method, "count": len(jobs), "skipped": len(skipped)}
	jobDevices := make([]string, len(jobs))
	for i, j := range jobs {
		jobDevices[i] = j.DeviceID
	}
	details["deviceIds"] = jobDevices
	if req.Method == enrollMethodReinstall {
		details["profileId"] = profile.ID
	}
	target := "intune"
	if len(jobs) == 1 {
		target = byJob[jobs[0].DeviceID].Hostname
	}
	s.audit(r, "intune.enroll", target, true, details)
	writeJSON(w, http.StatusAccepted, map[string]any{"jobs": jobs, "skipped": skipped})
}

// handoverProfile returns the OS deployment profile of a reinstall: the one
// asked for, or the only profile with Autopilot hand-over.
func (s *Server) handoverProfile(r *http.Request, id int64) (store.OSDProfile, string) {
	if id == 0 {
		ids, err := s.st.OSDHandoverProfiles(r.Context())
		if err != nil || len(ids) != 1 {
			return store.OSDProfile{}, "profile_required"
		}
		id = ids[0]
	}
	p, err := s.st.OSDProfileByID(r.Context(), id)
	sc := s.scope(r)
	if err != nil || !p.AutopilotHandover || (!sc.All && (p.GroupID == nil || !sc.Allows(*p.GroupID))) {
		return store.OSDProfile{}, "invalid_profile"
	}
	return p, ""
}

// startEnrollJob hands a new job to the agent, or registers the OS
// deployment of a reinstall. The job in the answer shows the outcome.
func (s *Server) startEnrollJob(ctx context.Context, j *store.EnrollJob, c store.EnrollCandidate, profile store.OSDProfile) {
	set := func(status, step, code, msg string) {
		if _, err := s.st.UpdateEnrollJob(ctx, j.ID, j.DeviceID, status, step, msg, code); err != nil {
			s.log.Warn("intune enroll job", "job", j.ID, "err", err)
			return
		}
		j.Status, j.Step, j.Error, j.ErrorCode = status, step, msg, code
	}
	switch j.Method {
	case agentproto.EnrollMDM, agentproto.EnrollAutopilotReset:
		if !s.hub.send(j.DeviceID, agentproto.TypeIntuneEnroll, agentproto.IntuneEnroll{JobID: j.ID, Method: j.Method}) {
			set(store.EnrollError, "", agentproto.EnrollErrOffline, "the device went offline")
			return
		}
		step := agentproto.EnrollStepPolicySet
		if j.Method == agentproto.EnrollAutopilotReset {
			step = agentproto.EnrollStepWiping
		}
		set(store.EnrollRunning, step, "", "")
	case enrollMethodReinstall:
		reg := store.OSDRegistration{Serial: cleanText(osdproto.NormalizeSerial(c.Serial), 100), Hostname: strings.ToUpper(strings.TrimSpace(c.Hostname)),
			ProfileID: profile.ID, GroupID: &c.GroupID, Once: true, CreatedBy: j.CreatedBy,
			Notes: fmt.Sprintf("Reinstall for Windows Autopilot (Intune enrollment job %d)", j.ID)}
		switch {
		case reg.Serial == "":
			set(store.EnrollError, "", agentproto.EnrollErrNoSerial, "the device reports no serial number to recognise it at the OS deployment")
			return
		case !osdproto.ValidHostname(reg.Hostname):
			set(store.EnrollError, "", agentproto.EnrollErrHostname, "the host name cannot be used for an OS deployment")
			return
		}
		saved, err := s.st.SaveOSDRegistration(ctx, reg)
		if errors.Is(err, store.ErrConflict) {
			set(store.EnrollError, "", agentproto.EnrollErrOSDRegistered, "the device already has an OS deployment registration")
			return
		}
		if err != nil {
			s.log.Warn("intune reinstall registration", "job", j.ID, "err", err)
			set(store.EnrollError, "", agentproto.EnrollErrOSDRegistration, "the OS deployment could not be registered")
			return
		}
		if err := s.st.SetEnrollJobRegistration(ctx, j.ID, saved.ID); err != nil {
			s.log.Warn("intune enroll job", "job", j.ID, "err", err)
		}
		set(store.EnrollRunning, "reinstalling", "", "")
	}
}

func (s *Server) handleIntuneEnrollJobs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	jq := store.EnrollJobQuery{Scope: s.scope(r), DeviceID: q.Get("deviceId"), Status: q.Get("status")}
	switch jq.Status {
	case "", store.EnrollQueued, store.EnrollRunning, store.EnrollEnrolled, store.EnrollError:
	default:
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if !pageParams(w, r, &jq.Limit, &jq.Offset) {
		return
	}
	list, total, err := s.st.ListEnrollJobs(r.Context(), jq)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": list, "total": total})
}

// handleIntuneEnrollStatusMsg records the progress the agent reports on a
// job of its own device.
func (s *Server) handleIntuneEnrollStatusMsg(ctx context.Context, c *agentConn, e *agentproto.Envelope) error {
	var st agentproto.IntuneEnrollStatus
	if err := e.Decode(&st); err != nil {
		return err
	}
	switch st.Status {
	case agentproto.EnrollRunning, agentproto.EnrollEnrolled, agentproto.EnrollError:
	default:
		return nil
	}
	switch st.Step {
	case "", agentproto.EnrollStepPolicySet, agentproto.EnrollStepEnrolling, agentproto.EnrollStepEnrolled, agentproto.EnrollStepWiping:
	default:
		st.Step = ""
	}
	msg := cleanText(st.Error, 300)
	code := st.ErrorCode
	if !agentproto.ValidEnrollErrorCode(code) {
		code = ""
	}
	ok, err := s.st.UpdateEnrollJob(ctx, st.JobID, c.deviceID, st.Status, st.Step, msg, code)
	if err != nil || !ok {
		return err
	}
	if st.Status != agentproto.EnrollRunning {
		_ = s.st.Audit(ctx, auditSystem("intune.enroll.result", c.deviceID, st.Status == agentproto.EnrollEnrolled,
			map[string]any{"job": st.JobID, "status": st.Status, "error": msg, "errorCode": code}))
	}
	return nil
}

// finishEnrolledJobs finishes the open jobs whose device is now in Intune
// (only those of deviceID unless it is "") and audits them.
func (s *Server) finishEnrolledJobs(ctx context.Context, deviceID string) {
	done, err := s.st.FinishEnrolledJobs(ctx, deviceID)
	if err != nil {
		s.log.Warn("intune enroll jobs", "err", err)
	}
	for _, j := range done {
		_ = s.st.Audit(ctx, auditSystem("intune.enroll.result", j.DeviceID, true, map[string]any{"job": j.ID, "method": j.Method, "status": j.Status}))
	}
}

// intuneEnrollProgress finishes the jobs whose device is now in Intune and,
// with timeouts, ends the jobs that ran too long (intuneEnrollTimeout,
// intuneReinstallTimeout).
func (s *Server) intuneEnrollProgress(ctx context.Context, timeouts bool) {
	s.finishEnrolledJobs(ctx, "")
	if !timeouts {
		return
	}
	now := s.now()
	late, err := s.st.TimeoutEnrollJobs(ctx, now.Add(-intuneEnrollTimeout), now.Add(-intuneReinstallTimeout))
	if err != nil {
		s.log.Warn("intune enroll jobs", "err", err)
	}
	for _, j := range late {
		_ = s.st.Audit(ctx, auditSystem("intune.enroll.result", j.DeviceID, false, map[string]any{"job": j.ID, "method": j.Method, "error": "timeout"}))
	}
}

// intuneEnrollTick ends timed-out jobs, at most every intuneEnrollCheckEvery.
func (s *Server) intuneEnrollTick(ctx context.Context) {
	s.intune.mu.Lock()
	due := s.now().Sub(s.intune.enrollChecked) >= intuneEnrollCheckEvery
	if due {
		s.intune.enrollChecked = s.now()
	}
	s.intune.mu.Unlock()
	if due {
		s.intuneEnrollProgress(ctx, true)
	}
}

// ---- remote actions ----

type intuneActionReq struct {
	Action  string `json:"action"`
	Confirm string `json:"confirm"`
}

func (s *Server) handleIntuneAction(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceInScope(w, r)
	if !ok {
		return
	}
	var req intuneActionReq
	if !decode(w, r, &req) {
		return
	}
	c, ok := s.intuneFeatureGate(w, r, func(c intuneSettings) bool { return c.Actions }, "actions_disabled", true)
	if !ok {
		return
	}
	if !intune.ValidAction(req.Action) {
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
	// An empty host name never confirms: the confirmation must name the device.
	if intune.DestructiveAction(req.Action) && (d.Hostname == "" || req.Confirm != d.Hostname) {
		apiError(w, http.StatusBadRequest, "confirm_required")
		return
	}
	row, err := s.st.IntuneDeviceByFleetID(r.Context(), d.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && row.IntuneID == "") {
		apiError(w, http.StatusNotFound, "not_in_intune")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !s.autopilotNoConflict(w, r, s.scope(r), "intune.action", []string{d.ID}) {
		return
	}
	cl, err := s.intuneClient(c)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	details := map[string]any{"deviceId": d.ID, "action": req.Action, "managedDeviceId": row.IntuneID}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if err := cl.DeviceAction(ctx, row.IntuneID, req.Action); err != nil {
		details["result"] = "refused"
		var ge *intune.GraphError
		if errors.As(err, &ge) {
			details["status"], details["code"] = ge.Status, ge.Code
		}
		s.audit(r, "intune.action", d.Hostname, false, details)
		s.graphFailurePerm(w, r, err, intune.PermPrivilegedOperation)
		return
	}
	details["result"] = "sent"
	s.audit(r, "intune.action", d.Hostname, true, details)
	w.WriteHeader(http.StatusNoContent)
}
