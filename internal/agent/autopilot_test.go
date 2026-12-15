package agent

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

func TestAutopilotReading(t *testing.T) {
	calls := 0
	dir := t.TempDir()
	a := &Agent{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), invNow: make(chan struct{}, 1), StateDir: dir}
	a.Autopilot = func(context.Context) agentproto.AutopilotInfo {
		calls++
		return agentproto.AutopilotInfo{Hash: "SGFzaA==", ProductID: "00330-80000-00000-AA123"}
	}
	inv := agentproto.Inventory{OS: agentproto.OSInfo{Kind: "workstation"}}
	ctx := t.Context()

	// Without a module list (older server) and with intune off: nothing.
	if r := a.autopilotReading(ctx, inv); r != nil || calls != 0 {
		t.Fatalf("no config: %+v %d", r, calls)
	}
	a.setModules(agentproto.AgentConfig{Modules: []string{"software"}})
	if r := a.autopilotReading(ctx, inv); r != nil || calls != 0 {
		t.Fatalf("intune off: %+v", r)
	}

	a.setModules(agentproto.AgentConfig{Modules: []string{"intune"}})
	r := a.autopilotReading(ctx, inv)
	if r == nil || r.Hash != "SGFzaA==" || r.CollectedAt.IsZero() || r.Error != "" {
		t.Fatalf("first reading: %+v", r)
	}
	// At most once a day ...
	if r := a.autopilotReading(ctx, inv); r != nil || calls != 1 {
		t.Fatalf("second reading: %+v %d", r, calls)
	}
	// ... also after a restart: the time of the reading is kept on disk.
	restarted := &Agent{Log: a.Log, invNow: make(chan struct{}, 1), StateDir: dir, Autopilot: a.Autopilot}
	restarted.setModules(agentproto.AgentConfig{Modules: []string{"intune"}})
	if r := restarted.autopilotReading(ctx, inv); r != nil || calls != 1 {
		t.Fatalf("after restart: %+v %d", r, calls)
	}
	// A day later, or with a reading time in the future (clock set back),
	// it reads again.
	for _, at := range []time.Time{time.Now().Add(-25 * time.Hour), time.Now().Add(time.Hour)} {
		if err := writeJSONFile(filepath.Join(dir, autopilotStateFile), autopilotStateDisk{LastReading: at}); err != nil {
			t.Fatal(err)
		}
		fresh := &Agent{Log: a.Log, invNow: make(chan struct{}, 1), StateDir: dir, Autopilot: a.Autopilot}
		fresh.setModules(agentproto.AgentConfig{Modules: []string{"intune"}})
		before := calls
		if r := fresh.autopilotReading(ctx, inv); r == nil || calls != before+1 {
			t.Fatalf("stored reading at %v: %+v %d", at, r, calls)
		}
	}
	// A broken state file counts as no reading.
	if err := os.WriteFile(filepath.Join(dir, autopilotStateFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := &Agent{Log: a.Log, invNow: make(chan struct{}, 1), StateDir: dir, Autopilot: a.Autopilot}
	broken.setModules(agentproto.AgentConfig{Modules: []string{"intune"}})
	if r := broken.autopilotReading(ctx, inv); r == nil {
		t.Fatal("broken state file: no reading")
	}
	calls = 1

	// ... unless the server asks.
	a.handleAutopilotHash()
	select {
	case <-a.invNow:
	default:
		t.Error("autopilot.request did not ask for an inventory")
	}
	if r := a.autopilotReading(ctx, inv); r == nil || calls != 2 {
		t.Fatalf("forced reading: %+v %d", r, calls)
	}
	// Servers are not read.
	a.handleAutopilotHash()
	if r := a.autopilotReading(ctx, agentproto.Inventory{OS: agentproto.OSInfo{Kind: "server"}}); r != nil {
		t.Fatalf("server: %+v", r)
	}

	// An empty hash gets a reason in plain words.
	a.Autopilot = func(context.Context) agentproto.AutopilotInfo { return agentproto.AutopilotInfo{} }
	a.handleAutopilotHash()
	vm := agentproto.Inventory{OS: agentproto.OSInfo{Kind: "workstation"}, Hardware: agentproto.Hardware{Virtual: true}}
	if r := a.autopilotReading(ctx, vm); r == nil || r.Error != "not available on a virtual machine" {
		t.Fatalf("vm: %+v", r)
	}
}

func TestAutopilotPlainError(t *testing.T) {
	for in, want := range map[string]string{
		"Access denied ":                       "SYSTEM",
		"Invalid namespace \"root/cimv2/mdm\"": "MDM bridge unavailable",
		"Generic failure":                      "generic failure",
		"something odd":                        "could not read the hardware hash: something odd",
	} {
		if got := autopilotPlainError(in); !strings.Contains(got, want) {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestParseDsregDeviceID(t *testing.T) {
	out := `+----------------------------------------------------------------------+
| Device State                                                         |
+----------------------------------------------------------------------+

             AzureAdJoined : YES
          EnterpriseJoined : NO
              DomainJoined : NO
+----------------------------------------------------------------------+
| Device Details                                                       |
+----------------------------------------------------------------------+

                  DeviceId : 1A2B3C4D-1111-2222-3333-444455556666
                Thumbprint : ABCDEF
`
	if got := parseDsregDeviceID(out); got != "1a2b3c4d-1111-2222-3333-444455556666" {
		t.Errorf("device id: %q", got)
	}
	if got := parseDsregDeviceID("AzureAdJoined : NO\n"); got != "" {
		t.Errorf("not joined: %q", got)
	}
}
