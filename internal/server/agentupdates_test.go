package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/debpatch"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
	"github.com/rhisijmuiden/fleetwarden/internal/updates"
	"github.com/rhisijmuiden/fleetwarden/internal/version"
)

func intp(v int) *int { return &v }

func TestInUpdateWindow(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2026, 11, 7, h, 30, 0, 0, time.Local) }
	g := store.DeviceGroup{}
	if !inUpdateWindow(g, at(3)) {
		t.Error("no window must allow any hour")
	}
	g.WindowStart, g.WindowEnd = intp(22), intp(6)
	for h, want := range map[int]bool{23: true, 2: true, 6: false, 12: false, 22: true} {
		if inUpdateWindow(g, at(h)) != want {
			t.Errorf("22-6 at %d: want %v", h, want)
		}
	}
	g.WindowStart, g.WindowEnd = intp(9), intp(17)
	if inUpdateWindow(g, at(8)) || !inUpdateWindow(g, at(9)) || inUpdateWindow(g, at(17)) {
		t.Error("9-17 window")
	}
}

func TestAdvanceAndStats(t *testing.T) {
	nine := int64(9)
	r := store.Rollout{ID: 9, Version: "0.4.0", Status: store.RolloutActive, AllGroups: true, MaxFailures: 1}
	devs := []store.DeviceUpdate{
		{DeviceID: "a", AgentVersion: "0.4.0"},
		{DeviceID: "b", AgentVersion: "0.3.0"},
		{DeviceID: "c", AgentVersion: "0.3.0", Rollout: &nine, Version: "0.4.0", State: "sent"},
		{DeviceID: "d", AgentVersion: "0.5.0"}, // newer: never downgraded
		{DeviceID: "e", AgentVersion: "0.0.0-dev"},
	}
	st := rolloutStats(r, devs)
	if st.Devices != 4 || st.Updated != 2 || st.Pending != 1 || st.InProgress != 1 || st.Failed != 0 {
		t.Fatalf("stats: %+v", st)
	}
	if advance(&r, st) {
		t.Fatal("devices still to update")
	}
	if !advance(&r, agentStats{Devices: 2, Updated: 2}) || r.Status != store.RolloutCompleted {
		t.Fatalf("nothing left: %+v", r)
	}
	r.Status = store.RolloutActive
	if !advance(&r, agentStats{Devices: 3, Failed: 2, Updated: 1}) || r.Status != store.RolloutPaused {
		t.Fatalf("failures must pause: %+v", r)
	}
	rs := []store.Rollout{{Version: "0.4.0", Status: store.RolloutSuperseded}, {Version: "0.4.0", Status: store.RolloutCompleted}}
	if got := followRollout(rs, "0.4.0"); got == nil || got.Status != store.RolloutCompleted {
		t.Errorf("follow: %+v", got)
	}
}

func TestAgentUpdateRollout(t *testing.T) {
	oldVersion := version.Version
	version.Version = "0.1.0"
	t.Cleanup(func() { version.Version = oldVersion })
	e := newEnv(t)
	e.srv.cfg.AgentDir = t.TempDir()
	arch := runtime.GOARCH
	write := func(dir, v string) (string, string) {
		deb, err := debpatch.BuildMinimal("fleetwarden-agent", v)
		if err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("fleetwarden-agent_%s_%s.deb", v, arch)
		os.MkdirAll(dir, 0o755)
		if err := os.WriteFile(filepath.Join(dir, name), deb, 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(deb)
		return name, hex.EncodeToString(sum[:])
	}
	oldName, _ := write(e.srv.cfg.AgentDir, "0.1.0")

	admin, _ := e.signedInAdmin()
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-UPD", false)
	helper := make(chan updatePlanView, 1)
	a.StartHelper = func(exe, planPath string) error {
		var p updatePlanView
		raw, _ := os.ReadFile(planPath)
		_ = json.Unmarshal(raw, &p)
		helper <- p
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck

	var list deviceList
	for i := 0; i < 100 && (list.Total != 1 || !list.Items[0].Online); i++ {
		admin.do("GET", "/api/v1/devices", nil, &list)
		time.Sleep(50 * time.Millisecond)
	}
	if list.Total != 1 || list.Items[0].AgentVersion != "0.1.0" {
		t.Fatalf("device: %+v", list)
	}
	id := list.Items[0].ID

	// Unsigned package downloads are refused.
	if res, err := http.Get(e.ts.URL + agentproto.PathDownload + oldName); err != nil || res.StatusCode != 401 {
		t.Fatalf("unsigned download: %v %v", err, res)
	}

	var view agentUpdatesView
	// The server runs 0.1.0 like the agent: nothing to do.
	if err := e.srv.syncAgentsToServer(ctx); err != nil {
		t.Fatal(err)
	}
	e.srv.agentUpdateTick(ctx)
	admin.do("GET", "/api/v1/agent/updates", nil, &view)
	if view.ServerVersion != "0.1.0" || view.Rollout == nil || view.Rollout.Status != store.RolloutCompleted || view.Stats.Updated != 1 {
		t.Fatalf("same version: %+v", view)
	}
	// The server is updated to 0.2.0 (its packages come along): every agent follows.
	newName, newSum := write(filepath.Join(e.srv.cfg.AgentReleasesDir(), "0.2.0"), "0.2.0")
	currentServerVersion = func() string { return "0.2.0" }
	t.Cleanup(func() { currentServerVersion = func() string { return version.Version } })
	if err := e.srv.syncAgentsToServer(ctx); err != nil {
		t.Fatal(err)
	}
	e.srv.agentUpdateTick(ctx)
	var p updatePlanView
	select {
	case p = <-helper:
	case <-time.After(15 * time.Second):
		t.Fatal("the agent did not start the update helper")
	}
	if p.Version != "0.2.0" || filepath.Base(p.Package) != newName || filepath.Base(p.Previous) != oldName {
		t.Errorf("plan: %+v", p)
	}
	got, _ := os.ReadFile(p.Package)
	if sum := sha256.Sum256(got); hex.EncodeToString(sum[:]) != newSum {
		t.Error("downloaded package differs")
	}
	var d store.Device
	for i := 0; i < 400; i++ {
		admin.do("GET", "/api/v1/devices/"+id, nil, &d)
		if d.UpdateState == agentproto.UpdateInstalling {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if d.UpdateVersion != "0.2.0" || d.UpdateState != agentproto.UpdateInstalling {
		t.Fatalf("device update state: %q %q", d.UpdateVersion, d.UpdateState)
	}
	// A second tick does not send the update again while it is in progress.
	e.srv.agentUpdateTick(ctx)
	select {
	case <-helper:
		t.Fatal("update sent twice")
	case <-time.After(300 * time.Millisecond):
	}
	admin.do("GET", "/api/v1/agent/updates", nil, &view)
	if view.ServerVersion != "0.2.0" || view.Rollout == nil || view.Rollout.Version != "0.2.0" || view.Stats.InProgress != 1 || view.Release == nil {
		t.Errorf("view: %+v", view)
	}
	if rs, _ := e.st.ListRollouts(ctx, 10); len(rs) != 2 || rs[1].Version != "0.1.0" || rs[1].Status != store.RolloutCompleted {
		t.Errorf("rollouts: %+v", rs)
	}
	// Removed: approving versions and ring rollouts.
	if code := admin.do("POST", "/api/v1/agent/approve", map[string]any{"version": "0.2.0"}, nil); code != 404 && code != 405 {
		t.Errorf("approve still exists: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/agent/updates/settings", map[string]any{"maxFailures": 3}, &view); code != 200 || view.Settings.MaxFailures != 3 || view.Settings.Mode != agentModeServer {
		t.Errorf("settings: %d %+v", code, view.Settings)
	}
}

// updatePlanView mirrors the agent's plan file.
type updatePlanView struct {
	Version  string `json:"version"`
	Package  string `json:"package"`
	Previous string `json:"previous"`
}

func TestAgentReleaseFromGitHub(t *testing.T) {
	oldVersion := version.Version
	version.Version = "0.4.0"
	t.Cleanup(func() { version.Version = oldVersion })
	e := newEnv(t)
	deb, _ := debpatch.BuildMinimal("fleetwarden-agent", "0.4.0")
	sum := sha256.Sum256(deb)
	sums := hex.EncodeToString(sum[:]) + "  fleetwarden-agent_0.4.0_amd64.deb\n"
	var base string
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/r/releases":
			fmt.Fprintf(w, `[{"tag_name":"v0.5.0","prerelease":false,"assets":[]},{"tag_name":"v0.4.0","prerelease":false,"assets":[
				{"name":"fleetwarden-agent_0.4.0_amd64.deb","browser_download_url":"%[1]s/dl/deb","size":%[2]d},
				{"name":"SHA256SUMS","browser_download_url":"%[1]s/dl/sums"},
				{"name":"fleetwarden-server_0.4.0_amd64.deb","browser_download_url":"%[1]s/dl/server"}]},
				{"tag_name":"v0.3.0","assets":[{"name":"fleetwarden-agent_0.3.0_amd64.deb","browser_download_url":"%[1]s/dl/old"}]}]`, base, len(deb))
		case "/dl/deb":
			w.Write(deb)
		case "/dl/sums":
			w.Write([]byte(sums))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()
	base = gh.URL
	c := updates.NewChecker("o/r")
	c.APIBase = gh.URL
	e.srv.updates = c
	ctx := context.Background()
	// An old download nobody runs is removed.
	os.MkdirAll(e.srv.releaseDir("0.3.0"), 0o755)
	if err := e.srv.syncAgentsToServer(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.srv.agentPackages().version("linux-amd64.deb", "0.4.0"); !ok {
		t.Fatal("the release of the server version was not downloaded")
	}
	if _, err := os.Stat(e.srv.releaseDir("0.3.0")); !os.IsNotExist(err) {
		t.Error("old release kept")
	}
	rs, _ := e.st.ListRollouts(ctx, 10)
	if len(rs) != 1 || rs[0].Version != "0.4.0" || !rs[0].AllGroups || !rs[0].Automatic || rs[0].Status != store.RolloutActive {
		t.Fatalf("rollout: %+v", rs)
	}
	// The newer 0.5.0 on GitHub is ignored: agents follow the server.
	if _, ok := e.srv.agentPackages().version("linux-amd64.deb", "0.5.0"); ok {
		t.Error("downloaded a version the server does not run")
	}
	// A second check starts nothing again.
	if err := e.srv.syncAgentsToServer(ctx); err != nil {
		t.Fatal(err)
	}
	if rs, _ := e.st.ListRollouts(ctx, 10); len(rs) != 1 {
		t.Errorf("rollouts after a second check: %d", len(rs))
	}

	// A package that does not match SHA256SUMS is refused.
	os.RemoveAll(e.srv.releaseDir("0.4.0"))
	sums = strings.Repeat("0", 64) + "  fleetwarden-agent_0.4.0_amd64.deb\n"
	if err := e.srv.syncAgentsToServer(ctx); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("bad checksum: %v", err)
	}
	if _, ok := e.srv.agentPackages().version("linux-amd64.deb", "0.4.0"); ok {
		t.Error("a package with a bad checksum was kept")
	}
	if set := e.srv.loadAgentUpdateSettings(ctx); set.LastError == "" {
		t.Error("the error was not recorded")
	}
}
