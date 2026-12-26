package agent

import (
	"context"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

func TestProgressTrackerSmoothAndMonotonic(t *testing.T) {
	now := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	var shown []ProgressState
	tr := newProgressTracker(ProgressState{ID: "1", Mode: agentproto.ScreenWindow, Phase: PhasePreparing, Updates: 2},
		func(p *ProgressState) { shown = append(shown, *p) }, func() time.Time { return now })
	tr.segment(0, 0.8)
	tr.setStep(PatchStep{Phase: PhaseDownloading, Index: 1, Total: 2, Title: "KB1", From: 0, To: 0.5, Fraction: 0, Ceiling: 0.5, Expect: time.Minute})
	if p := shown[len(shown)-1].Percent; p != 0 {
		t.Fatalf("start = %v", p)
	}
	now = now.Add(time.Minute)
	tr.push()
	p1 := shown[len(shown)-1].Percent
	// Creeps toward the ceiling (0.5 of 0.5 of 0.8 = 20%) without reaching it.
	if p1 <= 5 || p1 >= 20 {
		t.Fatalf("after a minute = %v, want between 5 and 20", p1)
	}
	if shown[len(shown)-1].EtaSeconds == 0 {
		t.Fatal("no time estimate after a minute")
	}
	// A lower report never moves the bar back.
	tr.setStep(PatchStep{Phase: PhaseDownloading, Index: 1, Total: 2, From: 0, To: 0.5, Fraction: 0.1, Ceiling: 0.5, Expect: time.Minute})
	if p := shown[len(shown)-1].Percent; p < p1 {
		t.Fatalf("went back from %v to %v", p1, p)
	}
	tr.setStep(PatchStep{Phase: PhaseInstalling, Index: 2, Total: 2, Title: "KB2", From: 0.5, To: 1, Fraction: 1, RebootLikely: true})
	last := shown[len(shown)-1]
	if last.Percent != 80 || last.Phase != PhaseInstalling || last.Title != "KB2" || !last.RebootLikely {
		t.Fatalf("installing = %+v", last)
	}
	tr.finish(PhaseDone, 2, 0, true)
	last = shown[len(shown)-1]
	if last.Percent != 100 || last.Phase != PhaseDone || !last.RebootRequired || last.Lock || last.EtaSeconds != 0 {
		t.Fatalf("done = %+v", last)
	}
	n := len(shown)
	tr.push()
	if len(shown) != n {
		t.Fatal("a finished tracker still pushes")
	}
}

// fakeScreens records what the user would see and answers restart plans.
type fakeScreens struct {
	mu       sync.Mutex
	progress []ProgressState
	ended    int
	activity []Activity
	plans    []RestartPlan
	answers  chan RestartAnswer
	present  bool
	// onPlan is called (outside the lock) for every plan shown.
	onPlan func(p RestartPlan)
}

func newFakeScreens() *fakeScreens {
	return &fakeScreens{answers: make(chan RestartAnswer, 8), present: true}
}

func (f *fakeScreens) Ask(context.Context, Prompt) (Answer, error) { return Answer{}, nil }

func (f *fakeScreens) Progress(p *ProgressState) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p == nil {
		f.ended++
		return
	}
	f.progress = append(f.progress, *p)
}

func (f *fakeScreens) Activity(a Activity) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.activity = append(f.activity, a)
}

func (f *fakeScreens) RestartPlan(p *RestartPlan) {
	if p == nil {
		return
	}
	f.mu.Lock()
	f.plans = append(f.plans, *p)
	fn := f.onPlan
	f.mu.Unlock()
	if fn != nil {
		fn(*p)
	}
}

func (f *fakeScreens) RestartAnswers() <-chan RestartAnswer { return f.answers }

func (f *fakeScreens) UserPresent() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.present
}

func (f *fakeScreens) phases() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, p := range f.plans {
		if len(out) == 0 || out[len(out)-1] != p.Phase {
			out = append(out, p.Phase)
		}
	}
	return out
}

// stepPatches is a backend with detailed progress.
type stepPatches struct {
	mu      sync.Mutex
	reboots int
}

func (b *stepPatches) Scan(context.Context) (agentproto.PatchScanResult, error) {
	return agentproto.PatchScanResult{}, nil
}

func (b *stepPatches) Install(ctx context.Context, ids []string, progress func(string)) ([]agentproto.PatchResult, bool, error) {
	return b.InstallSteps(ctx, ids, func(PatchStep) {})
}

func (b *stepPatches) InstallSteps(_ context.Context, ids []string, step func(PatchStep)) ([]agentproto.PatchResult, bool, error) {
	var res []agentproto.PatchResult
	for i, id := range ids {
		step(PatchStep{Phase: PhaseInstalling, Index: i + 1, Total: len(ids), Title: "Update " + id, From: 0, To: 1,
			Fraction: float64(i) / float64(len(ids)), Ceiling: float64(i+1) / float64(len(ids)), Expect: time.Second, RebootLikely: true})
		res = append(res, agentproto.PatchResult{ID: id, OK: true})
	}
	return res, true, nil
}

func (b *stepPatches) RebootPending(context.Context) bool { return false }

func (b *stepPatches) Reboot(context.Context, string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reboots++
	return nil
}

func (b *stepPatches) Configure(agentproto.PatchConfig) error { return nil }

func (b *stepPatches) rebooted() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reboots
}

var testBoot = time.Date(2026, 12, 9, 7, 0, 0, 0, time.UTC)

func screenAgent(t *testing.T, be PatchBackend, scr *fakeScreens) (*Agent, chan agentproto.PatchStatus) {
	t.Helper()
	sent := make(chan agentproto.PatchStatus, 100)
	a := &Agent{StateDir: t.TempDir(), Patches: be, Notify: scr, Minute: 20 * time.Millisecond, Drivers: nopDrivers{},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), BootTime: func() time.Time { return testBoot }}
	a.attachPatchSession(func(typ string, v any) bool {
		if st, ok := v.(agentproto.PatchStatus); ok {
			sent <- st
		}
		return true
	})
	a.patch.cfg = agentproto.PatchConfig{ProductName: "Acme IT", AccentColor: "#ff6600", NotifyActivity: true}
	return a, sent
}

type nopDrivers struct{}

func (nopDrivers) Scan(context.Context) ([]agentproto.DriverUpdate, error) { return nil, nil }
func (nopDrivers) Install(context.Context, agentproto.DriverInstall, []string) (bool, string, error) {
	return false, "", nil
}
func (nopDrivers) Configure(bool) error { return nil }

// waitReboots waits for the backend to see n restarts: the agent reports
// "rebooting" before it calls Reboot, so the status can arrive first.
func waitReboots(b *stepPatches, n int) int {
	deadline := time.Now().Add(5 * time.Second)
	for b.rebooted() < n && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	return b.rebooted()
}

func waitFinal(t *testing.T, sent chan agentproto.PatchStatus) []agentproto.PatchStatus {
	t.Helper()
	var all []agentproto.PatchStatus
	timeout := time.After(10 * time.Second)
	for {
		select {
		case st := <-sent:
			all = append(all, st)
			if agentproto.PatchFinished(st.State) || st.State == agentproto.PatchRebooting {
				return all
			}
		case <-timeout:
			t.Fatalf("no final status; got %+v", all)
		}
	}
}

func TestPatchJobProgressScreenAndDeadlineRestart(t *testing.T) {
	be := &stepPatches{}
	scr := newFakeScreens()
	a, sent := screenAgent(t, be, scr)
	// The user picks a time 2 "minutes" from now on the first question.
	scr.onPlan = func(p RestartPlan) {
		if p.Phase == RestartAsk {
			scr.answers <- RestartAnswer{ID: p.ID, At: time.Now().Add(2 * a.Minute)}
		}
	}
	job := agentproto.PatchInstall{RunID: 41, Updates: []string{"a", "b", "c"}, Reboot: agentproto.RebootPrompt,
		Screen:   &agentproto.PatchScreen{Mode: agentproto.ScreenFullscreen, Lock: true},
		Deadline: &agentproto.RestartDeadline{MaxMinutes: 60, WarnMinutes: 1, FinalMinutes: 1}}
	a.patch.running = true
	start := time.Now()
	a.runPatchJob(context.Background(), job)
	all := waitFinal(t, sent)
	last := all[len(all)-1]
	if last.State != agentproto.PatchRebooting || waitReboots(be, 1) != 1 {
		t.Fatalf("last status %+v, reboots %d", last, be.rebooted())
	}
	if el := time.Since(start); el > 20*a.Minute {
		t.Fatalf("restart after %v: the picked time was not used", el)
	}
	if last.RestartBy.IsZero() || last.RestartAt.After(last.RestartBy) {
		t.Fatalf("restart times %v / %v", last.RestartAt, last.RestartBy)
	}
	var postponed bool
	for _, st := range all {
		postponed = postponed || (st.State == agentproto.PatchPostponed && !st.PostponedUntil.IsZero())
	}
	if !postponed {
		t.Fatalf("no postponed status while waiting: %+v", all)
	}
	// Phases: the question, then (after the answer) warning and countdown.
	if got := scr.phases(); len(got) < 3 || got[0] != RestartAsk || got[len(got)-1] != RestartFinal {
		t.Fatalf("plan phases %v", got)
	}
	scr.mu.Lock()
	defer scr.mu.Unlock()
	if len(scr.progress) < 3 {
		t.Fatalf("progress updates: %d", len(scr.progress))
	}
	first, done := scr.progress[0], scr.progress[len(scr.progress)-1]
	if first.Mode != agentproto.ScreenFullscreen || !first.Lock || first.Updates != 3 || first.ProductName != "Acme IT" {
		t.Fatalf("first progress %+v", first)
	}
	if done.Phase != PhaseDone || done.Percent != 100 || done.Installed != 3 || !done.RebootRequired || done.Lock {
		t.Fatalf("final progress %+v", done)
	}
	if len(scr.activity) != 0 {
		t.Fatalf("activity with a progress screen: %+v", scr.activity)
	}
}

func TestDeadlineRestartNowAndActivity(t *testing.T) {
	be := &stepPatches{}
	scr := newFakeScreens()
	a, sent := screenAgent(t, be, scr)
	scr.onPlan = func(p RestartPlan) {
		if p.Phase == RestartAsk {
			scr.answers <- RestartAnswer{ID: "other", Now: true} // another job: ignored
			scr.answers <- RestartAnswer{ID: p.ID, Now: true}
		}
	}
	job := agentproto.PatchInstall{RunID: 42, Updates: []string{"a"}, Reboot: agentproto.RebootPrompt,
		Deadline: &agentproto.RestartDeadline{MaxMinutes: 600, WarnMinutes: 30, FinalMinutes: 5}}
	a.patch.running = true
	start := time.Now()
	a.runPatchJob(context.Background(), job)
	waitFinal(t, sent)
	if be.rebooted() != 1 || time.Since(start) > 5*time.Second {
		t.Fatalf("restart now: reboots %d after %v", be.rebooted(), time.Since(start))
	}
	scr.mu.Lock()
	defer scr.mu.Unlock()
	if len(scr.progress) != 0 {
		t.Fatalf("progress without a screen: %d", len(scr.progress))
	}
	if len(scr.activity) != 2 || scr.activity[0].State != "running" || scr.activity[1].State != "done" || scr.activity[0].Count != 1 {
		t.Fatalf("activity %+v", scr.activity)
	}
}

func TestDeadlineRestartWithoutUserIsImmediate(t *testing.T) {
	be := &stepPatches{}
	scr := newFakeScreens()
	scr.present = false
	a, sent := screenAgent(t, be, scr)
	job := agentproto.PatchInstall{RunID: 43, Updates: []string{"a"}, Reboot: agentproto.RebootPrompt,
		Deadline: &agentproto.RestartDeadline{MaxMinutes: 600, WarnMinutes: 30, FinalMinutes: 5}}
	a.patch.running = true
	a.runPatchJob(context.Background(), job)
	waitFinal(t, sent)
	if be.rebooted() != 1 || len(scr.phases()) != 0 {
		t.Fatalf("reboots %d, plans %v", be.rebooted(), scr.phases())
	}
}

func TestDeadlineCapsPickedTimeAndResumes(t *testing.T) {
	be := &stepPatches{}
	scr := newFakeScreens()
	a, sent := screenAgent(t, be, scr)
	a.Minute = time.Hour // nothing happens by itself during the test
	ctx, cancel := context.WithCancel(context.Background())
	scr.onPlan = func(p RestartPlan) {
		if p.Phase == RestartAsk {
			scr.answers <- RestartAnswer{ID: p.ID, At: time.Now().Add(1000 * time.Hour)} // past the deadline (720 test hours)
		}
	}
	job := agentproto.PatchInstall{RunID: 44, Updates: []string{"a"}, Reboot: agentproto.RebootPrompt,
		Deadline: &agentproto.RestartDeadline{MaxMinutes: 12 * 60, WarnMinutes: 30, FinalMinutes: 5}}
	a.patch.running = true
	done := make(chan struct{})
	go func() { a.runPatchJob(ctx, job); close(done) }()
	var st agentproto.PatchStatus
	for st.Postpones == 0 {
		select {
		case st = <-sent:
		case <-time.After(5 * time.Second):
			t.Fatal("no answer recorded")
		}
	}
	if !st.RestartAt.Equal(st.RestartBy) {
		t.Fatalf("picked time not capped: at %v by %v", st.RestartAt, st.RestartBy)
	}
	if d := time.Until(st.RestartBy); d < 11*time.Hour*60 || d > 12*time.Hour*60 {
		t.Fatalf("deadline in %v", d)
	}
	cancel() // the agent stops
	<-done
	if be.rebooted() != 0 {
		t.Fatal("restarted while stopping")
	}
	// The next start picks the plan up again from the job file.
	a2, sent2 := screenAgent(t, be, newFakeScreens())
	a2.StateDir = a.StateDir
	a2.Minute = time.Hour
	scr2 := a2.Notify.(*fakeScreens)
	plans := make(chan RestartPlan, 4)
	scr2.onPlan = func(p RestartPlan) { plans <- p }
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	a2.resumePatchJob(ctx2)
	select {
	case p := <-plans:
		if p.Phase != RestartPlanned || p.ID != strconv.Itoa(44) {
			t.Fatalf("resumed plan %+v", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("plan not resumed")
	}
	scr2.answers <- RestartAnswer{ID: "44", Now: true}
	all := waitFinal(t, sent2)
	if all[len(all)-1].State != agentproto.PatchRebooting || waitReboots(be, 1) != 1 {
		t.Fatalf("after resume: %+v, reboots %d", all[len(all)-1], be.rebooted())
	}
}
