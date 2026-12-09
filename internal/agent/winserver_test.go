package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// fakeServices is a ManageBackend with only services.
type fakeServices struct {
	ManageBackend
	mu       sync.Mutex
	list     []agentproto.Service
	startErr error
	starts   []string
}

func (f *fakeServices) Services(context.Context) ([]agentproto.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agentproto.Service(nil), f.list...), nil
}

func (f *fakeServices) ServiceAction(_ context.Context, name, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts = append(f.starts, name+":"+action)
	if f.startErr != nil {
		return f.startErr
	}
	for i := range f.list {
		if f.list[i].Name == name {
			f.list[i].State = "running"
		}
	}
	return nil
}

func (f *fakeServices) set(name, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.list {
		if f.list[i].Name == name {
			f.list[i].State = state
		}
	}
}

type sent struct {
	mu   sync.Mutex
	msgs []any
}

func (s *sent) send(_ string, v any) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgs = append(s.msgs, v)
	return true
}

func (s *sent) events() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, m := range s.msgs {
		if e, ok := m.(agentproto.ServerServiceEvent); ok {
			out = append(out, e.Name+":"+e.Event)
		}
	}
	return out
}

func TestWatchedServices(t *testing.T) {
	svcs := &fakeServices{list: []agentproto.Service{
		{Name: "DNS", DisplayName: "DNS Server", State: "running", StartType: "automatic"},
		{Name: "Spooler", State: "running", StartType: "automatic"},
		{Name: "W3SVC", State: "running", StartType: "disabled"},
	}}
	a := &Agent{Manage: svcs}
	a.init()
	out := &sent{}
	a.winServer.out.attach(out.send)
	a.winServer.cfg = &agentproto.ServerConfig{Watch: []agentproto.WatchedService{
		{Name: "DNS", Restart: true}, {Name: "spooler"}, {Name: "W3SVC", Restart: true}, {Name: "NTDS", Restart: true},
	}}
	ctx := context.Background()

	a.checkWatched(ctx)
	if got := strings.Join(out.events(), ","); got != "NTDS:missing" {
		t.Fatalf("first pass: %s", got)
	}

	// DNS stops and is started again; the spooler stops and is only reported;
	// the disabled W3SVC is not started.
	svcs.set("DNS", "stopped")
	svcs.set("Spooler", "stopped")
	svcs.set("W3SVC", "stopped")
	a.checkWatched(ctx)
	if got := strings.Join(out.events()[1:], ","); got != "DNS:restarted,Spooler:stopped,W3SVC:stopped" {
		t.Fatalf("stops: %s", got)
	}
	if strings.Join(svcs.starts, ",") != "DNS:start" {
		t.Fatalf("starts: %v", svcs.starts)
	}
	// Nothing changed: nothing reported.
	a.checkWatched(ctx)
	if n := len(out.events()); n != 4 {
		t.Fatalf("repeat reported: %v", out.events())
	}
	// The spooler comes back.
	svcs.set("Spooler", "running")
	a.checkWatched(ctx)
	if ev := out.events(); ev[len(ev)-1] != "Spooler:recovered" {
		t.Fatalf("recovered: %v", ev)
	}

	// A start that fails is reported once and tried three times at most.
	svcs.startErr = errors.New("access denied")
	svcs.starts = nil
	svcs.set("DNS", "stopped")
	for range 5 {
		a.checkWatched(ctx)
	}
	ev := out.events()
	if ev[len(ev)-1] != "DNS:restart_failed" || strings.Count(strings.Join(ev, ","), "DNS:restart_failed") != 1 {
		t.Fatalf("restart failed: %v", ev)
	}
	if len(svcs.starts) != maxRestartTries {
		t.Fatalf("tries: %v", svcs.starts)
	}
	svcs.startErr = nil
	svcs.set("DNS", "running")
	a.checkWatched(ctx)
	if ev := out.events(); ev[len(ev)-1] != "DNS:recovered" {
		t.Fatalf("recovered after failure: %v", ev)
	}
}

func TestWatchedServicesModuleOff(t *testing.T) {
	svcs := &fakeServices{list: []agentproto.Service{{Name: "DNS", State: "stopped"}}}
	a := &Agent{Manage: svcs}
	a.init()
	a.modules.Store(&agentproto.AgentConfig{Modules: []string{"security"}})
	a.winServer.cfg = &agentproto.ServerConfig{Watch: []agentproto.WatchedService{{Name: "DNS", Restart: true}}}
	a.checkWatched(context.Background())
	if len(svcs.starts) != 0 {
		t.Fatalf("module off but started: %v", svcs.starts)
	}
}

func TestServerAction(t *testing.T) {
	var ran []agentproto.ServerAction
	done := make(chan struct{}, 4)
	a := &Agent{
		Manage: &fakeServices{},
		Server: func(context.Context) (agentproto.ServerReport, error) {
			return agentproto.ServerReport{Features: []agentproto.ServerFeature{{Name: "DNS", State: "installed"}}}, nil
		},
		ServerRun: func(_ context.Context, act agentproto.ServerAction) (bool, string, error) {
			ran = append(ran, act)
			return true, "Success: DNS", nil
		},
	}
	a.init()
	out := &sent{}
	a.winServer.out.attach(func(typ string, v any) bool {
		out.send(typ, v)
		if typ == agentproto.TypeServerReport {
			done <- struct{}{}
		}
		return true
	})
	env := func(act agentproto.ServerAction) *agentproto.Envelope {
		e, err := agentproto.NewEnvelope(agentproto.TypeServerAction, "", 1, act)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	// Refused before anything runs.
	a.handleServerAction(env(agentproto.ServerAction{ID: 1, Action: agentproto.ServerInstallFeatures, Names: []string{"DNS; Remove-Item C:\\"}}))
	a.handleServerAction(env(agentproto.ServerAction{ID: 2, Action: "features.format", Names: []string{"DNS"}}))
	a.handleServerAction(env(agentproto.ServerAction{ID: 3, Action: agentproto.ServerInstallFeatures, Names: []string{"DNS"}, ManagementTools: true}))
	<-done
	if len(ran) != 1 || ran[0].ID != 3 {
		t.Fatalf("ran: %+v", ran)
	}
	var states []string
	for _, m := range out.msgs {
		if st, ok := m.(agentproto.ServerActionStatus); ok {
			states = append(states, st.State)
			if st.State == agentproto.ServerActionCompleted && (!st.RestartNeeded || st.Message != "Success: DNS") {
				t.Errorf("completed: %+v", st)
			}
		}
	}
	if strings.Join(states, ",") != "failed,failed,running,completed" {
		t.Fatalf("states: %v", states)
	}
}

func TestParseServerReport(t *testing.T) {
	rep, err := parseServerReport([]byte(`{"errors":[],"pending":["cbs"],"features":[
		{"name":"AD-Domain-Services","display":"Active Directory Domain Services","type":"Role","parent":"","depth":1,"state":"Installed"},
		{"name":"Web-Mgmt-Console","display":"IIS Management Console","type":"Role Service","parent":"Web-Mgmt-Tools","depth":3,"state":"InstallPending"},
		{"name":"Telnet-Client","display":"Telnet Client","type":"Feature","parent":"","depth":1,"state":"Available"},
		{"name":"Fax","display":"Fax Server","type":"Role","parent":"","depth":1,"state":"Removed"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !rep.PendingReboot || len(rep.Features) != 4 {
		t.Fatalf("report: %+v", rep)
	}
	want := []string{"role/installed", "role-service/install-pending", "feature/available", "role/removed"}
	for i, f := range rep.Features {
		if got := f.Type + "/" + f.State; got != want[i] {
			t.Errorf("%s: %s, want %s", f.Name, got, want[i])
		}
	}
}

func TestServerActionScript(t *testing.T) {
	s := serverActionScript(agentproto.ServerAction{Action: agentproto.ServerInstallFeatures, Names: []string{"DNS", "RSAT-DNS-Server"},
		ManagementTools: true})
	if !strings.Contains(s, "Install-WindowsFeature -Name 'DNS','RSAT-DNS-Server' -IncludeManagementTools -WarningAction") || strings.Contains(s, "-Restart") {
		t.Errorf("install script:\n%s", s)
	}
	s = serverActionScript(agentproto.ServerAction{Action: agentproto.ServerRemoveFeatures, Names: []string{"Fax"}, Restart: true})
	if !strings.Contains(s, "Uninstall-WindowsFeature -Name 'Fax' -Restart") {
		t.Errorf("remove script:\n%s", s)
	}
	for _, n := range []string{"", "a'b", "-Name", "x y", strings.Repeat("a", 101)} {
		if agentproto.ValidFeatureName(n) {
			t.Errorf("%q accepted", n)
		}
	}
}
