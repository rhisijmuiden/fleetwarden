package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agent"
	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// fakeScreens is a tray that shows progress and restarts right away when
// a restart plan asks.
type fakeScreens struct {
	fakeNotifier
	smu      sync.Mutex
	progress []agent.ProgressState
	plans    []agent.RestartPlan
	activity []agent.Activity
	answers  chan agent.RestartAnswer
}

func (f *fakeScreens) Progress(p *agent.ProgressState) {
	if p == nil {
		return
	}
	f.smu.Lock()
	defer f.smu.Unlock()
	f.progress = append(f.progress, *p)
}

func (f *fakeScreens) Activity(a agent.Activity) {
	f.smu.Lock()
	defer f.smu.Unlock()
	f.activity = append(f.activity, a)
}

func (f *fakeScreens) RestartPlan(p *agent.RestartPlan) {
	if p == nil {
		return
	}
	f.smu.Lock()
	f.plans = append(f.plans, *p)
	f.smu.Unlock()
	if p.Phase == agent.RestartAsk {
		f.answers <- agent.RestartAnswer{ID: p.ID, Now: true}
	}
}

func (f *fakeScreens) RestartAnswers() <-chan agent.RestartAnswer { return f.answers }
func (f *fakeScreens) UserPresent() bool                          { return true }

func TestUserScreenPolicyAndDeadlineRestart(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()

	pol := allDayPolicy("Screens")
	pol["reboot"] = "deadline"
	pol["userScreen"] = map[string]any{"notifyActivity": true, "screen": "fullscreen", "lock": "feature", "restartMaxHours": 100}
	if code := admin.do("POST", "/api/v1/patches/policies", pol, nil); code != 400 {
		t.Fatalf("deadline over 72 hours: %d", code)
	}
	pol["userScreen"] = map[string]any{"notifyActivity": true, "screen": "fullscreen", "lock": "feature", "restartMaxHours": 12,
		"restartWarnMinutes": 5, "restartFinalMinutes": 10}
	if code := admin.do("POST", "/api/v1/patches/policies", pol, nil); code != 400 {
		t.Fatalf("countdown longer than the warning: %d", code)
	}
	pol["userScreen"] = map[string]any{"notifyActivity": true, "screen": "fullscreen", "lock": "feature", "restartMaxHours": 12}
	var pv policyView
	if code := admin.do("POST", "/api/v1/patches/policies", pol, &pv); code != 201 || pv.Reboot != "deadline" ||
		pv.UserScreen.RestartWarnMinutes != 30 || pv.UserScreen.RestartFinalMinutes != 5 || pv.UserScreen.Screen != "fullscreen" {
		t.Fatalf("create policy: %d %+v", code, pv)
	}
	var defs struct {
		Defaults store.PatchPolicy `json:"defaults"`
	}
	if admin.do("GET", "/api/v1/patches/policies", nil, &defs); defs.Defaults.Reboot != "deadline" || defs.Defaults.UserScreen.RestartMaxHours != 12 {
		t.Errorf("defaults: %+v", defs.Defaults)
	}
	if code := admin.do("PUT", "/api/v1/groups/1", map[string]any{"name": "Default", "updateRing": 1, "patchPolicyId": pv.ID}, nil); code != 200 {
		t.Fatalf("assign policy: %d", code)
	}

	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-SCREEN", false)
	fp := &fakePatches{reboot: true, missing: []agentproto.PatchUpdate{
		{ID: "33333333-cccc", Title: "Windows 11, version 25H2", Category: "feature", RebootRequired: true},
	}}
	fs := &fakeScreens{answers: make(chan agent.RestartAnswer, 4)}
	a.Patches, a.Notify, a.Minute = fp, fs, 10*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "PC-SCREEN")
	waitFor(t, "activity setting", func() bool {
		fp.mu.Lock()
		defer fp.mu.Unlock()
		return fp.cfg.Managed && fp.cfg.NotifyActivity
	})
	admin.do("POST", "/api/v1/devices/"+d.ID+"/patches/scan", nil, nil) // a scan with the new settings
	waitFor(t, "scan", func() bool {
		var dp devicePatchesView
		admin.do("GET", "/api/v1/devices/"+d.ID+"/patches", nil, &dp)
		return dp.ScanAt != nil && len(dp.Updates) == 1
	})
	var mr store.PatchRun
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/patches/install", map[string]any{"updateIds": []string{"33333333-cccc"}}, &mr); code != 202 {
		t.Fatalf("install: %d", code)
	}
	var runs []store.PatchRun
	waitFor(t, "restart", func() bool {
		admin.do("GET", "/api/v1/patches/runs?device="+d.ID, nil, &runs)
		return len(runs) == 1 && runs[0].State == agentproto.PatchRebooting
	})
	r := runs[0]
	// 12 hours of 10 ms test minutes: the deadline is about 7 s after the install.
	if r.RestartBy == nil || r.RestartBy.Sub(r.StartedAt) < 5*time.Second || r.RestartAt == nil || r.Progress != 100 {
		t.Errorf("run: %+v", r)
	}
	fs.smu.Lock()
	defer fs.smu.Unlock()
	if len(fs.progress) == 0 || !fs.progress[0].Lock || fs.progress[0].Mode != "fullscreen" {
		t.Fatalf("progress: %+v", fs.progress)
	}
	if last := fs.progress[len(fs.progress)-1]; last.Phase != agent.PhaseDone || last.Lock || !last.RebootRequired {
		t.Errorf("last progress: %+v", last)
	}
	if len(fs.plans) == 0 || fs.plans[0].Phase != agent.RestartAsk {
		t.Errorf("plans: %+v", fs.plans)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	for _, p := range fs.prompts {
		if p.Kind == agent.PromptReboot {
			t.Errorf("old reboot prompt with the deadline policy: %+v", p)
		}
	}
}
