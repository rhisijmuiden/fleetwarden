package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/intune"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	testHash  = "SGFyZHdhcmVIYXNoMTIzNDU2Nzg5MA=="
	testEntra = "0f0f0f0f-1111-2222-3333-444455556666"
)

// fakeAutopilotGraph is a Graph that registers devices: an import reads
// pending once, then complete (serial OTHER: error
// ZtdDeviceAssignedToOtherTenant); a completed import appears in the
// Autopilot list. One managed device carries the Entra device ID testEntra.
type fakeAutopilotGraph struct {
	mu       sync.Mutex
	pilots   []map[string]any // windowsAutopilotDeviceIdentities
	imports  map[string]map[string]any
	polls    map[string]int
	deleted  int // imported records deleted
	updates  []map[string]string
	removed  []string
	nextID   int
	lastHash string
	posts    int // POSTs of imports
	lastBody map[string]any
}

func newFakeAutopilotGraph(t *testing.T) *fakeAutopilotGraph {
	f := &fakeAutopilotGraph{imports: map[string]map[string]any{}, polls: map[string]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/"+testTenant+"/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3599}`)
	})
	mux.HandleFunc("GET /graph/deviceManagement/managedDevices", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"value":[{"id":"m-entra","serialNumber":"INTUNE-D","deviceName":"PC-ENTRA","complianceState":"compliant",
			"azureADDeviceId":"%s","lastSyncDateTime":"2026-12-01T10:00:00Z"}]}`, strings.ToUpper(testEntra))
	})
	mux.HandleFunc("GET /graph/deviceManagement/windowsAutopilotDeviceIdentities", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"value": f.pilots})
	})
	mux.HandleFunc("POST /graph/deviceManagement/importedWindowsAutopilotDeviceIdentities", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.posts++
		f.nextID++
		id := fmt.Sprintf("imp-%d", f.nextID)
		f.imports[id], f.lastBody = b, b
		f.lastHash, _ = b["hardwareIdentifier"].(string)
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"id":%q}`, id)
	})
	mux.HandleFunc("GET /graph/deviceManagement/importedWindowsAutopilotDeviceIdentities", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		list := []map[string]any{}
		for id, b := range f.imports {
			list = append(list, map[string]any{"id": id, "importId": b["importId"], "serialNumber": b["serialNumber"]})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"value": list})
	})
	mux.HandleFunc("GET /graph/deviceManagement/importedWindowsAutopilotDeviceIdentities/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		id := r.PathValue("id")
		b, ok := f.imports[id]
		if !ok {
			w.WriteHeader(404)
			return
		}
		f.polls[id]++
		state := map[string]any{"deviceImportStatus": "pending", "deviceErrorCode": 0, "deviceErrorName": ""}
		if f.polls[id] > 1 {
			if b["serialNumber"] == "OTHER" {
				state = map[string]any{"deviceImportStatus": "error", "deviceErrorCode": 808, "deviceErrorName": "ZtdDeviceAssignedToOtherTenant"}
			} else {
				state["deviceImportStatus"] = "complete"
				if f.polls[id] == 2 {
					f.pilots = append(f.pilots, map[string]any{"id": "ap-" + id, "serialNumber": b["serialNumber"],
						"groupTag": b["groupTag"], "userPrincipalName": b["assignedUserPrincipalName"], "enrollmentState": "notContacted"})
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "state": state})
	})
	mux.HandleFunc("DELETE /graph/deviceManagement/importedWindowsAutopilotDeviceIdentities/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.deleted++
		delete(f.imports, r.PathValue("id"))
		w.WriteHeader(200)
	})
	mux.HandleFunc("POST /graph/deviceManagement/windowsAutopilotDeviceIdentities/{id}/updateDeviceProperties", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		b["id"] = r.PathValue("id")
		f.mu.Lock()
		f.updates = append(f.updates, b)
		for _, p := range f.pilots {
			if p["id"] == b["id"] {
				if v, ok := b["groupTag"]; ok {
					p["groupTag"] = v
				}
				if v, ok := b["userPrincipalName"]; ok {
					p["userPrincipalName"] = v
				}
			}
		}
		f.mu.Unlock()
		w.WriteHeader(204)
	})
	mux.HandleFunc("DELETE /graph/deviceManagement/windowsAutopilotDeviceIdentities/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.removed = append(f.removed, r.PathValue("id"))
		kept := f.pilots[:0]
		for _, p := range f.pilots {
			if p["id"] != r.PathValue("id") {
				kept = append(kept, p)
			}
		}
		f.pilots = kept
		w.WriteHeader(200)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	oldLogin, oldGraph := intuneLoginURL, intuneGraphURL
	intuneLoginURL, intuneGraphURL = ts.URL+"/login", ts.URL+"/graph"
	t.Cleanup(func() { intuneLoginURL, intuneGraphURL = oldLogin, oldGraph })
	return f
}

func TestIntuneAutopilot(t *testing.T) {
	f := newFakeAutopilotGraph(t)
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	ctx := t.Context()
	if code := admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"intune": true}}, nil); code != 200 {
		t.Fatalf("module on: %d", code)
	}
	settings := intuneSettingsReq{Enabled: true, TenantID: testTenant, ClientID: testClient, ClientSecret: "s3cret-value"}
	var v intuneSettingsView
	if code := admin.do("PUT", "/api/v1/intune/settings", settings, &v); code != 200 || v.AutopilotRegistration {
		t.Fatalf("settings: %d %+v", code, v)
	}

	var grp store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Pilot"}, &grp)
	devA := insertTestDevice(t, grp.ID, "PC-A")
	devB := insertTestDevice(t, grp.ID, "PC-B") // no hash
	devC := insertTestDevice(t, grp.ID, "PC-C") // owned by another tenant
	devD := insertTestDevice(t, grp.ID, "PC-D") // matched by Entra device ID
	devL := insertTestDevice(t, grp.ID, "LNX-1")
	execSQL(t, "UPDATE devices SET serial = 'SER-A' WHERE id = $1", devA)
	execSQL(t, "UPDATE devices SET serial = 'OTHER' WHERE id = $1", devC)
	execSQL(t, "UPDATE devices SET serial = 'D-LOCAL' WHERE id = $1", devD)
	execSQL(t, "UPDATE devices SET platform = 'linux' WHERE id = $1", devL)
	for _, id := range []string{devA, devC, devL} {
		if err := e.srv.saveAutopilotReading(ctx, id, agentproto.AutopilotInfo{Hash: testHash, ProductID: "00330-80000",
			CollectedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	// Not base64; base64 with a line break, which DecodeString accepts but
	// would split the CSV cell.
	for _, bad := range []string{"not base64!", "AAAA\r\nAAAA"} {
		if err := e.srv.saveAutopilotReading(ctx, devD, agentproto.AutopilotInfo{Hash: bad, EntraDeviceID: strings.ToUpper(testEntra)}); err != nil {
			t.Fatal(err)
		}
	}

	// While the feature switch is off every write route answers 409.
	var ae apiErr
	reg := autopilotRegisterReq{DeviceIDs: []string{devA}, GroupTag: "Sales"}
	if code := admin.do("POST", "/api/v1/intune/autopilot/register", reg, &ae); code != 409 || ae.Error != "autopilot_disabled" {
		t.Fatalf("disabled: %d %+v", code, ae)
	}
	settings.AutopilotRegistration, settings.ClientSecret = true, ""
	if code := admin.do("PUT", "/api/v1/intune/settings", settings, &v); code != 200 || !v.AutopilotRegistration {
		t.Fatalf("switch on: %d %+v", code, v)
	}

	// The device answers 200 also when not in Intune; never with the hash.
	var dv map[string]any
	_, raw := admin.raw("GET", "/api/v1/devices/"+devA+"/intune", nil)
	if err := json.Unmarshal(raw, &dv); err != nil || dv["inIntune"] != false || dv["hashPresent"] != true || dv["hashCollectedAt"] == nil ||
		strings.Contains(string(raw), testHash) || dv["lastImport"] != nil {
		t.Fatalf("device A: %s %v", raw, err)
	}
	admin.do("GET", "/api/v1/devices/"+devD+"/intune", nil, &dv)
	if dv["hashPresent"] != false || dv["hashError"] != "the agent sent an invalid hardware hash" || dv["entraDeviceId"] != testEntra {
		t.Errorf("device D: %v", dv)
	}

	// Validation.
	for _, c := range []struct {
		req  autopilotRegisterReq
		want string
	}{
		{autopilotRegisterReq{DeviceIDs: []string{devA}, GroupTag: "bad\x01tag"}, "invalid_group_tag"},
		{autopilotRegisterReq{DeviceIDs: []string{devA}, GroupTag: strings.Repeat("x", 129)}, "invalid_group_tag"},
		{autopilotRegisterReq{DeviceIDs: []string{devA}, AssignedUser: "nope"}, "invalid_assigned_user"},
		{autopilotRegisterReq{}, "bad_request"},
	} {
		if code := admin.do("POST", "/api/v1/intune/autopilot/register", c.req, &ae); code != 400 || ae.Error != c.want {
			t.Errorf("%+v: %d %+v", c.req, code, ae)
		}
	}
	many := make([]string, 501)
	for i := range many {
		many[i] = fmt.Sprintf("00000000-0000-0000-0000-%012d", i)
	}
	if code := admin.do("POST", "/api/v1/intune/autopilot/register", autopilotRegisterReq{DeviceIDs: many}, &ae); code != 400 || ae.Error != "too_many" {
		t.Errorf("too many: %d %+v", code, ae)
	}

	// Register: A and C are imported, the others skipped with a reason.
	var res struct {
		Imports []store.AutopilotImport `json:"imports"`
		Skipped []autopilotSkip         `json:"skipped"`
	}
	reg = autopilotRegisterReq{DeviceIDs: []string{devA, devB, devC, devL, "11111111-0000-0000-0000-000000000000", devA},
		GroupTag: " Sales ", AssignedUser: "a@b.nl"}
	if code := admin.do("POST", "/api/v1/intune/autopilot/register", reg, &res); code != 202 || len(res.Imports) != 2 {
		t.Fatalf("register: %d %+v", code, res)
	}
	reasons := map[string]string{}
	for _, s := range res.Skipped {
		reasons[s.DeviceID] = s.Reason
	}
	if reasons[devB] != "no_hash" || reasons[devL] != "not_windows" || reasons["11111111-0000-0000-0000-000000000000"] != "out_of_scope" || len(reasons) != 3 {
		t.Errorf("skipped: %v", reasons)
	}
	if p := res.Imports[0]; p.DeviceID != devA || p.Status != "pending" || p.GroupTag != "Sales" || p.AssignedUser != "a@b.nl" || p.CreatedBy == "" {
		t.Errorf("import: %+v", p)
	}
	if code := admin.do("POST", "/api/v1/intune/autopilot/register", autopilotRegisterReq{DeviceIDs: []string{devA}}, &res); code != 202 ||
		len(res.Imports) != 0 || res.Skipped[0].Reason != "already_registered" {
		t.Errorf("again: %d %+v", code, res)
	}

	// The pump posts, polls pending, then complete or error.
	byDevice := func() map[string]store.AutopilotImport {
		var l struct {
			Imports []store.AutopilotImport `json:"imports"`
			Total   int                     `json:"total"`
		}
		_, raw := admin.raw("GET", "/api/v1/intune/autopilot/imports", nil)
		if strings.Contains(string(raw), testHash) {
			t.Fatalf("hash in imports: %s", raw)
		}
		_ = json.Unmarshal(raw, &l)
		out := map[string]store.AutopilotImport{}
		for _, p := range l.Imports {
			out[p.DeviceID] = p
		}
		return out
	}
	waitFor(t, "autopilot imports", func() bool {
		e.srv.startAutopilotPump()
		m := byDevice()
		return m[devA].Status == "complete" && m[devC].Status == "error"
	})
	m := byDevice()
	if m[devC].ErrorCode != "ZtdDeviceAssignedToOtherTenant" || !strings.Contains(m[devC].Error, "another organization") {
		t.Errorf("error import: %+v", m[devC])
	}
	f.mu.Lock()
	if f.deleted != 2 || f.lastHash != testHash || f.nextID != 2 {
		t.Errorf("graph: deleted %d, imports %d", f.deleted, f.nextID)
	}
	f.mu.Unlock()

	// The completion starts a sync: A shows as in Autopilot; D is matched
	// by its Entra device ID (its serial is in no row).
	var row intune.Device
	waitFor(t, "sync after import", func() bool {
		var l struct {
			Devices []intune.Device `json:"devices"`
		}
		admin.do("GET", "/api/v1/intune/devices", nil, &l)
		for _, d := range l.Devices {
			if d.Serial == "SER-A" && d.AutopilotID != "" {
				row = d
				return true
			}
		}
		return false
	})
	if row.FleetDeviceID != devA || row.GroupTag != "Sales" || row.AssignedUser != "a@b.nl" {
		t.Errorf("row A: %+v", row)
	}
	var l struct {
		Devices []intune.Device `json:"devices"`
	}
	admin.do("GET", "/api/v1/intune/devices?q=INTUNE-D", nil, &l)
	if len(l.Devices) != 1 || l.Devices[0].FleetDeviceID != devD {
		t.Errorf("entra match: %+v", l.Devices)
	}
	admin.do("GET", "/api/v1/devices/"+devD+"/intune", nil, &dv)
	if dv["inIntune"] != true || dv["intuneId"] != "m-entra" {
		t.Errorf("device D in intune: %v", dv)
	}
	if sum, _ := e.st.IntuneSummaries(ctx, []string{devD}); !sum[devD].Enrolled {
		t.Errorf("summary D: %+v", sum)
	}
	inGroup := e.newScopedUser(admin, "apscoped", grp.ID)
	var other store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Elsewhere"}, &other)
	outside := e.newScopedUser(admin, "apoutside", other.ID)
	inGroup.do("GET", "/api/v1/intune/devices?q=INTUNE-D", nil, &l)
	if len(l.Devices) != 1 {
		t.Errorf("scoped entra match: %+v", l.Devices)
	}
	outside.do("GET", "/api/v1/intune/devices", nil, &l)
	if len(l.Devices) != 0 {
		t.Errorf("outside sees: %+v", l.Devices)
	}

	// Change the group tag; out of scope it is not found.
	hr := "HR"
	props := autopilotPropsReq{GroupTag: &hr}
	if code := outside.do("POST", "/api/v1/intune/autopilot/"+row.AutopilotID+"/properties", props, &ae); code != 404 {
		t.Errorf("properties out of scope: %d", code)
	}
	if code := admin.do("POST", "/api/v1/intune/autopilot/"+row.AutopilotID+"/properties", props, nil); code != 204 {
		t.Fatalf("properties: %d", code)
	}
	if _, sent := f.updates[0]["userPrincipalName"]; len(f.updates) != 1 || f.updates[0]["groupTag"] != "HR" || sent {
		t.Errorf("updates: %v", f.updates)
	}
	admin.do("GET", "/api/v1/intune/devices?q=SER-A", nil, &l)
	if len(l.Devices) != 1 || l.Devices[0].GroupTag != "HR" || l.Devices[0].AssignedUser != "a@b.nl" {
		t.Errorf("tag after change: %+v", l.Devices)
	}
	// An explicit empty user clears it; the tag stays.
	empty := ""
	if code := admin.do("POST", "/api/v1/intune/autopilot/"+row.AutopilotID+"/properties", autopilotPropsReq{AssignedUser: &empty}, nil); code != 204 {
		t.Fatalf("clear user: %d", code)
	}
	if _, sent := f.updates[1]["groupTag"]; sent || f.updates[1]["userPrincipalName"] != "" {
		t.Errorf("clear user sent: %v", f.updates[1])
	}
	admin.do("GET", "/api/v1/intune/devices?q=SER-A", nil, &l)
	if len(l.Devices) != 1 || l.Devices[0].GroupTag != "HR" || l.Devices[0].AssignedUser != "" {
		t.Errorf("after clearing user: %+v", l.Devices)
	}
	if code := admin.do("POST", "/api/v1/intune/autopilot/"+row.AutopilotID+"/properties", map[string]any{}, &ae); code != 400 {
		t.Errorf("empty body: %d", code)
	}
	if code := admin.do("POST", "/api/v1/intune/autopilot/nope/properties", props, &ae); code != 404 {
		t.Errorf("unknown id: %d", code)
	}

	// CSV export in Microsoft's format; only devices with a hash.
	body := strings.NewReader(fmt.Sprintf(`{"deviceIds":[%q,%q,%q],"groupTag":"Sales"}`, devA, devB, devC))
	resp, csvRaw := admin.raw("POST", "/api/v1/intune/autopilot/export", body)
	recs, err := csv.NewReader(strings.NewReader(string(csvRaw))).ReadAll()
	if resp.StatusCode != 200 || err != nil || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/csv") || len(recs) != 3 ||
		strings.Join(recs[0], ",") != "Device Serial Number,Windows Product ID,Hardware Hash,Group Tag,Assigned User" ||
		recs[1][0] != "SER-A" || recs[1][1] != "00330-80000" || recs[1][2] != testHash || recs[1][3] != "Sales" || recs[2][0] != "OTHER" {
		t.Errorf("export: %d %v %q", resp.StatusCode, err, csvRaw)
	}
	resp, csvRaw = outside.raw("POST", "/api/v1/intune/autopilot/export", strings.NewReader(fmt.Sprintf(`{"deviceIds":[%q]}`, devA)))
	if resp.StatusCode != 200 || strings.Contains(string(csvRaw), testHash) {
		t.Errorf("export out of scope: %d %q", resp.StatusCode, csvRaw)
	}

	// Remove from Autopilot.
	if code := admin.do("DELETE", "/api/v1/intune/autopilot/"+row.AutopilotID, nil, nil); code != 204 || len(f.removed) != 1 {
		t.Fatalf("delete: %d %v", code, f.removed)
	}
	admin.do("GET", "/api/v1/intune/devices?q=SER-A", nil, &l)
	if len(l.Devices) != 0 {
		t.Errorf("row after delete: %+v", l.Devices)
	}

	// Group rules: auto-register at the next sync, once.
	devE := insertTestDevice(t, grp.ID, "PC-E")
	execSQL(t, "UPDATE devices SET serial = 'SER-E' WHERE id = $1", devE)
	_ = e.srv.saveAutopilotReading(ctx, devE, agentproto.AutopilotInfo{Hash: testHash})
	rules := autopilotRulesBody{Rules: []store.AutopilotGroupRule{{GroupID: grp.ID, GroupTag: "Auto", AutoRegister: true}}}
	if code := admin.do("PUT", "/api/v1/intune/autopilot/group-rules", rules, &rules); code != 200 || len(rules.Rules) != 1 || rules.Rules[0].GroupTag != "Auto" {
		t.Fatalf("rules: %d %+v", code, rules)
	}
	bad := autopilotRulesBody{Rules: []store.AutopilotGroupRule{{GroupID: 999999}}}
	if code := admin.do("PUT", "/api/v1/intune/autopilot/group-rules", bad, &ae); code != 400 || ae.Error != "invalid_group" {
		t.Errorf("bad rule: %d %+v", code, ae)
	}
	tech := e.newUserClient(admin, "aptech", "technician")
	if code := tech.do("PUT", "/api/v1/intune/autopilot/group-rules", rules, nil); code != 403 {
		t.Errorf("technician rules: %d", code)
	}
	e.srv.autopilotAutoRegister(ctx)
	auto, _, err := e.st.ListAutopilotImports(ctx, store.AutopilotImportQuery{Scope: store.Scope{All: true}, DeviceID: devE})
	if err != nil || len(auto) != 1 || auto[0].GroupTag != "Auto" || auto[0].CreatedBy != "auto" {
		t.Errorf("auto-register: %+v %v", auto, err)
	}
	// B (no hash), C (failed before) and A (completed) are not registered.
	for _, id := range []string{devA, devB, devC} {
		got, _, _ := e.st.ListAutopilotImports(ctx, store.AutopilotImportQuery{Scope: store.Scope{All: true}, DeviceID: id})
		if len(got) > 1 || (id == devB && len(got) != 0) {
			t.Errorf("auto-register %s: %+v", id, got)
		}
	}
	e.srv.autopilotAutoRegister(ctx)
	if again, _, _ := e.st.ListAutopilotImports(ctx, store.AutopilotImportQuery{Scope: store.Scope{All: true}, DeviceID: devE}); len(again) != 1 {
		t.Errorf("auto-register twice: %+v", again)
	}

	// Asking an offline agent for the hash.
	if code := admin.do("POST", "/api/v1/devices/"+devA+"/intune/autopilot-hash", nil, &ae); code != 409 || ae.Error != "device_offline" {
		t.Errorf("collect: %d %+v", code, ae)
	}
	// Read-only users cannot register.
	viewer := e.newUserClient(admin, "apviewer", "readonly")
	if code := viewer.do("POST", "/api/v1/intune/autopilot/register", reg, nil); code != 403 {
		t.Errorf("viewer register: %d", code)
	}
	if code := tech.do("POST", "/api/v1/intune/autopilot/register", autopilotRegisterReq{DeviceIDs: []string{devB}}, nil); code != 202 {
		t.Errorf("technician register: %d", code)
	}

	// The hash is in no audit entry.
	entries, _ := e.st.ListAudit(ctx, store.AuditQuery{Search: "intune.autopilot"})
	actions := map[string]bool{}
	for _, a := range entries {
		actions[a.Action] = true
		if strings.Contains(fmt.Sprint(a.Details), testHash) {
			t.Errorf("hash in audit: %+v", a)
		}
	}
	for _, want := range []string{"intune.autopilot.register", "intune.autopilot.properties", "intune.autopilot.export",
		"intune.autopilot.delete", "intune.autopilot.rules"} {
		if !actions[want] {
			t.Errorf("audit %s missing: %v", want, actions)
		}
	}
}

// newScopedUser signs in a technician limited to the given device groups.
func (e *env) newScopedUser(admin *client, name string, groups ...int64) *client {
	e.t.Helper()
	if code := admin.do("POST", "/api/v1/users", createUserReq{Username: name, Role: "technician", Password: "blue-kettle-orbit-91",
		Scoped: true, ScopeGroups: groups}, nil); code != 201 {
		e.t.Fatalf("create scoped user: %d", code)
	}
	c := e.client()
	c.login(name, "blue-kettle-orbit-91")
	c.do("POST", "/api/v1/me/password", map[string]string{"current": "blue-kettle-orbit-91", "new": "green-lantern-pivot-37"}, nil)
	return c
}

// autopilotEnv is an environment with Intune connected to f and Autopilot
// registration on, and one Windows device with a hash (serial SER-A).
func autopilotEnv(t *testing.T) (*env, *client, string) {
	t.Helper()
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	if code := admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"intune": true}}, nil); code != 200 {
		t.Fatalf("module on: %d", code)
	}
	settings := intuneSettingsReq{Enabled: true, TenantID: testTenant, ClientID: testClient, ClientSecret: "s3cret-value",
		AutopilotRegistration: true}
	if code := admin.do("PUT", "/api/v1/intune/settings", settings, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	var grp store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Pilot"}, &grp)
	dev := insertTestDevice(t, grp.ID, "PC-A")
	execSQL(t, "UPDATE devices SET serial = 'SER-A' WHERE id = $1", dev)
	if err := e.srv.saveAutopilotReading(t.Context(), dev, agentproto.AutopilotInfo{Hash: testHash, CollectedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return e, admin, dev
}

// TestAutopilotImportIdempotent checks that the pump sends a stable importId
// and that an import whose post may have reached Microsoft (post_tried, the
// answer lost to a timeout or a restart) is looked up instead of posted
// again.
func TestAutopilotImportIdempotent(t *testing.T) {
	f := newFakeAutopilotGraph(t)
	e, _, dev := autopilotEnv(t)
	ctx := t.Context()
	// Created in the store: the register route would start the pump in the
	// background, and the steps below run it by hand.
	register := func() store.AutopilotImport {
		imps, err := e.st.CreateAutopilotImports(ctx, []store.AutopilotImport{{DeviceID: dev, Serial: "SER-A", CreatedBy: "test"}})
		if err != nil || len(imps) != 1 {
			t.Fatalf("create import: %+v %v", imps, err)
		}
		return imps[0]
	}
	graphID := func(id int64) (g string, tried bool) {
		queryRow(t, "SELECT graph_id, post_tried FROM intune_autopilot_imports WHERE id = $1", []any{id}, &g, &tried)
		return
	}

	// A normal post: importId sent, post_tried recorded.
	p := register()
	if p.ImportID == "" || p.PostTried {
		t.Fatalf("new import: %+v", p)
	}
	e.srv.autopilotPump(ctx)
	g, tried := graphID(p.ID)
	f.mu.Lock()
	if f.posts != 1 || f.lastBody["importId"] != p.ImportID || g != "imp-1" || !tried {
		t.Errorf("first post: posts %d importId %v graph %q tried %v", f.posts, f.lastBody["importId"], g, tried)
	}
	// Finish it so the device can be registered again below.
	f.imports = map[string]map[string]any{}
	f.mu.Unlock()
	execSQL(t, "UPDATE intune_autopilot_imports SET status = 'error' WHERE id = $1", p.ID)

	// The post reached Microsoft but the server never got the answer.
	p = register()
	execSQL(t, "UPDATE intune_autopilot_imports SET post_tried = true WHERE id = $1", p.ID)
	f.mu.Lock()
	f.imports["imp-lost"] = map[string]any{"importId": p.ImportID, "serialNumber": "SER-A"}
	f.mu.Unlock()
	e.srv.autopilotPump(ctx)
	if g, _ := graphID(p.ID); g != "imp-lost" || f.posts != 1 {
		t.Errorf("lost answer: graph %q posts %d, want imp-lost and no new post", g, f.posts)
	}
	execSQL(t, "UPDATE intune_autopilot_imports SET status = 'error' WHERE id = $1", p.ID)

	// The post was tried but never reached Microsoft: it is posted now.
	p = register()
	execSQL(t, "UPDATE intune_autopilot_imports SET post_tried = true WHERE id = $1", p.ID)
	e.srv.autopilotPump(ctx)
	if g, _ := graphID(p.ID); g == "" || g == "imp-lost" || f.posts != 2 {
		t.Errorf("tried, not arrived: graph %q posts %d", g, f.posts)
	}
}

// TestAutopilotExportEscapes checks the CSV export against formula
// injection: serial, product ID and group tag get an apostrophe in front of
// =, @, tab and CR, and in front of + and - unless only letters, digits and
// "-_. " follow; the hash never changes.
func TestAutopilotExportEscapes(t *testing.T) {
	newFakeAutopilotGraph(t)
	e, admin, dev := autopilotEnv(t)
	const hash = "+AAA/w==" // base64 that starts with "+"
	execSQL(t, `UPDATE devices SET serial = $2 WHERE id = $1`, dev, "=HYPERLINK(\"http://x\",\"y\")")
	if err := e.srv.saveAutopilotReading(t.Context(), dev, agentproto.AutopilotInfo{Hash: hash, ProductID: "@SUM(1+1)"}); err != nil {
		t.Fatal(err)
	}
	body := strings.NewReader(fmt.Sprintf(`{"deviceIds":[%q],"groupTag":"-2+3"}`, dev))
	resp, raw := admin.raw("POST", "/api/v1/intune/autopilot/export", body)
	recs, err := csv.NewReader(strings.NewReader(string(raw))).ReadAll()
	if resp.StatusCode != 200 || err != nil || len(recs) != 2 {
		t.Fatalf("export: %d %v %q", resp.StatusCode, err, raw)
	}
	want := []string{"'=HYPERLINK(\"http://x\",\"y\")", "'@SUM(1+1)", hash, "'-2+3", ""}
	if !slices.Equal(recs[1], want) {
		t.Errorf("row %q, want %q", recs[1], want)
	}

	for in, want := range map[string]string{
		"": "", "SER-1": "SER-1", "=1+1": "'=1+1", "@x": "'@x", "\tx": "'\tx", "\rx": "'\rx",
		"a=b": "a=b", " =x": " =x",
		// Real serial numbers that start with + or - stay as they are: the
		// Autopilot import would read an apostrophe as part of the serial.
		"-1": "-1", "+1": "+1", "-ABC123": "-ABC123", "+5CG_12.3 X": "+5CG_12.3 X", "-": "-",
		// Anything a formula needs beyond that is escaped.
		"+1+2": "'+1+2", "-2+3": "'-2+3", "-SUM(A1)": "'-SUM(A1)", "+cmd|' /C calc'!A0": "'+cmd|' /C calc'!A0",
		"-A1!B2": "'-A1!B2", "-a=b": "'-a=b", "-x\ty": "'-x\ty", "-é": "'-é",
	} {
		if got := autopilotCSVCell(in); got != want {
			t.Errorf("autopilotCSVCell(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestIntuneSyncFollowUp checks that a sync asked for while one runs (an
// Autopilot import completed) runs after it, once, and that it starts at
// once when none runs.
func TestIntuneSyncFollowUp(t *testing.T) {
	var (
		mu      sync.Mutex
		reads   int
		entered = make(chan struct{}, 4)
		release = make(chan struct{})
	)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/"+testTenant+"/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3599}`)
	})
	mux.HandleFunc("GET /graph/deviceManagement/managedDevices", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reads++
		first := reads == 1
		mu.Unlock()
		entered <- struct{}{}
		if first {
			<-release
		}
		fmt.Fprint(w, `{"value":[]}`)
	})
	mux.HandleFunc("GET /graph/deviceManagement/windowsAutopilotDeviceIdentities", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"value":[]}`)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	oldLogin, oldGraph := intuneLoginURL, intuneGraphURL
	intuneLoginURL, intuneGraphURL = ts.URL+"/login", ts.URL+"/graph"
	defer func() { intuneLoginURL, intuneGraphURL = oldLogin, oldGraph }()

	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"intune": true}}, nil)
	req := intuneSettingsReq{Enabled: true, TenantID: testTenant, ClientID: testClient, ClientSecret: "s3cret-value"}
	if code := admin.do("PUT", "/api/v1/intune/settings", req, nil); code != 200 {
		t.Fatal(code)
	}
	idle := func() bool {
		e.srv.intune.mu.Lock()
		defer e.srv.intune.mu.Unlock()
		return !e.srv.intune.running
	}
	waitFor(t, "no sync", idle)

	if !e.srv.startIntuneSync() {
		t.Fatal("sync did not start")
	}
	<-entered // the sync is reading Intune
	e.srv.queueIntuneSync()
	e.srv.queueIntuneSync() // twice during one sync: one follow-up
	if e.srv.startIntuneSync() {
		t.Error("second sync started while one runs")
	}
	close(release)
	waitFor(t, "follow-up sync", idle)
	mu.Lock()
	if reads != 2 {
		t.Errorf("Intune read %d times, want 2", reads)
	}
	mu.Unlock()

	// Without a running sync it starts at once.
	e.srv.queueIntuneSync()
	<-entered
	waitFor(t, "queued sync", idle)
	mu.Lock()
	if reads != 3 {
		t.Errorf("Intune read %d times, want 3", reads)
	}
	mu.Unlock()
}

// TestAutopilotIdentifierConflict checks that a user with a limited scope
// cannot change, remove, register or export an Autopilot identity whose
// serial number or Entra device ID a device outside the scope reports too
// (the agent reports both, so a device in scope could claim them), and that
// users with full scope are not affected.
func TestAutopilotIdentifierConflict(t *testing.T) {
	newFakeAutopilotGraph(t)
	e, admin, _ := autopilotEnv(t)
	ctx := t.Context()
	var mine, theirs store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Mine"}, &mine)
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Theirs"}, &theirs)
	scoped := e.newScopedUser(admin, "apconflict", mine.ID)

	const entra2 = "1a1a1a1a-2222-3333-4444-555566667777"
	newDev := func(grp int64, host, serial, entra string, seenAgo time.Duration) string {
		id := insertTestDevice(t, grp, host)
		execSQL(t, "UPDATE devices SET serial = $2, last_seen_at = now() - $3::interval WHERE id = $1", id, serial,
			fmt.Sprintf("%d seconds", int(seenAgo.Seconds())))
		if err := e.srv.saveAutopilotReading(ctx, id, agentproto.AutopilotInfo{Hash: testHash, EntraDeviceID: entra,
			CollectedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// Same serial in both groups; the device in scope is seen last, so the
	// row is matched to it and in scope.
	newDev(mine.ID, "PC-DUP-IN", "DUP-1", "", 0)
	newDev(theirs.ID, "PC-DUP-OUT", "dup-1 ", "", time.Hour)
	// Same Entra device ID in both groups; the row has a serial no device has.
	newDev(mine.ID, "PC-ENT-IN", "ENT-IN", strings.ToUpper(entra2), 0)
	newDev(theirs.ID, "PC-ENT-OUT", "ENT-OUT", entra2, time.Hour)
	// No conflict.
	clean := newDev(mine.ID, "PC-CLEAN", "CLEAN-1", "", 0)
	for _, r := range []struct{ key, serial, ap, entra string }{
		{"DUP-1", "DUP-1", "ap-dup", ""}, {"AP-ENT", "AP-ENT", "ap-ent", strings.ToUpper(entra2)}, {"CLEAN-1", "CLEAN-1", "ap-clean", ""},
	} {
		execSQL(t, `INSERT INTO intune_devices (serial_key, serial, autopilot_id, azure_ad_device_id) VALUES ($1, $2, $3, $4)`,
			r.key, r.serial, r.ap, r.entra)
	}

	tag := "HR"
	props := autopilotPropsReq{GroupTag: &tag}
	var ae apiErr
	for _, ap := range []string{"ap-dup", "ap-ent"} {
		if code := scoped.do("POST", "/api/v1/intune/autopilot/"+ap+"/properties", props, &ae); code != 409 || ae.Error != "identifier_conflict" {
			t.Errorf("scoped properties %s: %d %+v", ap, code, ae)
		}
		ae = apiErr{}
		if code := scoped.do("DELETE", "/api/v1/intune/autopilot/"+ap, nil, &ae); code != 409 || ae.Error != "identifier_conflict" {
			t.Errorf("scoped delete %s: %d %+v", ap, code, ae)
		}
	}
	if code := scoped.do("POST", "/api/v1/intune/autopilot/ap-clean/properties", props, nil); code != 204 {
		t.Errorf("scoped properties without conflict: %d", code)
	}
	if code := admin.do("POST", "/api/v1/intune/autopilot/ap-dup/properties", props, nil); code != 204 {
		t.Errorf("admin properties: %d", code)
	}

	// Register and export (devices not in Autopilot yet): refused for the
	// scoped user when one of the devices clashes, allowed without a clash
	// and for full scope.
	const entra3 = "2b2b2b2b-2222-3333-4444-555566667777"
	regDup := newDev(mine.ID, "PC-REG-DUP", "DUP-2", "", 0)
	newDev(theirs.ID, "PC-REG-DUP-OUT", "DUP-2", "", time.Hour)
	regEnt := newDev(mine.ID, "PC-REG-ENT", "REG-ENT", entra3, 0)
	newDev(theirs.ID, "PC-REG-ENT-OUT", "REG-ENT-OUT", entra3, time.Hour)
	clean = newDev(mine.ID, "PC-CLEAN-2", "CLEAN-2", "", 0)
	for _, id := range []string{regDup, regEnt} {
		ae = apiErr{}
		if code := scoped.do("POST", "/api/v1/intune/autopilot/register", autopilotRegisterReq{DeviceIDs: []string{clean, id}}, &ae); code != 409 ||
			ae.Error != "identifier_conflict" {
			t.Errorf("scoped register %s: %d %+v", id, code, ae)
		}
		resp, raw := scoped.raw("POST", "/api/v1/intune/autopilot/export", strings.NewReader(fmt.Sprintf(`{"deviceIds":[%q]}`, id)))
		if resp.StatusCode != 409 || strings.Contains(string(raw), testHash) || !strings.Contains(string(raw), "identifier_conflict") {
			t.Errorf("scoped export %s: %d %s", id, resp.StatusCode, raw)
		}
	}
	if imps, _, _ := e.st.ListAutopilotImports(ctx, store.AutopilotImportQuery{Scope: store.Scope{All: true}, DeviceID: clean}); len(imps) != 0 {
		t.Errorf("refused register created imports: %+v", imps)
	}
	resp, raw := scoped.raw("POST", "/api/v1/intune/autopilot/export", strings.NewReader(fmt.Sprintf(`{"deviceIds":[%q]}`, clean)))
	if resp.StatusCode != 200 || !strings.Contains(string(raw), testHash) {
		t.Errorf("scoped export without conflict: %d", resp.StatusCode)
	}
	var res struct {
		Imports []store.AutopilotImport `json:"imports"`
	}
	if code := scoped.do("POST", "/api/v1/intune/autopilot/register", autopilotRegisterReq{DeviceIDs: []string{clean}}, &res); code != 202 ||
		len(res.Imports) != 1 {
		t.Errorf("scoped register without conflict: %d %+v", code, res)
	}
	if code := admin.do("POST", "/api/v1/intune/autopilot/register", autopilotRegisterReq{DeviceIDs: []string{regDup, regEnt}}, &res); code != 202 ||
		len(res.Imports) != 2 {
		t.Errorf("admin register: %d %+v", code, res)
	}

	entries, _ := e.st.ListAudit(ctx, store.AuditQuery{Search: "intune.autopilot"})
	refused := 0
	for _, a := range entries {
		if !a.Success && strings.Contains(fmt.Sprint(a.Details), "identifier_conflict") {
			refused++
		}
	}
	if refused == 0 {
		t.Error("no audit entry for a refused request")
	}
}

// TestAutopilotAskDebounce checks that a device is asked for its hash at
// most once a minute: by hand (429 too_soon) and by a register of a device
// without hash (no message).
func TestAutopilotAskDebounce(t *testing.T) {
	newFakeAutopilotGraph(t)
	e, admin, dev := autopilotEnv(t)
	_, serverKey, _ := ed25519.GenerateKey(rand.Reader)
	agentPub, _, _ := ed25519.GenerateKey(rand.Reader)
	c := &agentConn{deviceID: dev, sess: agentproto.NewSession(make([]byte, 32), serverKey, agentPub, agentproto.ToAgent),
		out: make(chan *agentproto.Envelope, 16), cancel: func() {}}
	e.srv.hub.add(c)
	now := time.Now()
	e.srv.now = func() time.Time { return now }
	defer func() { e.srv.now = time.Now }()
	asked := func() int {
		n := 0
		for {
			select {
			case m := <-c.out:
				if m.Type == agentproto.TypeAutopilotRequest {
					n++
				}
			default:
				return n
			}
		}
	}
	path := "/api/v1/devices/" + dev + "/intune/autopilot-hash"
	var ae apiErr
	if code := admin.do("POST", path, nil, nil); code != 202 || asked() != 1 {
		t.Fatalf("first ask: %d", code)
	}
	if code := admin.do("POST", path, nil, &ae); code != 429 || ae.Error != "too_soon" || asked() != 0 {
		t.Errorf("second ask: %d %+v", code, ae)
	}
	// Register without hash: skipped no_hash, the agent is not asked again
	// within the minute.
	execSQL(t, "UPDATE device_autopilot SET hardware_hash = '' WHERE device_id = $1", dev)
	var res struct {
		Skipped []autopilotSkip `json:"skipped"`
	}
	if code := admin.do("POST", "/api/v1/intune/autopilot/register", autopilotRegisterReq{DeviceIDs: []string{dev}}, &res); code != 202 ||
		len(res.Skipped) != 1 || res.Skipped[0].Reason != "no_hash" || asked() != 0 {
		t.Errorf("register no_hash within the minute: %d %+v", code, res)
	}
	now = now.Add(autopilotAskEvery)
	if code := admin.do("POST", "/api/v1/intune/autopilot/register", autopilotRegisterReq{DeviceIDs: []string{dev}}, &res); code != 202 ||
		asked() != 1 {
		t.Errorf("register no_hash after a minute: %d", code)
	}
	if code := admin.do("POST", path, nil, &ae); code != 429 || ae.Error != "too_soon" {
		t.Errorf("ask after register: %d %+v", code, ae)
	}
	now = now.Add(autopilotAskEvery)
	if code := admin.do("POST", path, nil, nil); code != 202 || asked() != 1 {
		t.Errorf("ask after a minute: %d", code)
	}
	// An offline device is not held back: a request that was not sent does
	// not count.
	e.srv.hub.remove(c)
	now = now.Add(autopilotAskEvery)
	for i := 0; i < 2; i++ {
		if code := admin.do("POST", path, nil, &ae); code != 409 || ae.Error != "device_offline" {
			t.Errorf("offline ask %d: %d %+v", i, code, ae)
		}
	}
}

// TestGraphFailureMessage checks that a network error is not passed on in
// the 502 answer (it names hosts and addresses), and a Graph answer is.
func TestGraphFailureMessage(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		err       error
		code, msg string
	}{
		{&url.Error{Op: "Post", URL: "https://10.1.2.3/secret", Err: errors.New("dial tcp 10.1.2.3:443: connection refused")},
			"graph_error", "could not reach Microsoft Graph"},
		{&intune.GraphError{Status: 400, Code: "BadRequest", Msg: "nope"}, "graph_error", "Microsoft Graph 400 BadRequest: nope"},
		{&intune.GraphError{Status: 403, Code: "Forbidden"}, "graph_forbidden", ""},
	} {
		w := httptest.NewRecorder()
		e.srv.graphFailure(w, httptest.NewRequest("POST", "/x", nil), c.err)
		var b map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		if w.Code != 502 || b["error"] != c.code || (c.msg != "" && b["message"] != c.msg) || strings.Contains(w.Body.String(), "10.1.2.3") {
			t.Errorf("%v: %d %s", c.err, w.Code, w.Body.String())
		}
	}
}
