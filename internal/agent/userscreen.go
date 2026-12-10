package agent

// What the logged-on user sees while FleetWarden works on the device: a
// progress screen (a window or full screen, optionally locked) while updates
// install, short activity notifications for software, and the restart plan
// of the "deadline" reboot policy (pick a time, a warning before the
// restart and a countdown that stays on screen at the end).

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Progress phases.
const (
	PhasePreparing   = "preparing"
	PhaseDownloading = "downloading"
	PhaseInstalling  = "installing"
	PhaseDrivers     = "drivers"
	PhaseDone        = "done"
	PhaseFailed      = "failed"
)

// ProgressState is the progress screen of a running job.
type ProgressState struct {
	ID   string `json:"id"`
	Mode string `json:"mode"` // agentproto.ScreenWindow or ScreenFullscreen
	Lock bool   `json:"lock,omitempty"`
	// Phase is one of the Phase constants; Percent runs from 0 to 100.
	Phase   string  `json:"phase"`
	Percent float64 `json:"percent"`
	// Index and Total number the update being worked on (1-based).
	Index int    `json:"index,omitempty"`
	Total int    `json:"total,omitempty"`
	Title string `json:"title,omitempty"`
	// EtaSeconds is the estimated time left; 0 while unknown.
	EtaSeconds int `json:"etaSeconds,omitempty"`
	// RebootLikely says a restart will probably follow; RebootRequired
	// says it does (when done).
	RebootLikely   bool `json:"rebootLikely,omitempty"`
	RebootRequired bool `json:"rebootRequired,omitempty"`
	Updates        int  `json:"updates"`
	Installed      int  `json:"installed,omitempty"`
	Failed         int  `json:"failed,omitempty"`
	// StartedAt is RFC 3339 (the tray parses strings, not JSON dates).
	StartedAt   string `json:"startedAt"`
	ProductName string `json:"productName,omitempty"`
	AccentColor string `json:"accentColor,omitempty"`
}

// Activity is a short notification about what FleetWarden does.
type Activity struct {
	ID string `json:"id"`
	// Kind is "software" or "updates"; Action "install", "uninstall" or
	// "update"; State "running", "done" or "failed".
	Kind        string `json:"kind"`
	Action      string `json:"action"`
	Name        string `json:"name,omitempty"`
	Count       int    `json:"count,omitempty"`
	State       string `json:"state"`
	ProductName string `json:"productName,omitempty"`
	AccentColor string `json:"accentColor,omitempty"`
}

// Restart plan phases.
const (
	RestartAsk     = "ask"     // the user picks a time (or restarts now)
	RestartPlanned = "planned" // a time is set; nothing on screen
	RestartWarn    = "warn"    // a notification that can be dismissed
	RestartFinal   = "final"   // a countdown that stays on screen
)

// RestartPlan is the restart of the deadline policy as the tray shows it.
// Times are RFC 3339.
type RestartPlan struct {
	ID           string `json:"id"`
	Phase        string `json:"phase"`
	At           string `json:"at"` // when the restart happens
	By           string `json:"by"` // the latest time the user may pick
	WarnMinutes  int    `json:"warnMinutes"`
	FinalMinutes int    `json:"finalMinutes"`
	Updates      int    `json:"updates,omitempty"`
	ProductName  string `json:"productName,omitempty"`
	AccentColor  string `json:"accentColor,omitempty"`
}

// RestartAnswer is the user's choice about a restart plan: Now, or a new
// time At (Ack only closes the question and keeps the time).
type RestartAnswer struct {
	ID  string
	Now bool
	At  time.Time
	Ack bool
}

// UserScreens shows progress, activity and restart plans to the logged-on
// users. The tray hub implements it.
type UserScreens interface {
	// Progress shows or updates the progress screen; nil hides it.
	Progress(p *ProgressState)
	// Activity shows a short notification.
	Activity(a Activity)
	// RestartPlan shows the plan; nil removes it.
	RestartPlan(p *RestartPlan)
	// RestartAnswers delivers the users' choices.
	RestartAnswers() <-chan RestartAnswer
	// UserPresent reports whether someone is logged on to see the screens.
	UserPresent() bool
}

func (a *Agent) screens() UserScreens {
	s, _ := a.Notify.(UserScreens)
	return s
}

// PatchStep is what an update backend is working on, for the progress
// screen. From and To are the part of the backend's work this step covers
// (0-1); Fraction is how far the step is when known, and the screen creeps
// toward Ceiling over Expect while nothing new is reported.
type PatchStep struct {
	Phase        string
	Index, Total int
	Title        string
	From, To     float64
	Fraction     float64
	Ceiling      float64
	Expect       time.Duration
	RebootLikely bool
}

// ProgressInstaller is a PatchBackend that reports detailed progress.
type ProgressInstaller interface {
	// InstallSteps is Install with a step callback instead of messages.
	InstallSteps(ctx context.Context, ids []string, step func(PatchStep)) ([]agentproto.PatchResult, bool, error)
}

// progressTracker turns steps into a smooth percentage and a time estimate
// and sends them to the screen and the server.
type progressTracker struct {
	mu        sync.Mutex
	st        ProgressState
	step      PatchStep
	stepAt    time.Time
	segFrom   float64 // the part of the job the backend's steps cover
	segTo     float64
	start     time.Time
	eta       float64 // smoothed seconds
	now       func() time.Time
	show      func(*ProgressState)
	stop      chan struct{}
	stopped   bool
	lastShown float64
}

func newProgressTracker(st ProgressState, show func(*ProgressState), now func() time.Time) *progressTracker {
	if now == nil {
		now = time.Now
	}
	t := &progressTracker{st: st, show: show, now: now, start: now(), stop: make(chan struct{}), segTo: 1}
	t.st.StartedAt = t.start.UTC().Format(time.RFC3339)
	t.step = PatchStep{Phase: st.Phase, Ceiling: 0}
	t.stepAt = t.start
	return t
}

// run refreshes the screen every interval until finish.
func (t *progressTracker) run(every time.Duration) {
	tk := time.NewTicker(every)
	defer tk.Stop()
	for {
		select {
		case <-t.stop:
			return
		case <-tk.C:
			t.push()
		}
	}
}

// segment sets the part of the job the next steps cover.
func (t *progressTracker) segment(from, to float64) {
	t.mu.Lock()
	t.segFrom, t.segTo = clamp01(from), clamp01(to)
	t.mu.Unlock()
}

// setStep records what the backend works on now.
func (t *progressTracker) setStep(s PatchStep) {
	t.mu.Lock()
	if s.Ceiling < s.Fraction {
		s.Ceiling = s.Fraction
	}
	if s.Ceiling == 0 && s.Fraction == 0 {
		s.Ceiling = 1
	}
	t.step, t.stepAt = s, t.now()
	t.st.Phase = s.Phase
	t.st.Index, t.st.Total, t.st.Title = s.Index, s.Total, s.Title
	if s.RebootLikely {
		t.st.RebootLikely = true
	}
	t.mu.Unlock()
	t.push()
}

// percent computes the job percentage at now (lock held).
func (t *progressTracker) percent(now time.Time) float64 {
	s := t.step
	in := clamp01(s.Fraction)
	if s.Ceiling > in && s.Expect > 0 {
		x := now.Sub(t.stepAt).Seconds() / s.Expect.Seconds()
		in += (s.Ceiling - in) * 0.92 * (1 - math.Exp(-x*1.6))
	}
	part := s.From + (s.To-s.From)*clamp01(in)
	return 100 * (t.segFrom + (t.segTo-t.segFrom)*clamp01(part))
}

// push sends the current state when it changed enough.
func (t *progressTracker) push() {
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		return
	}
	now := t.now()
	p := math.Max(t.percent(now), t.st.Percent) // never backwards
	t.st.Percent = math.Min(p, 99.5)
	elapsed := now.Sub(t.start).Seconds()
	if t.st.Percent >= 3 && elapsed >= 20 {
		left := elapsed * (100 - t.st.Percent) / t.st.Percent
		if t.eta == 0 {
			t.eta = left
		} else {
			t.eta = 0.8*t.eta + 0.2*left
		}
		t.st.EtaSeconds = int(math.Ceil(t.eta/10) * 10)
	}
	st := t.st
	t.lastShown = st.Percent
	show := t.show
	t.mu.Unlock()
	if show != nil {
		show(&st)
	}
}

// Percent is the rounded percentage, for the job status.
func (t *progressTracker) Percent() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return int(t.st.Percent)
}

// finish shows the outcome; the screen keeps it until the tray closes it.
func (t *progressTracker) finish(phase string, installed, failed int, reboot bool) {
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		return
	}
	t.stopped = true
	close(t.stop)
	t.st.Phase, t.st.EtaSeconds = phase, 0
	if phase == PhaseDone {
		t.st.Percent = 100
	}
	t.st.Installed, t.st.Failed, t.st.RebootRequired = installed, failed, reboot
	t.st.Lock = false // a finished job never keeps the screen locked
	st := t.st
	show := t.show
	t.mu.Unlock()
	if show != nil {
		show(&st)
	}
}

func clamp01(f float64) float64 {
	switch {
	case math.IsNaN(f) || f < 0:
		return 0
	case f > 1:
		return 1
	}
	return f
}
