package agent

// Patch jobs: the server sends one install job at a time. The agent asks the
// logged-on user first when the policy says so, installs, and restarts the
// device according to the reboot policy. The job is written to the state
// folder, so the agent can report the outcome after the restart (or after it
// was stopped in the middle of a job).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// PatchBackend talks to the platform's update system (Windows Update, apt).
type PatchBackend interface {
	Scan(ctx context.Context) (agentproto.PatchScanResult, error)
	// Install installs the updates with these IDs and reports per update
	// whether it succeeded and whether a restart is needed.
	Install(ctx context.Context, ids []string, progress func(msg string)) ([]agentproto.PatchResult, bool, error)
	RebootPending(ctx context.Context) bool
	Reboot(ctx context.Context, message string) error
	// Configure applies the policy settings the agent enforces itself.
	Configure(cfg agentproto.PatchConfig) error
}

// PatchStager is a PatchBackend that can take update files from the
// FleetWarden server cache instead of downloading them itself.
type PatchStager interface {
	// Stage hands the files to the update system: update ID -> leaf ID
	// (empty for the update itself) -> file paths. It returns per update
	// whether that worked.
	Stage(ctx context.Context, files map[string]map[string][]string) map[string]error
}

// PackageInstaller is a PatchBackend that can add update packages from the
// server cache itself, for updates whose files Windows Update won't take
// (bundled updates found with the offline catalog).
type PackageInstaller interface {
	// InstallPackages adds the packages among files; files that are no
	// package (metadata) are skipped. It fails when none was added.
	InstallPackages(ctx context.Context, files []string) (reboot bool, err error)
}

// UnstagedError is the Stage error for an update whose files Windows Update
// refused. Offered names the files Windows itself lists for the update
// (OfferedKey of leaf and file name): only those may be added as packages,
// so a file another device reported for the update never reaches DISM.
type UnstagedError struct {
	Err     error
	Offered map[string]bool
}

func (e *UnstagedError) Error() string { return e.Err.Error() }
func (e *UnstagedError) Unwrap() error { return e.Err }

// OfferedKey is the UnstagedError.Offered key of a file of an update leaf
// (empty leaf: the update itself).
func OfferedKey(leaf, name string) string {
	return strings.ToLower(leaf) + "/" + strings.ToLower(name)
}

// offeredPackages returns the files of leaves that Windows lists for the
// update, sorted by leaf and name so DISM adds them in a stable order.
func offeredPackages(leaves map[string][]string, offered map[string]bool) []string {
	var out []string
	for leaf, paths := range leaves {
		for _, p := range paths {
			if offered[OfferedKey(leaf, filepath.Base(p))] {
				out = append(out, p)
			}
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		return strings.Compare(strings.ToLower(filepath.Base(a)), strings.ToLower(filepath.Base(b)))
	})
	return out
}

// maxWUFileSize caps one Windows Update file from the server cache.
const maxWUFileSize = 12 << 30

// Prompt kinds.
const (
	PromptInstall = "install"
	PromptReboot  = "reboot"
	PromptBrowser = "browser" // the browsers in Apps close to update
	PromptRemote  = "remote"  // may Operator see and control this computer?
)

// Prompt is a question for the logged-on user (the pop-up on Windows).
type Prompt struct {
	ID               string `json:"id"`
	Kind             string `json:"kind"`
	Updates          int    `json:"updates"`
	CanPostpone      bool   `json:"canPostpone"`
	PostponesLeft    int    `json:"postponesLeft"`
	PostponeMinutes  int    `json:"postponeMinutes"`
	CountdownSeconds int    `json:"countdownSeconds"`
	ProductName      string `json:"productName"`
	AccentColor      string `json:"accentColor"`
	// Apps names the programs a browser prompt is about.
	Apps []string `json:"apps,omitempty"`
	// Operator is who asks for a remote session.
	Operator string `json:"operator,omitempty"`
}

// Answer is the user's choice. Without a choice before the countdown ends
// the job goes ahead.
type Answer struct {
	Postpone bool `json:"postpone"`
	// Answered is set when the user chose; Allow is the answer to a remote
	// session prompt.
	Answered bool `json:"answered,omitempty"`
	Allow    bool `json:"allow,omitempty"`
	// User is the account that answered (DOMAIN\name), when known.
	User string `json:"user,omitempty"`
}

// Notifier shows prompts to the logged-on users.
type Notifier interface {
	// Ask shows the prompt and waits for an answer or the end of the
	// countdown. It returns ErrNoUser when nobody can be asked.
	Ask(ctx context.Context, p Prompt) (Answer, error)
}

// ErrNoUser means nobody is logged on (or no pop-up app runs) to ask.
var ErrNoUser = errors.New("no logged-on user to ask")

// ErrNoTray means a user is logged on but the pop-up app did not start. It
// matches ErrNoUser, so jobs that go ahead without an answer still do.
var ErrNoTray = fmt.Errorf("%w: the pop-up app did not start", ErrNoUser)

const (
	patchJobFile     = "patch-job.json"
	patchScanTimeout = 45 * time.Minute
	patchJobTimeout  = 6 * time.Hour
	// A restart that did not happen within this time failed.
	patchRebootGrace = 30 * time.Minute
)

// patchJob is the job as written to the state folder.
type patchJob struct {
	Job       agentproto.PatchInstall `json:"job"`
	Status    agentproto.PatchStatus  `json:"status"`
	BootTime  time.Time               `json:"bootTime"`
	Plan      *restartPlanFile        `json:"plan,omitempty"`
	UpdatedAt time.Time               `json:"updatedAt"`
}

// patchState is the agent's patch bookkeeping.
type patchState struct {
	mu       sync.Mutex
	sendFn   func(string, any) bool // send on the current session; nil while offline
	gen      uint64                 // session generation of sendFn
	running  bool
	last     *agentproto.PatchStatus // last status of the running job
	pending  []pendingMsg            // messages that could not be sent yet
	scanning bool
	cfg      agentproto.PatchConfig
	cfgSet   bool       // cfg came from the server
	cabMu    sync.Mutex // the offline scan catalog file
}

type pendingMsg struct {
	typ, key string // the newest message of each typ and key is kept
	v        any
}

// ScanPatches lists the missing updates of this machine (the patch-scan command).
func ScanPatches(ctx context.Context) (agentproto.PatchScanResult, error) {
	return newPlatformPatchBackend().Scan(ctx)
}

func (a *Agent) patchBackend() PatchBackend {
	if a.Patches == nil {
		a.Patches = newPlatformPatchBackend()
	}
	return a.Patches
}

// attachPatchSession is called when a session starts: queued messages and
// the status of a running job are sent on it.
func (a *Agent) attachPatchSession(send func(string, any) bool) uint64 {
	p := &a.patch
	p.mu.Lock()
	p.gen++
	gen := p.gen
	p.sendFn = send
	queued := p.pending
	p.pending = nil
	last := p.last
	running := p.running
	p.mu.Unlock()
	for _, m := range queued {
		send(m.typ, m.v)
	}
	if running && last != nil {
		send(agentproto.TypePatchStatus, *last)
	}
	return gen
}

func (a *Agent) detachPatchSession(gen uint64) {
	a.patch.mu.Lock()
	if a.patch.gen == gen {
		a.patch.sendFn = nil
	}
	a.patch.mu.Unlock()
}

// emit sends a message on the current session or queues it for the next one.
// Only the newest scan result and job status are kept while offline.
func (a *Agent) emit(typ string, v any) { a.emitKeyed(typ, "", v) }

// emitKeyed is emit that keeps, while offline, the newest message of each
// key (a job) rather than of the type.
func (a *Agent) emitKeyed(typ, key string, v any) {
	p := &a.patch
	p.mu.Lock()
	fn := p.sendFn
	p.mu.Unlock()
	if fn != nil && fn(typ, v) {
		return
	}
	p.mu.Lock()
	kept := p.pending[:0]
	for _, m := range p.pending {
		if m.typ != typ || m.key != key {
			kept = append(kept, m)
		}
	}
	p.pending = append(kept, pendingMsg{typ, key, v})
	p.mu.Unlock()
}

func (a *Agent) handlePatchConfig(e *agentproto.Envelope) {
	var c agentproto.PatchConfig
	if err := e.Decode(&c); err != nil {
		return
	}
	a.patch.mu.Lock()
	a.patch.cfg, a.patch.cfgSet = c, true
	a.patch.mu.Unlock()
	a.configurePatches(c)
}

// configurePatches applies the patch settings. While Microsoft Intune owns
// Windows Update (intuneOwns), FleetWarden hands Windows Update back to
// Windows as if no patch policy applied, so the update policies of Intune
// decide; scans go on.
func (a *Agent) configurePatches(c agentproto.PatchConfig) {
	if a.intuneOwns(agentproto.AreaWindowsUpdate) {
		c.Managed = false
	}
	if err := a.patchBackend().Configure(c); err != nil {
		a.Log.Warn("patch settings", "err", err)
	}
	if be := a.driverBackend(); be != nil {
		if err := be.Configure(c.Managed && c.ManageDrivers); err != nil {
			a.Log.Warn("driver settings", "err", err)
		}
	}
}

func (a *Agent) patchConfig() agentproto.PatchConfig {
	a.patch.mu.Lock()
	defer a.patch.mu.Unlock()
	return a.patch.cfg
}

// patchPaused reports whether the emergency stop is on.
func (a *Agent) patchPaused() bool {
	return time.Now().Before(a.patchConfig().PausedUntil)
}

// handlePatchScan scans in the background; a scan during a job is skipped
// because the job ends with a scan of its own.
func (a *Agent) handlePatchScan(ctx context.Context) {
	a.patch.mu.Lock()
	busy := a.patch.scanning || a.patch.running
	if !busy {
		a.patch.scanning = true
	}
	a.patch.mu.Unlock()
	if busy {
		return
	}
	go func() {
		defer func() {
			a.patch.mu.Lock()
			a.patch.scanning = false
			a.patch.mu.Unlock()
		}()
		a.scanAndSend(ctx)
	}()
}

func (a *Agent) scanAndSend(ctx context.Context) {
	sctx, cancel := context.WithTimeout(ctx, patchScanTimeout)
	defer cancel()
	// Group Policy may have rewritten what the agent set: apply it again.
	a.patch.mu.Lock()
	cfg, set := a.patch.cfg, a.patch.cfgSet
	a.patch.mu.Unlock()
	if set {
		if err := a.patchBackend().Configure(cfg); err != nil {
			a.Log.Warn("patch settings", "err", err)
		}
	}
	a.prepareOfflineScan(sctx, a.patchBackend())
	res, err := a.patchBackend().Scan(sctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		res.Error = err.Error()
		a.Log.Warn("patch scan", "err", err)
	}
	if res.ScannedAt.IsZero() {
		res.ScannedAt = time.Now().UTC()
	}
	if res.Updates == nil {
		res.Updates = []agentproto.PatchUpdate{}
	}
	if ctx.Err() == nil {
		a.scanDrivers(ctx, &res)
	}
	a.emit(agentproto.TypePatchScanResult, res)
	a.Log.Info("patch scan", "missing", len(res.Updates), "drivers", len(res.Drivers), "rebootPending", res.RebootPending)
}

var patchIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+.:_\-]{0,127}$`)

func (a *Agent) handlePatchInstall(e *agentproto.Envelope) {
	var job agentproto.PatchInstall
	if err := e.Decode(&job); err != nil || job.RunID <= 0 || !agentproto.ValidReboot(job.Reboot) {
		a.Log.Warn("ignoring malformed patch job")
		return
	}
	for _, id := range job.Updates {
		if !patchIDRE.MatchString(id) {
			a.emit(agentproto.TypePatchStatus, agentproto.PatchStatus{RunID: job.RunID, State: agentproto.PatchFailed, Message: "invalid update id"})
			return
		}
	}
	if len(job.Cache) > 2000 {
		a.emit(agentproto.TypePatchStatus, agentproto.PatchStatus{RunID: job.RunID, State: agentproto.PatchFailed, Message: "too many cached files"})
		return
	}
	for _, f := range job.Cache {
		if !validCachedFile(f) {
			a.emit(agentproto.TypePatchStatus, agentproto.PatchStatus{RunID: job.RunID, State: agentproto.PatchFailed, Message: "invalid cached update file"})
			return
		}
	}
	for _, d := range job.Drivers {
		if !validDriverJob(d) {
			a.emit(agentproto.TypePatchStatus, agentproto.PatchStatus{RunID: job.RunID, State: agentproto.PatchFailed, Message: "invalid driver update"})
			return
		}
	}
	a.patch.mu.Lock()
	if a.patch.running {
		same := a.patch.last != nil && a.patch.last.RunID == job.RunID
		a.patch.mu.Unlock()
		if !same {
			a.emit(agentproto.TypePatchStatus, agentproto.PatchStatus{RunID: job.RunID, State: agentproto.PatchFailed, Message: "another patch job is running"})
		}
		return
	}
	a.patch.running = true
	a.patch.mu.Unlock()
	go a.runPatchJob(a.runCtx(), job)
}

type patchRun struct {
	a     *Agent
	job   agentproto.PatchInstall
	st    agentproto.PatchStatus
	boot  time.Time
	asked int // prompts shown, for prompt IDs
	// track drives the progress screen (nil without one).
	track *progressTracker
	// plan is the restart plan of the deadline policy.
	plan *restartPlanFile
}

// restartPlanFile is the restart plan as kept in the job file, so it
// survives a restart of the agent.
type restartPlanFile struct {
	By    time.Time `json:"by"`
	At    time.Time `json:"at"`
	Asked bool      `json:"asked"` // the user answered the first question
}

func (r *patchRun) report(state, msg string) {
	r.st.State, r.st.Message = state, msg
	if r.track != nil && state == agentproto.PatchInstalling {
		r.st.Percent = r.track.Percent()
	}
	if r.plan != nil {
		r.st.RestartBy, r.st.RestartAt = r.plan.By.UTC(), r.plan.At.UTC()
	}
	st := r.st
	st.Results = append([]agentproto.PatchResult(nil), r.st.Results...)
	r.a.patch.mu.Lock()
	r.a.patch.last = &st
	r.a.patch.mu.Unlock()
	if !agentproto.PatchFinished(state) {
		_ = writeJSONFile(filepath.Join(r.a.stateDir(), patchJobFile), patchJob{Job: jobWithoutSecrets(r.job), Status: st, BootTime: r.boot, Plan: r.plan,
			UpdatedAt: time.Now().UTC()})
	}
	r.a.emit(agentproto.TypePatchStatus, st)
}

func (a *Agent) runPatchJob(base context.Context, job agentproto.PatchInstall) {
	ctx, cancel := context.WithTimeout(base, patchJobTimeout)
	defer cancel()
	r := &patchRun{a: a, job: job, st: agentproto.PatchStatus{RunID: job.RunID}, boot: a.bootTime()}
	finished := false
	defer func() {
		if finished {
			_ = os.Remove(filepath.Join(a.stateDir(), patchJobFile))
		}
		a.patch.mu.Lock()
		a.patch.running = false
		a.patch.last = nil
		a.patch.mu.Unlock()
	}()
	finish := func(state, msg string) {
		r.report(state, msg)
		finished = true
		a.Log.Info("patch job finished", "run", job.RunID, "state", state, "message", msg)
		a.scanAndSend(base)
	}
	be := a.patchBackend()
	a.Log.Info("patch job", "run", job.RunID, "updates", len(job.Updates), "drivers", len(job.Drivers), "reboot", job.Reboot)

	if len(job.Updates) > 0 || len(job.Drivers) > 0 {
		if !r.askUser(ctx, PromptInstall) {
			return // the agent stops; the next start reports the job as interrupted
		}
		if a.patchPaused() {
			finish(agentproto.PatchFailed, "paused: updates are on an emergency stop")
			return
		}
		r.startScreen()
		r.report(agentproto.PatchInstalling, "")
		var lastProgress time.Time
		progress := func(msg string) {
			if time.Since(lastProgress) > 5*time.Second {
				lastProgress = time.Now()
				r.report(agentproto.PatchInstalling, msg)
			}
		}
		var results []agentproto.PatchResult
		var reboot bool
		var err error
		a.installMu.Lock()
		if len(job.Updates) > 0 {
			a.prepareOfflineScan(ctx, be)
		}
		ids, cleanup := job.Updates, func() {}
		updShare := 1.0
		if len(job.Drivers) > 0 && len(ids) > 0 {
			updShare = 0.85
		}
		stageReboot := false
		if len(job.Cache) > 0 && len(ids) > 0 {
			var staged []agentproto.PatchResult
			r.step(PatchStep{Phase: PhasePreparing, Total: len(ids), Ceiling: 0.02, Expect: time.Minute})
			ids, staged, stageReboot, cleanup = a.stageCached(ctx, be, job, progress)
			results = append(results, staged...)
		}
		if len(ids) > 0 {
			var res []agentproto.PatchResult
			r.segment(0, updShare)
			res, reboot, err = r.install(ctx, be, ids, progress)
			results = append(results, res...)
		}
		reboot = reboot || stageReboot
		cleanup()
		if err == nil && len(job.Drivers) > 0 && ctx.Err() == nil {
			r.segment(1-updShare, 1)
			if len(ids) == 0 {
				r.segment(0, 1)
			}
			r.step(PatchStep{Phase: PhaseDrivers, Total: len(job.Drivers), From: 0, To: 1, Ceiling: 1, Expect: time.Duration(len(job.Drivers)) * 90 * time.Second})
			dres, dreboot := a.installDrivers(ctx, job.Drivers, progress)
			results = append(results, dres...)
			reboot = reboot || dreboot
		}
		a.installMu.Unlock()
		if ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled) {
			return
		}
		r.st.Results = results
		r.st.RebootRequired = reboot || be.RebootPending(ctx)
		r.endScreen(err)
		if err == nil {
			r.st.Percent = 100
		}
		if err != nil {
			finish(agentproto.PatchFailed, err.Error())
			return
		}
	} else {
		r.st.RebootRequired = be.RebootPending(ctx)
	}
	failed := 0
	for _, res := range r.st.Results {
		if !res.OK {
			failed++
		}
	}
	outcome, msg := agentproto.PatchCompleted, ""
	if failed > 0 {
		outcome, msg = agentproto.PatchFailed, strconv.Itoa(failed)+" update(s) failed"
	}
	if !r.st.RebootRequired || job.Reboot == agentproto.RebootNever {
		finish(outcome, msg)
		return
	}
	if scr := a.screens(); job.Deadline != nil && job.Deadline.Valid() && scr != nil && scr.UserPresent() {
		now := time.Now()
		r.plan = &restartPlanFile{By: now.Add(time.Duration(job.Deadline.MaxMinutes) * a.minute())}
		r.plan.At = r.plan.By
		if !r.waitRestart(base, msg) {
			return // the job file keeps the plan for the next start
		}
	} else if !r.askUser(ctx, PromptReboot) {
		return
	}
	r.restartNow(base, msg, finish)
}

// restartNow restarts the device to finish the job.
func (r *patchRun) restartNow(ctx context.Context, msg string, finish func(state, msg string)) {
	r.report(agentproto.PatchRebooting, msg)
	if err := r.a.patchBackend().Reboot(ctx, "Restarting to finish installing updates"); err != nil {
		finish(agentproto.PatchFailed, "restart failed: "+err.Error())
		return
	}
	// The device restarts; the next start reports the outcome.
}

// install runs the update backend, with detailed steps when it has them.
func (r *patchRun) install(ctx context.Context, be PatchBackend, ids []string, progress func(string)) ([]agentproto.PatchResult, bool, error) {
	if pi, ok := be.(ProgressInstaller); ok {
		return pi.InstallSteps(ctx, ids, func(s PatchStep) {
			r.step(s)
			msg := s.Phase
			if s.Total > 0 {
				msg = fmt.Sprintf("%s %d of %d", s.Phase, max(s.Index, 1), s.Total)
			}
			progress(msg)
		})
	}
	r.step(PatchStep{Phase: PhaseInstalling, Total: len(ids), From: 0, To: 1, Ceiling: 1, Expect: time.Duration(len(ids)) * 2 * time.Minute})
	return be.Install(ctx, ids, progress)
}

func (r *patchRun) step(s PatchStep) {
	if r.track != nil {
		r.track.setStep(s)
	}
}

func (r *patchRun) segment(from, to float64) {
	if r.track != nil {
		r.track.segment(from, to)
	}
}

// startScreen shows the progress screen (or an activity notification) when
// the policy asks for it and a user is logged on.
func (r *patchRun) startScreen() {
	scr := r.a.screens()
	if scr == nil {
		return
	}
	cfg := r.a.patchConfig()
	n := len(r.job.Updates) + len(r.job.Drivers)
	id := strconv.FormatInt(r.job.RunID, 10)
	if sc := r.job.Screen; sc != nil && (sc.Mode == agentproto.ScreenWindow || sc.Mode == agentproto.ScreenFullscreen) {
		st := ProgressState{ID: id, Mode: sc.Mode, Lock: sc.Lock && sc.Mode == agentproto.ScreenFullscreen, Phase: PhasePreparing,
			Updates: n, ProductName: cfg.ProductName, AccentColor: cfg.AccentColor}
		r.track = newProgressTracker(st, scr.Progress, nil)
		go r.track.run(time.Second)
		r.track.push()
		return
	}
	if cfg.NotifyActivity {
		scr.Activity(Activity{ID: "updates-" + id, Kind: "updates", Action: "update", Count: n, State: "running", ProductName: cfg.ProductName, AccentColor: cfg.AccentColor})
	}
}

// endScreen shows the outcome on the progress screen and takes it away a
// little later.
func (r *patchRun) endScreen(err error) {
	scr := r.a.screens()
	if scr == nil {
		return
	}
	installed, failed := 0, 0
	for _, res := range r.st.Results {
		if res.OK {
			installed++
		} else {
			failed++
		}
	}
	phase := PhaseDone
	if err != nil || (failed > 0 && installed == 0) {
		phase = PhaseFailed
	}
	if r.track != nil {
		r.track.finish(phase, installed, failed, r.st.RebootRequired && r.job.Reboot != agentproto.RebootNever)
		id := r.track.st.ID
		time.AfterFunc(2*time.Minute, func() {
			if h, ok := scr.(interface{ progressID() string }); ok && h.progressID() != id {
				return
			}
			scr.Progress(nil)
		})
		return
	}
	cfg := r.a.patchConfig()
	if cfg.NotifyActivity {
		state := "done"
		if phase == PhaseFailed {
			state = "failed"
		}
		scr.Activity(Activity{ID: "updates-" + strconv.FormatInt(r.job.RunID, 10), Kind: "updates", Action: "update", Count: installed + failed,
			State: state, ProductName: cfg.ProductName, AccentColor: cfg.AccentColor})
	}
}

// waitRestart carries out the deadline policy: the user picks when to
// restart, up to the deadline; a warning comes WarnMinutes before the
// restart and a countdown that stays on screen FinalMinutes before it. It
// returns true when the device must restart now, false when the agent
// stops.
func (r *patchRun) waitRestart(ctx context.Context, msg string) bool {
	scr := r.a.screens()
	if scr == nil {
		return true
	}
	d := *r.job.Deadline
	minute := r.a.minute()
	cfg := r.a.patchConfig()
	id := strconv.FormatInt(r.job.RunID, 10)
	defer scr.RestartPlan(nil)
drain:
	for {
		select {
		case <-scr.RestartAnswers():
		default:
			break drain
		}
	}
	shown := ""
	var shownAt time.Time
	var reported time.Time
	r.st.PostponedUntil = r.plan.At.UTC()
	r.report(agentproto.PatchPostponed, msg)
	reported = time.Now()
	for {
		now := time.Now()
		at := r.plan.At
		if !at.After(now) {
			return true
		}
		if !scr.UserPresent() {
			r.a.Log.Info("restart plan: nobody is logged on, restarting now", "run", r.job.RunID)
			return true
		}
		warnAt := at.Add(-time.Duration(d.WarnMinutes) * minute)
		finalAt := at.Add(-time.Duration(d.FinalMinutes) * minute)
		phase := RestartPlanned
		switch {
		case !now.Before(finalAt):
			phase = RestartFinal
		case !now.Before(warnAt):
			phase = RestartWarn
		case !r.plan.Asked:
			phase = RestartAsk
		}
		if phase != shown || !at.Equal(shownAt) {
			shown, shownAt = phase, at
			scr.RestartPlan(&RestartPlan{ID: id, Phase: phase, At: at.UTC().Format(time.RFC3339), By: r.plan.By.UTC().Format(time.RFC3339),
				WarnMinutes: d.WarnMinutes, FinalMinutes: d.FinalMinutes, Updates: len(r.job.Updates) + len(r.job.Drivers),
				ProductName: cfg.ProductName, AccentColor: cfg.AccentColor})
		}
		if time.Since(reported) > 30*time.Minute {
			r.report(agentproto.PatchPostponed, msg) // keeps the open job fresh on the server
			reported = time.Now()
		}
		next := now.Add(minute)
		for _, t := range []time.Time{warnAt, finalAt, at} {
			if t.After(now) && t.Before(next) {
				next = t
			}
		}
		tm := time.NewTimer(time.Until(next))
		select {
		case ans := <-scr.RestartAnswers():
			tm.Stop()
			if ans.ID != id {
				continue
			}
			switch {
			case ans.Now:
				r.a.Log.Info("restart plan: the user restarts now", "run", r.job.RunID)
				return true
			case ans.Ack:
				r.plan.Asked = true
			case !ans.At.IsZero():
				t := ans.At
				if t.After(r.plan.By) {
					t = r.plan.By
				}
				if t.After(time.Now()) {
					r.plan.At, r.plan.Asked = t, true
					r.st.PostponedUntil = t.UTC()
					r.st.Postpones++
					r.a.Log.Info("restart plan: the user picked a time", "run", r.job.RunID, "at", t.UTC())
				}
			}
			r.report(agentproto.PatchPostponed, msg)
			reported = time.Now()
		case <-tm.C:
		case <-ctx.Done():
			tm.Stop()
			return false
		}
	}
}

// askUser shows a prompt when someone is logged on: before installing when
// the policy asks for that, and always before a restart (a question with
// "ask the user", a countdown with "restart automatically"). It returns
// false when the agent is stopping.
func (r *patchRun) askUser(ctx context.Context, kind string) bool {
	n := r.a.Notify
	if n == nil || (kind == PromptInstall && !r.job.Notify) {
		return true
	}
	canPostpone := kind == PromptInstall || r.job.Reboot == agentproto.RebootPrompt
	cfg := r.a.patchConfig()
	used := 0
	for {
		r.asked++
		left := max(r.job.MaxPostpones-used, 0)
		p := Prompt{
			ID: strconv.FormatInt(r.job.RunID, 10) + "-" + strconv.Itoa(r.asked), Kind: kind, Updates: len(r.job.Updates) + len(r.job.Drivers),
			CanPostpone: canPostpone && left > 0, PostponesLeft: left, PostponeMinutes: max(r.job.PostponeMinutes, 1),
			CountdownSeconds: max(r.job.CountdownSeconds, 10), ProductName: cfg.ProductName, AccentColor: cfg.AccentColor,
		}
		r.st.PostponedUntil = time.Time{}
		r.report(agentproto.PatchWaitingUser, kind)
		ans, err := n.Ask(ctx, p)
		if ctx.Err() != nil {
			return false
		}
		if err != nil {
			if !errors.Is(err, ErrNoUser) {
				r.a.Log.Warn("user prompt", "err", err)
			}
			return true // nobody to ask: go ahead
		}
		if !ans.Postpone || !p.CanPostpone {
			return true
		}
		used++
		r.st.Postpones++
		minute := r.a.Minute
		if minute <= 0 {
			minute = time.Minute
		}
		wait := time.Duration(p.PostponeMinutes) * minute
		r.st.PostponedUntil = time.Now().Add(wait).UTC()
		r.report(agentproto.PatchPostponed, kind)
		if !sleep(ctx, wait) {
			return false
		}
	}
}

// resumePatchJob looks at a job left in the state folder by an earlier run:
// after the restart it asked for, the job is complete; otherwise the agent
// was stopped in the middle of it.
func (a *Agent) resumePatchJob(ctx context.Context) {
	path := filepath.Join(a.stateDir(), patchJobFile)
	var j patchJob
	if !readJSONFile(path, &j) || j.Job.RunID == 0 {
		_ = os.Remove(path)
		return
	}
	st := j.Status
	st.RunID = j.Job.RunID
	st.PostponedUntil = time.Time{}
	booted := a.bootTime()
	restarted := !booted.IsZero() && !j.BootTime.IsZero() && booted.After(j.BootTime.Add(time.Minute))
	if j.Plan != nil && !restarted && st.State == agentproto.PatchPostponed && j.Job.Deadline != nil && j.Job.Deadline.Valid() {
		a.resumeRestartPlan(ctx, j)
		return
	}
	switch {
	case (st.State == agentproto.PatchRebooting || j.Plan != nil) && restarted:
		st.RebootRequired = a.patchBackend().RebootPending(ctx)
		failed := 0
		for _, r := range st.Results {
			if !r.OK {
				failed++
			}
		}
		st.State, st.Message = agentproto.PatchCompleted, "restarted"
		if failed > 0 {
			st.State, st.Message = agentproto.PatchFailed, strconv.Itoa(failed)+" update(s) failed; restarted"
		}
	case st.State == agentproto.PatchRebooting && time.Since(j.UpdatedAt) < patchRebootGrace:
		return // the restart is still on its way
	case st.State == agentproto.PatchRebooting:
		st.State, st.Message = agentproto.PatchFailed, "the device did not restart"
	default:
		st.State, st.Message = agentproto.PatchFailed, "the agent stopped during the patch job"
	}
	_ = os.Remove(path)
	a.emit(agentproto.TypePatchStatus, st)
	a.Log.Info("patch job outcome after restart", "run", st.RunID, "state", st.State)
	go a.scanAndSend(ctx)
}

// resumeRestartPlan picks up a restart plan after the agent restarted
// (without the device restarting).
func (a *Agent) resumeRestartPlan(ctx context.Context, j patchJob) {
	a.patch.mu.Lock()
	if a.patch.running {
		a.patch.mu.Unlock()
		return
	}
	a.patch.running = true
	a.patch.mu.Unlock()
	go func() {
		r := &patchRun{a: a, job: j.Job, st: j.Status, boot: j.BootTime, plan: j.Plan}
		finished := false
		defer func() {
			if finished {
				_ = os.Remove(filepath.Join(a.stateDir(), patchJobFile))
			}
			a.patch.mu.Lock()
			a.patch.running = false
			a.patch.last = nil
			a.patch.mu.Unlock()
		}()
		finish := func(state, msg string) {
			r.report(state, msg)
			finished = true
		}
		a.Log.Info("restart plan resumed", "run", j.Job.RunID, "at", j.Plan.At.UTC())
		if !r.waitRestart(ctx, j.Status.Message) {
			return
		}
		r.restartNow(ctx, j.Status.Message, finish)
	}()
}

func (a *Agent) bootTime() time.Time {
	if a.BootTime != nil {
		return a.BootTime()
	}
	return bootTime()
}

func readJSONFile(path string, v any) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return json.Unmarshal(raw, v) == nil
}

// validCachedFile checks a cached file entry of a patch job.
func validCachedFile(f agentproto.CachedFile) bool {
	return patchIDRE.MatchString(f.UpdateID) && (f.Leaf == "" || patchIDRE.MatchString(f.Leaf)) &&
		sha256HexRE.MatchString(strings.ToLower(f.SHA256)) && repoFileNameRE.MatchString(f.Name) && f.Size >= 0 && f.Size <= maxWUFileSize
}

// stageCached fetches the cached update files from the server (or a
// distribution server) and hands them to the update system. It returns the
// updates still to install and the results of updates done or failed here:
// with CacheOnly (or on a device that always scans offline) an update whose
// files Windows won't take is added as packages by the agent itself, or
// fails; otherwise Windows downloads it from Microsoft.
func (a *Agent) stageCached(ctx context.Context, be PatchBackend, job agentproto.PatchInstall, progress func(string)) ([]string, []agentproto.PatchResult, bool, func()) {
	noop := func() {}
	stager, ok := be.(PatchStager)
	if !ok {
		return job.Updates, nil, false, noop
	}
	dir, err := os.MkdirTemp(a.stateDir(), "wucache-")
	if err != nil {
		a.Log.Warn("update cache folder", "err", err)
		return job.Updates, nil, false, noop
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	want := map[string]bool{}
	for _, id := range job.Updates {
		want[strings.ToLower(id)] = true
	}
	files := map[string]map[string][]string{}
	broken := map[string]error{}
	for i, f := range job.Cache {
		id := strings.ToLower(f.UpdateID)
		if !want[id] || broken[id] != nil {
			continue
		}
		progress(fmt.Sprintf("fetching %s from the server cache", f.Name))
		sub := filepath.Join(dir, strconv.Itoa(i))
		dst := filepath.Join(sub, f.Name)
		err := os.Mkdir(sub, 0o700)
		if err == nil {
			err = a.downloadSigned(ctx, agentproto.PathWUCache+strings.ToLower(f.SHA256), f.SHA256, f.Size, dst)
		}
		if err != nil {
			broken[id] = fmt.Errorf("fetch %s from the server cache: %w", f.Name, err)
			delete(files, id)
			continue
		}
		if files[id] == nil {
			files[id] = map[string][]string{}
		}
		leaf := strings.ToLower(f.Leaf)
		files[id][leaf] = append(files[id][leaf], dst)
	}
	noMicrosoft := job.CacheOnly || a.patchConfig().OfflineScan == agentproto.OfflineScanAlways
	installed := map[string]bool{}
	reboot := false
	if len(files) > 0 {
		progress(fmt.Sprintf("handing %d cached update(s) to Windows Update", len(files)))
		pi, canInstall := be.(PackageInstaller)
		for id, err := range stager.Stage(ctx, files) {
			if err == nil {
				continue
			}
			var unstaged *UnstagedError
			if canInstall && noMicrosoft && errors.As(err, &unstaged) {
				// Windows won't take the files (the offline catalog lacks the
				// file data of bundled updates): add the packages directly.
				all := offeredPackages(files[id], unstaged.Offered)
				progress(fmt.Sprintf("installing update %s from its packages", id))
				r, perr := false, errors.New("Windows lists none of the cached files")
				if len(all) > 0 {
					r, perr = pi.InstallPackages(ctx, all)
				}
				reboot = reboot || r // a partial install may still need one
				if perr == nil {
					installed[id] = true
					a.Log.Info("cached update installed from its packages", "update", id, "reboot", r)
					continue
				}
				err = fmt.Errorf("%w; install the packages: %w", err, perr)
			}
			broken[id] = err
		}
	}
	var ids []string
	var done []agentproto.PatchResult
	for _, id := range job.Updates {
		if installed[strings.ToLower(id)] {
			done = append(done, agentproto.PatchResult{ID: id, OK: true})
			continue
		}
		err := broken[strings.ToLower(id)]
		if err == nil {
			ids = append(ids, id)
			continue
		}
		a.Log.Warn("cached update", "update", id, "err", err)
		if noMicrosoft {
			done = append(done, agentproto.PatchResult{ID: id, Error: err.Error()})
		} else {
			ids = append(ids, id) // Windows downloads it from Microsoft
		}
	}
	return ids, done, reboot, cleanup
}

// jobWithoutSecrets is a job as it may be written to disk: without BIOS
// passwords (a resumed job never installs again).
func jobWithoutSecrets(job agentproto.PatchInstall) agentproto.PatchInstall {
	if len(job.Drivers) == 0 {
		return job
	}
	job.Drivers = slices.Clone(job.Drivers)
	for i := range job.Drivers {
		job.Drivers[i].BIOSPassword = ""
	}
	return job
}
