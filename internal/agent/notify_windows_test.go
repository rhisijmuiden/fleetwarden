//go:build windows

package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
)

var testPipes atomic.Int32

func testPipe(t *testing.T) (*trayHub, string) {
	t.Helper()
	// A pipe per test: the previous test's listener may still be closing.
	name := fmt.Sprintf(`FleetWardenAgent.Tray.test-%d-%d`, os.Getpid(), testPipes.Add(1))
	l, err := listenTray(`\\.\pipe\` + name)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := newTrayHub(nil)
	h.session = pipeClientSession
	go h.Serve(ctx, l)
	return h, name
}

// TestTrayNamedPipe runs the tray protocol over a real named pipe.
func TestTrayNamedPipe(t *testing.T) {
	h, name := testPipe(t)
	c, err := winio.DialPipe(`\\.\pipe\`+name, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintln(c, `{"type":"hello","lang":"en-US"}`)
	waitClients(t, h, 1)
	clients, _ := h.snapshot()
	t.Logf("tray session %d, active sessions %v", clients[0].session, activeSessions())

	got := make(chan Answer, 1)
	go func() {
		ans, err := h.Ask(context.Background(), Prompt{ID: "5-1", Kind: PromptInstall, Updates: 2, CanPostpone: true, PostponesLeft: 1, PostponeMinutes: 15, CountdownSeconds: 60})
		if err != nil {
			t.Error(err)
		}
		got <- ans
	}()
	r := bufio.NewScanner(c)
	if !r.Scan() {
		t.Fatal(r.Err())
	}
	var m trayMsg
	if err := json.Unmarshal(r.Bytes(), &m); err != nil || m.Type != "prompt" || m.Prompt.ID != "5-1" {
		t.Fatalf("prompt = %s (%v)", r.Bytes(), err)
	}
	fmt.Fprintln(c, `{"type":"answer","id":"5-1","postpone":true}`)
	if ans := <-got; !ans.Postpone {
		t.Fatal("expected postpone")
	}
}

// TestTrayApp starts the real tray app (FW_TRAY_EXE) against a test pipe.
// Nobody clicks, so the pop-up answers "now" when its countdown ends.
func TestTrayApp(t *testing.T) {
	exe := os.Getenv("FW_TRAY_EXE")
	if exe == "" {
		t.Skip("FW_TRAY_EXE not set")
	}
	h, name := testPipe(t)
	h.grace = time.Minute
	cmd := exec.Command(exe, "--pipe", name)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	start := time.Now()
	ans, err := h.Ask(context.Background(), Prompt{ID: "6-1", Kind: PromptReboot, CanPostpone: true, PostponesLeft: 1, PostponeMinutes: 30, CountdownSeconds: 5, ProductName: "FleetWarden CI", AccentColor: "#12A150"})
	if err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	t.Logf("tray answered %+v after %s", ans, took)
	if ans.Postpone || took > 40*time.Second {
		t.Fatalf("the tray app did not answer at the end of its countdown (answer %+v after %s)", ans, took)
	}
}

// TestTrayAppUserScreens sends the real tray app a progress screen (window,
// locked full screen, done), activity notifications and every phase of a
// restart plan, and checks that it keeps running (a XAML or layout error
// ends the app).
func TestTrayAppUserScreens(t *testing.T) {
	exe := os.Getenv("FW_TRAY_EXE")
	if exe == "" {
		t.Skip("FW_TRAY_EXE not set")
	}
	h, name := testPipe(t)
	cmd := exec.Command(exe, "--pipe", name)
	var stderr lockedBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	defer cmd.Process.Kill()
	for i := 0; ; i++ {
		if c, _ := h.snapshot(); len(c) == 1 {
			break
		}
		if i > 300 {
			t.Fatal("the tray app did not connect")
		}
		time.Sleep(100 * time.Millisecond)
	}
	alive := func(step string) {
		t.Helper()
		select {
		case err := <-exited:
			t.Fatalf("the tray app stopped after %s: %v\n%s", step, err, stderr.String())
		case <-time.After(1500 * time.Millisecond):
		}
		if out := stderr.String(); strings.Contains(out, "FleetWardenTray") {
			t.Fatalf("the tray app reported an error after %s:\n%s", step, out)
		}
	}
	now := time.Now().UTC()
	st := ProgressState{ID: "7", Mode: "window", Phase: PhaseDownloading, Percent: 12, Index: 1, Total: 2, Title: "KB5072033", Updates: 2,
		StartedAt: now.Format(time.RFC3339), ProductName: "FleetWarden CI", AccentColor: "#12A150"}
	h.Progress(&st)
	alive("a progress window")
	st.Mode, st.Lock, st.Phase, st.Percent, st.EtaSeconds, st.RebootLikely = "fullscreen", true, PhaseInstalling, 57, 420, true
	h.Progress(&st)
	alive("a locked full screen")
	st.Phase, st.Percent, st.Installed, st.RebootRequired, st.Lock = PhaseDone, 100, 2, true, false
	h.Progress(&st)
	alive("a finished full screen")
	h.Progress(nil)
	h.Activity(Activity{ID: "software-1", Kind: "software", Action: "install", Name: "7-Zip", State: "running"})
	alive("an activity notification")
	h.Activity(Activity{ID: "software-1", Kind: "software", Action: "install", Name: "7-Zip", State: "done"})
	alive("a finished activity")
	by := now.Add(12 * time.Hour)
	for _, ph := range []struct {
		phase string
		at    time.Time
	}{{RestartAsk, by}, {RestartPlanned, by}, {RestartWarn, now.Add(30 * time.Minute)}, {RestartFinal, now.Add(5 * time.Minute)}} {
		h.RestartPlan(&RestartPlan{ID: "7", Phase: ph.phase, At: ph.at.Format(time.RFC3339), By: by.Format(time.RFC3339), WarnMinutes: 30, FinalMinutes: 5, Updates: 2, ProductName: "FleetWarden CI"})
		alive("restart plan " + ph.phase)
	}
	// Times past local midnight and days ahead read "tomorrow 00:23" and
	// "Fri 11 Dec 00:23"; the restart time of a warning can be tomorrow.
	y, mo, d := time.Now().Date()
	midnight := time.Date(y, mo, d+1, 0, 23, 0, 0, time.Local)
	for _, ph := range []struct {
		phase  string
		at, by time.Time
	}{
		{RestartAsk, midnight, midnight.Add(24 * time.Hour)}, {RestartWarn, midnight, midnight.Add(24 * time.Hour)},
		{RestartFinal, midnight, midnight}, {RestartWarn, midnight.Add(48 * time.Hour), midnight.Add(48 * time.Hour)},
	} {
		h.RestartPlan(&RestartPlan{ID: "8", Phase: ph.phase, At: ph.at.UTC().Format(time.RFC3339), By: ph.by.UTC().Format(time.RFC3339), WarnMinutes: 30, FinalMinutes: 5, Updates: 1})
		alive("restart plan " + ph.phase + " at " + ph.at.Format(time.RFC3339))
	}
	h.RestartPlan(nil)
	alive("the end of the restart plan")
}

// lockedBuffer collects a child's output while the test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
