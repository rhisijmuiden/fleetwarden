package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// fakeActionGraph is a Graph with one managed device (m-1, serial SER-M) and
// two Autopilot identities (SER-P, SER-R) that records remote actions; the
// managed device "m-deny" answers 403.
type fakeActionGraph struct {
	mu    sync.Mutex
	calls []string
	// extra is added to the managed devices (JSON objects, comma first).
	extra string
}

func newFakeActionGraph(t *testing.T) *fakeActionGraph {
	f := &fakeActionGraph{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/"+testTenant+"/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3599}`)
	})
	mux.HandleFunc("GET /graph/deviceManagement/managedDevices", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		extra := f.extra
		f.mu.Unlock()
		fmt.Fprint(w, `{"value":[{"id":"m-1","serialNumber":"SER-M","deviceName":"PC-M"},{"id":"m-deny","serialNumber":"SER-X","deviceName":"PC-X"}`+extra+`]}`)
	})
	mux.HandleFunc("GET /graph/deviceManagement/windowsAutopilotDeviceIdentities", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"value":[{"id":"ap-1","serialNumber":"SER-P"},{"id":"ap-2","serialNumber":"SER-R"}]}`)
	})
	mux.HandleFunc("POST /graph/deviceManagement/managedDevices/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, strings.TrimSpace(r.PathValue("id")+" "+r.PathValue("action")+" "+string(body)))
		f.mu.Unlock()
		if r.PathValue("id") == "m-deny" {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"error":{"code":"Forbidden","message":"Application is not authorized"}}`)
			return
		}
		w.WriteHeader(204)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	oldLogin, oldGraph := intuneLoginURL, intuneGraphURL
	intuneLoginURL, intuneGraphURL = ts.URL+"/login", ts.URL+"/graph"
	t.Cleanup(func() { intuneLoginURL, intuneGraphURL = oldLogin, oldGraph })
	return f
}

func (f *fakeActionGraph) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return ""
	}
	return f.calls[len(f.calls)-1]
}

// onlineAgent registers a fake session for a device and returns its queue.
func onlineAgent(e *env, dev string) *agentConn {
	_, serverKey, _ := ed25519.GenerateKey(rand.Reader)
	agentPub, _, _ := ed25519.GenerateKey(rand.Reader)
	c := &agentConn{deviceID: dev, sess: agentproto.NewSession(make([]byte, 32), serverKey, agentPub, agentproto.ToAgent),
		out: make(chan *agentproto.Envelope, 64), cancel: func() {}}
	e.srv.hub.add(c)
	return c
}

// received returns the messages of a type queued for the agent.
func received(c *agentConn, typ string) []json.RawMessage {
	var out []json.RawMessage
	for {
		select {
		case m := <-c.out:
			if m.Type == typ {
				out = append(out, m.Data)
			}
		default:
			return out
		}
	}
}

func TestIntuneEnrollAndActions(t *testing.T) {
	f := newFakeActionGraph(t)
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	ctx := t.Context()
	if code := admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"intune": true}}, nil); code != 200 {
		t.Fatalf("module on: %d", code)
	}
	settings := intuneSettingsReq{Enabled: true, TenantID: testTenant, ClientID: testClient, ClientSecret: "s3cret-value"}
	var v intuneSettingsView
	if code := admin.do("PUT", "/api/v1/intune/settings", settings, &v); code != 200 || v.Enrollment || v.Actions ||
		len(v.Ownership) != 6 || v.Ownership["bitlocker"] != "report" {
		t.Fatalf("settings: %d %+v", code, v)
	}
	var ae apiErr
	settings.ClientSecret = ""
	settings.Ownership = map[string]string{"bitlocker": "someone"}
	if code := admin.do("PUT", "/api/v1/intune/settings", settings, &ae); code != 400 || ae.Error != "invalid_ownership" {
		t.Errorf("bad ownership: %d %+v", code, ae)
	}
	settings.Ownership = map[string]string{"nope": "intune"}
	if code := admin.do("PUT", "/api/v1/intune/settings", settings, &ae); code != 400 || ae.Error != "invalid_ownership" {
		t.Errorf("bad area: %d %+v", code, ae)
	}

	var grp store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Enroll"}, &grp)
	dev := func(host, serial string) string {
		id := insertTestDevice(t, grp.ID, host)
		execSQL(t, "UPDATE devices SET serial = $2 WHERE id = $1", id, serial)
		return id
	}
	devM, devE, devP := dev("PC-M", "SER-M"), dev("PC-E", "SER-E"), dev("PC-P", "SER-P")
	devR, devL, devOff, devX := dev("PC-R", "SER-R"), dev("LNX-1", "SER-L"), dev("PC-OFF", "SER-O"), dev("PC-X", "SER-X")
	execSQL(t, "UPDATE devices SET platform = 'linux' WHERE id = $1", devL)
	for i, id := range []string{devE, devOff} {
		entra := fmt.Sprintf("0f0f0f0f-1111-2222-3333-44445555666%d", i)
		if err := e.srv.saveAutopilotReading(ctx, id, agentproto.AutopilotInfo{EntraDeviceID: entra}); err != nil {
			t.Fatal(err)
		}
	}
	connE, connP := onlineAgent(e, devE), onlineAgent(e, devP)
	connM := onlineAgent(e, devM)
	e.srv.runIntuneSync()

	// Feature switch off.
	enroll := intuneEnrollReq{DeviceIDs: []string{devE}, Method: "mdm"}
	if code := admin.do("POST", "/api/v1/intune/enroll", enroll, &ae); code != 409 || ae.Error != "enrollment_disabled" {
		t.Fatalf("disabled: %d %+v", code, ae)
	}
	settings.Ownership = map[string]string{"bitlocker": "intune"}
	settings.Enrollment = true
	if code := admin.do("PUT", "/api/v1/intune/settings", settings, &v); code != 200 || !v.Enrollment || v.Ownership["bitlocker"] != "intune" ||
		v.Ownership["defender"] != "report" {
		t.Fatalf("enrollment on: %d %+v", code, v)
	}
	// Admin only.
	tech := e.newScopedUser(admin, "enrolltech", grp.ID)
	if code := tech.do("POST", "/api/v1/intune/enroll", enroll, nil); code != http.StatusForbidden {
		t.Errorf("technician enroll: %d", code)
	}

	// mdm: only the Entra joined, online Windows device not in Intune.
	var res struct {
		Jobs    []store.EnrollJob  `json:"jobs"`
		Skipped []intuneEnrollSkip `json:"skipped"`
	}
	enroll.DeviceIDs = []string{devE, devM, devL, devOff, devP}
	if code := admin.do("POST", "/api/v1/intune/enroll", enroll, &res); code != 202 || len(res.Jobs) != 1 {
		t.Fatalf("enroll: %d %+v", code, res)
	}
	reasons := map[string]string{}
	for _, s := range res.Skipped {
		reasons[s.DeviceID] = s.Reason
	}
	if reasons[devM] != "already_enrolled" || reasons[devL] != "not_windows" || reasons[devOff] != "offline" || reasons[devP] != "not_entra_joined" {
		t.Errorf("skipped: %v", reasons)
	}
	job := res.Jobs[0]
	if job.DeviceID != devE || job.Hostname != "PC-E" || job.Status != "running" || job.Step != "policy-set" || job.CreatedBy == "" {
		t.Errorf("job: %+v", job)
	}
	if msgs := received(connE, agentproto.TypeIntuneEnroll); len(msgs) != 1 || !strings.Contains(string(msgs[0]), `"method":"mdm"`) {
		t.Errorf("agent message: %s", msgs)
	}
	enroll.DeviceIDs = []string{devE}
	if code := admin.do("POST", "/api/v1/intune/enroll", enroll, &res); code != 202 || res.Skipped[0].Reason != "job_running" {
		t.Errorf("again: %d %+v", code, res)
	}

	// Progress from the agent; a status for a job of another device is
	// ignored.
	status := func(c *agentConn, st agentproto.IntuneEnrollStatus) {
		env, _ := agentproto.NewEnvelope(agentproto.TypeIntuneEnrollStatus, "", 1, st)
		if err := e.srv.handleIntuneEnrollStatusMsg(ctx, c, env); err != nil {
			t.Fatal(err)
		}
	}
	status(connE, agentproto.IntuneEnrollStatus{JobID: job.ID, Status: "running", Step: "enrolling", Error: "no user signed in"})
	status(connP, agentproto.IntuneEnrollStatus{JobID: job.ID, Status: "error", Error: "forged"})
	var jl struct {
		Jobs  []store.EnrollJob `json:"jobs"`
		Total int               `json:"total"`
	}
	admin.do("GET", "/api/v1/intune/enroll/jobs?deviceId="+devE, nil, &jl)
	if jl.Total != 1 || jl.Jobs[0].Step != "enrolling" || jl.Jobs[0].Error != "no user signed in" || jl.Jobs[0].Status != "running" {
		t.Errorf("jobs: %+v", jl)
	}

	// The agent reports the enrollment: the job is done. Intune does not
	// list the device yet, so nothing is left to Intune (a local admin can
	// fake the enrollment on the PC) and the device page says so.
	received(connE, agentproto.TypeAgentConfig)
	if err := e.srv.saveMDMReading(ctx, devE, agentproto.MDMInfo{Enrolled: true, Provider: "MS DM Server", UPN: "a@b.nl",
		PolicyAreas: []string{"bitlocker", "defender", "bogus"}, Enforced: []string{"bitlocker", "defender", "firewall"}}); err != nil {
		t.Fatal(err)
	}
	admin.do("GET", "/api/v1/intune/enroll/jobs?status=enrolled", nil, &jl)
	if jl.Total != 1 || jl.Jobs[0].ID != job.ID {
		t.Errorf("enrolled jobs: %+v", jl)
	}
	if cfgs := received(connE, agentproto.TypeAgentConfig); len(cfgs) != 0 || len(e.srv.intuneOwnedFor(devE)) != 0 {
		t.Errorf("agent config of an enrollment Intune does not list: %s", cfgs)
	}
	mdmOf := func(id string) map[string]any {
		var dv map[string]any
		admin.do("GET", "/api/v1/devices/"+id+"/intune", nil, &dv)
		m, _ := dv["mdm"].(map[string]any)
		return m
	}
	if m := mdmOf(devE); m["enrolled"] != true || m["inIntune"] != false {
		t.Errorf("mdm of an enrollment Intune does not list: %v", m)
	}
	// The sync finds the managed device: the online agent gets the areas
	// Intune owns at once.
	f.mu.Lock()
	f.extra = `,{"id":"m-e","serialNumber":"SER-E","deviceName":"PC-E"}`
	f.mu.Unlock()
	e.srv.runIntuneSync()
	cfgs := received(connE, agentproto.TypeAgentConfig)
	if len(cfgs) != 1 || !strings.Contains(string(cfgs[0]), `"intuneOwned":["bitlocker"]`) {
		t.Errorf("agent config after the sync: %s", cfgs)
	}
	if m := mdmOf(devE); m["inIntune"] != true {
		t.Errorf("mdm in Intune: %v", m)
	}
	// An unchanged report keeps it; another sync without changes sends
	// nothing.
	if err := e.srv.saveMDMReading(ctx, devE, agentproto.MDMInfo{Enrolled: true, Provider: "MS DM Server", UPN: "a@b.nl",
		PolicyAreas: []string{"bitlocker", "defender"}, Enforced: []string{"bitlocker", "defender", "firewall"}}); err != nil {
		t.Fatal(err)
	}
	e.srv.runIntuneSync()
	if cfgs := received(connE, agentproto.TypeAgentConfig); len(cfgs) != 0 || len(e.srv.intuneOwnedFor(devE)) != 1 {
		t.Errorf("agent config without a change: %s", cfgs)
	}
	// Gone from Intune: the agent resumes the areas.
	f.mu.Lock()
	f.extra = ""
	f.mu.Unlock()
	e.srv.runIntuneSync()
	if cfgs := received(connE, agentproto.TypeAgentConfig); len(cfgs) != 1 || strings.Contains(string(cfgs[0]), "intuneOwned") {
		t.Errorf("agent config after leaving Intune: %s", cfgs)
	}
	// Matched only to an Autopilot identity (no managed device): nothing.
	received(connP, agentproto.TypeAgentConfig)
	if err := e.srv.saveMDMReading(ctx, devP, agentproto.MDMInfo{Enrolled: true}); err != nil {
		t.Fatal(err)
	}
	if m := mdmOf(devP); m["inIntune"] != false || len(e.srv.intuneOwnedFor(devP)) != 0 || len(received(connP, agentproto.TypeAgentConfig)) != 0 {
		t.Errorf("mdm of a device only in Autopilot: %v", m)
	}
	if err := e.srv.saveMDMReading(ctx, devP, agentproto.MDMInfo{}); err != nil {
		t.Fatal(err)
	}
	// In Intune by its serial but no MDM report: nothing either.
	received(connM, agentproto.TypeAgentConfig)
	e.srv.pushAgentConfig(devM, scanSettings{InventoryMinutes: 61})
	if cfgs := received(connM, agentproto.TypeAgentConfig); len(cfgs) != 1 || strings.Contains(string(cfgs[0]), "intuneOwned") {
		t.Errorf("agent config of a device without MDM: %s", cfgs)
	}

	// Conflicts: defender (report) is enforced and has MDM policies;
	// bitlocker belongs to Intune.
	var cl struct {
		Conflicts []store.IntuneConflict `json:"conflicts"`
		Total     int                    `json:"total"`
	}
	admin.do("GET", "/api/v1/intune/conflicts", nil, &cl)
	if cl.Total != 1 || cl.Conflicts[0].Area != "defender" || cl.Conflicts[0].Owner != "report" || cl.Conflicts[0].Hostname != "PC-E" {
		t.Errorf("conflicts: %+v", cl)
	}
	var dv map[string]any
	admin.do("GET", "/api/v1/devices/"+devE+"/intune", nil, &dv)
	mdm, _ := dv["mdm"].(map[string]any)
	if mdm["enrolled"] != true || mdm["upn"] != "a@b.nl" || len(dv["conflicts"].([]any)) != 1 {
		t.Errorf("device view: %v", dv)
	}
	var list struct {
		Items []deviceListItem `json:"items"`
	}
	admin.do("GET", "/api/v1/devices", nil, &list)
	for _, it := range list.Items {
		if it.ID == devM && (it.Intune == nil || it.Intune.MDMEnrolled) {
			t.Errorf("device list M: %+v", it.Intune)
		}
		// MDM-enrolled without an Intune match: the field with mdmEnrolled.
		if it.ID == devE && (it.Intune == nil || !it.Intune.MDMEnrolled || it.Intune.Enrolled) {
			t.Errorf("device list E: %+v", it.Intune)
		}
	}
	admin.do("GET", "/api/v1/intune/conflicts?deviceId="+devM, nil, &cl)
	if cl.Total != 0 {
		t.Errorf("conflicts of M: %+v", cl)
	}
	// Paging: the total comes with the page, also past the end.
	admin.do("GET", "/api/v1/intune/conflicts?limit=1&offset=0", nil, &cl)
	if cl.Total != 1 || len(cl.Conflicts) != 1 {
		t.Errorf("conflicts page: %+v", cl)
	}
	admin.do("GET", "/api/v1/intune/conflicts?limit=1&offset=5", nil, &cl)
	if cl.Total != 1 || len(cl.Conflicts) != 0 {
		t.Errorf("conflicts past the end: %+v", cl)
	}
	// Another area left to Intune: no conflict any more.
	owners := settings.Ownership
	settings.Ownership = map[string]string{"bitlocker": "intune", "defender": "intune"}
	admin.do("PUT", "/api/v1/intune/settings", settings, nil)
	admin.do("GET", "/api/v1/intune/conflicts", nil, &cl)
	if cl.Total != 0 {
		t.Errorf("conflicts with defender owned by Intune: %+v", cl)
	}
	settings.Ownership = owners
	admin.do("PUT", "/api/v1/intune/settings", settings, nil)

	// Autopilot reset: confirmed by host name, or "<n> devices".
	reset := intuneEnrollReq{DeviceIDs: []string{devP}, Method: "autopilot-reset"}
	if code := admin.do("POST", "/api/v1/intune/enroll", reset, &ae); code != 400 || ae.Error != "confirm_required" {
		t.Errorf("unconfirmed reset: %d %+v", code, ae)
	}
	reset.DeviceIDs, reset.Confirm = []string{devP, devR}, "PC-P"
	if code := admin.do("POST", "/api/v1/intune/enroll", reset, &ae); code != 400 || ae.Error != "confirm_required" {
		t.Errorf("bulk reset with a host name: %d %+v", code, ae)
	}
	reset.Confirm = "2 devices"
	if code := admin.do("POST", "/api/v1/intune/enroll", reset, &res); code != 202 || len(res.Jobs) != 1 ||
		res.Jobs[0].Step != "wiping" || res.Skipped[0].DeviceID != devR || res.Skipped[0].Reason != "offline" {
		t.Errorf("reset: %d %+v", code, res)
	}
	if msgs := received(connP, agentproto.TypeIntuneEnroll); len(msgs) != 1 || !strings.Contains(string(msgs[0]), "autopilot-reset") {
		t.Errorf("reset message: %s", msgs)
	}

	// Reinstall needs a profile with the Autopilot hand-over, and osdeploy.
	reinstall := intuneEnrollReq{DeviceIDs: []string{devR}, Method: "reinstall"}
	if code := admin.do("POST", "/api/v1/intune/enroll", reinstall, &ae); code != 400 || ae.Error != "profile_required" {
		t.Errorf("reinstall without profile: %d %+v", code, ae)
	}
	admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"intune": true, "osdeploy": false}}, nil)
	if code := admin.do("POST", "/api/v1/intune/enroll", reinstall, &ae); code != 409 || ae.Error != "osdeploy_off" {
		t.Errorf("reinstall without osdeploy: %d %+v", code, ae)
	}

	// Jobs older than a day time out; a reinstall only after 7 days (the
	// PC is booted from the network by hand).
	var reinstallID int64
	queryRow(t, "INSERT INTO intune_enroll_jobs (device_id, method, status, step) VALUES ($1, 'reinstall', 'running', 'reinstalling') RETURNING id",
		[]any{devR}, &reinstallID)
	execSQL(t, "UPDATE intune_enroll_jobs SET created_at = now() - interval '25 hours' WHERE status = 'running'")
	e.srv.intuneEnrollProgress(ctx, true)
	admin.do("GET", "/api/v1/intune/enroll/jobs?status=error", nil, &jl)
	if jl.Total != 1 || jl.Jobs[0].Error != "timeout" || jl.Jobs[0].ErrorCode != "timeout" || jl.Jobs[0].DeviceID != devP {
		t.Errorf("timeout: %+v", jl)
	}
	admin.do("GET", "/api/v1/intune/enroll/jobs?status=running", nil, &jl)
	if jl.Total != 1 || jl.Jobs[0].ID != reinstallID {
		t.Errorf("reinstall after 25 hours: %+v", jl)
	}
	execSQL(t, "UPDATE intune_enroll_jobs SET created_at = now() - interval '6 days 23 hours' WHERE id = $1", reinstallID)
	e.srv.intuneEnrollProgress(ctx, true)
	admin.do("GET", "/api/v1/intune/enroll/jobs?status=running", nil, &jl)
	if jl.Total != 1 {
		t.Errorf("reinstall before 7 days: %+v", jl)
	}
	execSQL(t, "UPDATE intune_enroll_jobs SET created_at = now() - interval '7 days 1 minute' WHERE id = $1", reinstallID)
	e.srv.intuneEnrollProgress(ctx, true)
	admin.do("GET", "/api/v1/intune/enroll/jobs?deviceId="+devR, nil, &jl)
	if jl.Total != 1 || jl.Jobs[0].Status != "error" || jl.Jobs[0].ErrorCode != "timeout" {
		t.Errorf("reinstall after 7 days: %+v", jl)
	}

	// The final status of the agent, reported after the server gave up,
	// is never lost; a running status after that is ignored, and so is an
	// unknown code.
	resetJob := res.Jobs[0].ID
	status(connP, agentproto.IntuneEnrollStatus{JobID: resetJob, Status: "running", Step: "wiping"})
	admin.do("GET", "/api/v1/intune/enroll/jobs?deviceId="+devP, nil, &jl)
	if jl.Jobs[0].Status != "error" || jl.Jobs[0].ErrorCode != "timeout" {
		t.Errorf("running after timeout: %+v", jl.Jobs[0])
	}
	status(connP, agentproto.IntuneEnrollStatus{JobID: resetJob, Status: "error", Step: "wiping", Error: "access denied", ErrorCode: "wipe_access_denied"})
	admin.do("GET", "/api/v1/intune/enroll/jobs?deviceId="+devP, nil, &jl)
	if jl.Jobs[0].Error != "access denied" || jl.Jobs[0].ErrorCode != "wipe_access_denied" {
		t.Errorf("final after timeout: %+v", jl.Jobs[0])
	}
	status(connP, agentproto.IntuneEnrollStatus{JobID: resetJob, Status: "enrolled", ErrorCode: "made-up"})
	admin.do("GET", "/api/v1/intune/enroll/jobs?deviceId="+devP, nil, &jl)
	if jl.Jobs[0].Status != "error" || jl.Jobs[0].ErrorCode != "wipe_access_denied" {
		t.Errorf("a second final status: %+v", jl.Jobs[0])
	}

	// Remote actions.
	action := func(dev string, req intuneActionReq, out any) int {
		return admin.do("POST", "/api/v1/devices/"+dev+"/intune/actions", req, out)
	}
	if code := action(devM, intuneActionReq{Action: "sync"}, &ae); code != 409 || ae.Error != "actions_disabled" {
		t.Errorf("actions off: %d %+v", code, ae)
	}
	settings.Actions = true
	admin.do("PUT", "/api/v1/intune/settings", settings, nil)
	if code := tech.do("POST", "/api/v1/devices/"+devM+"/intune/actions", intuneActionReq{Action: "sync"}, nil); code != http.StatusForbidden {
		t.Errorf("technician action: %d", code)
	}
	if code := action(devM, intuneActionReq{Action: "sync"}, nil); code != 204 || f.last() != "m-1 syncDevice" {
		t.Errorf("sync: %d %q", code, f.last())
	}
	if code := action(devM, intuneActionReq{Action: "explode"}, &ae); code != 400 {
		t.Errorf("bad action: %d", code)
	}
	for _, confirm := range []string{"", "pc-m", "PC-M "} {
		if code := action(devM, intuneActionReq{Action: "wipe", Confirm: confirm}, &ae); code != 400 || ae.Error != "confirm_required" {
			t.Errorf("wipe confirm %q: %d %+v", confirm, code, ae)
		}
	}
	// A device without a host name: an empty confirmation never matches.
	execSQL(t, "UPDATE devices SET hostname = '' WHERE id = ANY($1::uuid[])", []string{devM, devR})
	if code := action(devM, intuneActionReq{Action: "wipe"}, &ae); code != 400 || ae.Error != "confirm_required" {
		t.Errorf("wipe of a device without host name: %d %+v", code, ae)
	}
	if code := admin.do("POST", "/api/v1/intune/enroll", intuneEnrollReq{DeviceIDs: []string{devR}, Method: "autopilot-reset"}, &ae); code != 400 ||
		ae.Error != "confirm_required" {
		t.Errorf("reset of a device without host name: %d %+v", code, ae)
	}
	execSQL(t, "UPDATE devices SET hostname = 'PC-M' WHERE id = $1", devM)
	execSQL(t, "UPDATE devices SET hostname = 'PC-R' WHERE id = $1", devR)
	if code := action(devM, intuneActionReq{Action: "autopilotReset", Confirm: "PC-M"}, nil); code != 204 ||
		f.last() != `m-1 wipe {"keepEnrollmentData":true,"keepUserData":false}` {
		t.Errorf("autopilot reset: %d %q", code, f.last())
	}
	if code := action(devE, intuneActionReq{Action: "reboot"}, &ae); code != 404 || ae.Error != "not_in_intune" {
		t.Errorf("not in intune: %d %+v", code, ae)
	}
	var ge map[string]string
	if code := action(devX, intuneActionReq{Action: "retire", Confirm: "PC-X"}, &ge); code != 502 || ge["error"] != "graph_forbidden" ||
		!strings.Contains(ge["message"], "PrivilegedOperations") {
		t.Errorf("forbidden: %d %v", code, ge)
	}
	entries, _ := e.st.ListAudit(ctx, store.AuditQuery{Search: "intune.action"})
	var ok, failed int
	for _, a := range entries {
		if a.Success {
			ok++
		} else {
			failed++
		}
	}
	if ok != 2 || failed != 1 {
		t.Errorf("audit: %d ok, %d failed", ok, failed)
	}
	if entries, _ := e.st.ListAudit(ctx, store.AuditQuery{Search: "intune.enroll"}); len(entries) < 3 {
		t.Errorf("enroll audit: %d", len(entries))
	}

	// A paused configuration: the agent's code is stored next to the
	// message; an unknown code is dropped.
	var reg store.Configuration
	if code := admin.do("POST", "/api/v1/configurations", map[string]any{"name": "Paused", "type": "registry", "platform": "windows",
		"groupIds": []int64{grp.ID}, "settings": map[string]any{"values": []any{
			map[string]any{"hive": "HKLM", "key": `SOFTWARE\Contoso`, "name": "Mode", "type": "dword", "value": "1"}}}}, &reg); code != 201 {
		t.Fatalf("configuration: %d", code)
	}
	report := func(code string) (stored, msg string) {
		env, _ := agentproto.NewEnvelope(agentproto.TypeConfigStatus, "", 1, agentproto.ConfigStatus{At: e.srv.now(),
			Items: []agentproto.ConfigItemStatus{{ID: reg.ID, Revision: reg.Revision, State: agentproto.ConfigWaiting,
				Message: "paused: Microsoft Intune manages configurations on this device", Code: code}}})
		if err := e.srv.handleConfigStatusMsg(ctx, connE, env); err != nil {
			t.Fatal(err)
		}
		queryRow(t, "SELECT code, message FROM device_configurations WHERE device_id = $1 AND configuration_id = $2",
			[]any{devE, reg.ID}, &stored, &msg)
		return stored, msg
	}
	if code, msg := report("paused_intune:configurations"); code != "paused_intune:configurations" || !strings.HasPrefix(msg, "paused:") {
		t.Errorf("config code: %q %q", code, msg)
	}
	if code, _ := report("<script>"); code != "" {
		t.Errorf("unknown config code kept: %q", code)
	}
}

func TestConfigStatusCode(t *testing.T) {
	for in, want := range map[string]string{"paused_intune:bitlocker": "paused_intune:bitlocker",
		"partly_paused_intune:defender": "partly_paused_intune:defender", "paused_intune:nope": "", "paused_intune": "",
		"other:bitlocker": "", "": ""} {
		if got := configStatusCode(in); got != want {
			t.Errorf("configStatusCode(%q) = %q", in, got)
		}
	}
}
