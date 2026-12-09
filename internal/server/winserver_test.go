package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rhisijmuiden/fleetwarden/internal/agent"
	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// fakeServer is a Windows Server as the agent sees it: features that a test
// installs and services that a test stops.
type fakeServer struct {
	agent.ManageBackend
	mu       sync.Mutex
	features []agentproto.ServerFeature
	services []agentproto.Service
	runs     []agentproto.ServerAction
}

func (f *fakeServer) collect(context.Context) (agentproto.ServerReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return agentproto.ServerReport{Features: append([]agentproto.ServerFeature(nil), f.features...), PendingReboot: true,
		PendingReasons: []string{"cbs", "bogus"}}, nil
}

func (f *fakeServer) run(_ context.Context, a agentproto.ServerAction) (bool, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, a)
	for i := range f.features {
		for _, n := range a.Names {
			if f.features[i].Name == n {
				f.features[i].State = "installed"
			}
		}
	}
	return true, "Success: " + strings.Join(a.Names, ", "), nil
}

func (f *fakeServer) ran() []agentproto.ServerAction {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agentproto.ServerAction(nil), f.runs...)
}

func (f *fakeServer) Services(context.Context) ([]agentproto.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agentproto.Service(nil), f.services...), nil
}

func (f *fakeServer) ServiceAction(_ context.Context, name, action string) error {
	return errors.New("access denied") // starting never works on this server
}

func (f *fakeServer) stop(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.services {
		if f.services[i].Name == name {
			f.services[i].State = "stopped"
		}
	}
}

func makeServer(t *testing.T, id string) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), os.Getenv("FW_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), `UPDATE devices SET platform = 'windows', kind = 'server', os_name = 'Windows Server 2025 Standard'
		WHERE id::text = $1`, id); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsServer(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "SRV-DC1", false)
	fs := &fakeServer{
		features: []agentproto.ServerFeature{
			{Name: "AD-Domain-Services", DisplayName: "Active Directory Domain Services", Type: "role", Depth: 1, State: "installed"},
			{Name: "DNS", DisplayName: "DNS Server", Type: "role", Depth: 1, State: "available"},
			{Name: "RSAT-DNS-Server", DisplayName: "DNS Server Tools", Type: "feature", Parent: "RSAT-Role-Tools", Depth: 3, State: "available"},
			{Name: "bad name;", DisplayName: "x", Type: "role", State: "installed"},
		},
		services: []agentproto.Service{{Name: "NTDS", DisplayName: "Active Directory Domain Services", State: "running", StartType: "automatic"},
			{Name: "Spooler", DisplayName: "Print Spooler", State: "running", StartType: "automatic"}},
	}
	a.Server, a.ServerRun, a.Manage, a.WatchInterval = fs.collect, fs.run, fs, 100*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "SRV-DC1")

	// A workstation has no server tab.
	if code := admin.do("GET", "/api/v1/devices/"+d.ID+"/server", nil, nil); code != 400 {
		t.Errorf("workstation: %d", code)
	}
	makeServer(t, d.ID)
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/server/refresh", nil, nil); code != 202 {
		t.Fatalf("refresh: %d", code)
	}
	var view deviceServerView
	waitFor(t, "server report", func() bool {
		admin.do("GET", "/api/v1/devices/"+d.ID+"/server", nil, &view)
		return view.Reported
	})
	var first agentproto.ServerReport
	_ = json.Unmarshal(view.Report, &first)
	if len(first.PendingReasons) != 1 || first.PendingReasons[0] != "cbs" || len(first.Features) != 3 {
		t.Errorf("report: %s", view.Report)
	}
	var rows []store.ServerRow
	if code := admin.do("GET", "/api/v1/servers", nil, &rows); code != 200 || len(rows) != 1 || len(rows[0].Roles) != 1 ||
		rows[0].Roles[0] != "Active Directory Domain Services" || !rows[0].PendingReboot || rows[0].Features != 1 {
		t.Fatalf("servers: %d %+v", code, rows)
	}
	for filter, want := range map[string]int{"reboot": 1, "services": 0, "unreported": 0} {
		if code := admin.do("GET", "/api/v1/servers?filter="+filter, nil, &rows); code != 200 || len(rows) != want {
			t.Errorf("filter %s: %d %d", filter, code, len(rows))
		}
	}
	if code := admin.do("GET", "/api/v1/servers?search=directory", nil, &rows); code != 200 || len(rows) != 1 {
		t.Errorf("search by role: %d %d", code, len(rows))
	}

	// Installing roles.
	for _, bad := range []map[string]any{
		{"action": "features.install", "names": []string{"DNS'; Format-Volume"}},
		{"action": "features.install", "names": []string{}},
		{"action": "features.format", "names": []string{"DNS"}},
	} {
		if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/server/actions", bad, nil); code != 400 {
			t.Errorf("bad action %v: %d", bad, code)
		}
	}
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/server/actions", map[string]any{"action": "features.install",
		"names": []string{"DNS", "dns", "RSAT-DNS-Server"}, "managementTools": true}, nil); code != 202 {
		t.Fatalf("install: %d", code)
	}
	waitFor(t, "install done", func() bool {
		admin.do("GET", "/api/v1/devices/"+d.ID+"/server", nil, &view)
		var rep agentproto.ServerReport
		_ = json.Unmarshal(view.Report, &rep)
		return len(view.Actions) == 1 && view.Actions[0].State == "completed" && slices.ContainsFunc(rep.Features, func(f agentproto.ServerFeature) bool {
			return f.Name == "DNS" && f.State == "installed"
		})
	})
	act := view.Actions[0]
	if !act.RestartNeeded || act.RequestedBy != "admin" || len(act.Names) != 2 || !act.ManagementTools {
		t.Errorf("action: %+v", act)
	}
	if r := fs.ran(); len(r) != 1 || !r[0].ManagementTools {
		t.Errorf("ran: %+v", r)
	}

	// The OS deployment hook.
	if err := e.srv.queueServerFeatures(ctx, d.ID, []string{"Web-Server"}); err != nil {
		t.Fatalf("queue: %v", err)
	}
	waitFor(t, "queued install", func() bool { return len(fs.ran()) == 2 })

	// Watching services: the spooler stops and cannot be started.
	var watched []store.WatchedService
	if code := admin.do("PUT", "/api/v1/devices/"+d.ID+"/server/watch", map[string]any{"services": []map[string]any{
		{"name": "Spooler", "restart": true}, {"name": "NTDS", "restart": true}, {"name": "spooler"}}}, &watched); code != 200 || len(watched) != 2 {
		t.Fatalf("watch: %d %+v", code, watched)
	}
	if code := admin.do("PUT", "/api/v1/devices/"+d.ID+"/server/watch", map[string]any{"services": []map[string]any{{"name": "a/b"}}}, nil); code != 400 {
		t.Errorf("bad service: %d", code)
	}
	time.Sleep(300 * time.Millisecond) // the watcher sees both running
	fs.stop("Spooler")
	waitFor(t, "service down", func() bool {
		admin.do("GET", "/api/v1/devices/"+d.ID+"/server", nil, &view)
		for _, w := range view.Watched {
			if w.Name == "Spooler" && w.State == "restart_failed" {
				return true
			}
		}
		return false
	})
	e.srv.alertTick(ctx)
	var alerts struct{ Alerts []alertView }
	admin.do("GET", "/api/v1/alerts?state=open", nil, &alerts)
	found := false
	for _, al := range alerts.Alerts {
		found = found || (al.Kind == "service" && al.DeviceID == d.ID && strings.Contains(al.Text, "Print Spooler (Spooler)"))
	}
	if !found {
		t.Errorf("no service alert: %+v", alerts.Alerts)
	}
	if code := admin.do("GET", "/api/v1/servers?filter=services", nil, &rows); code != 200 || len(rows) != 1 || rows[0].ServicesDown != 1 || rows[0].Watched != 2 {
		t.Errorf("services filter: %d %+v", code, rows)
	}

	// The module off: the API is gone.
	if code := admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"windows-server": false}}, nil); code != 200 {
		t.Fatalf("module off: %d", code)
	}
	if code := admin.do("GET", "/api/v1/servers", nil, nil); code != 404 {
		t.Errorf("module off, servers: %d", code)
	}
	if err := e.srv.queueServerFeatures(ctx, d.ID, []string{"DNS"}); err == nil {
		t.Errorf("queued with the module off")
	}
}
