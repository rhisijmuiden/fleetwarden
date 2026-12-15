package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rhisijmuiden/fleetwarden/internal/intune"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	testTenant = "11111111-2222-3333-4444-555555555555"
	testClient = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
)

// fakeIntune is a token endpoint and a Graph with one managed device and two
// Autopilot identities.
func fakeIntune(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/"+testTenant+"/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("client_secret") != "s3cret-value" && r.PostForm.Get("client_assertion") == "" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided."}`)
			return
		}
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3599}`)
	})
	mux.HandleFunc("GET /graph/deviceManagement/managedDevices", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"value":[{"id":"m1","serialNumber":"SER-1","deviceName":"PC-INTUNE","complianceState":"compliant",
			"lastSyncDateTime":"2026-12-01T10:00:00Z"}]}`)
	})
	mux.HandleFunc("GET /graph/deviceManagement/windowsAutopilotDeviceIdentities", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"value":[{"id":"a1","serialNumber":"ser-1","groupTag":"Sales","enrollmentState":"enrolled"},
			{"id":"a2","serialNumber":"SER-2","enrollmentState":"notContacted"}]}`)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	oldLogin, oldGraph := intuneLoginURL, intuneGraphURL
	intuneLoginURL, intuneGraphURL = ts.URL+"/login", ts.URL+"/graph"
	t.Cleanup(func() { intuneLoginURL, intuneGraphURL = oldLogin, oldGraph })
	return ts
}

func TestIntune(t *testing.T) {
	fakeIntune(t)
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	if code := admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"intune": true}}, nil); code != 200 {
		t.Fatalf("module on: %d", code)
	}

	var v intuneSettingsView
	if code := admin.do("GET", "/api/v1/intune/settings", nil, &v); code != 200 || v.Enabled || v.AuthMethod != "secret" || v.SyncIntervalMinutes != 15 {
		t.Fatalf("defaults: %d %+v", code, v)
	}
	var ae apiErr
	for _, c := range []struct {
		req  intuneSettingsReq
		want string
	}{
		{intuneSettingsReq{Enabled: true, TenantID: "evil.example/x", ClientID: testClient, ClientSecret: "x"}, "invalid_tenant_id"},
		{intuneSettingsReq{Enabled: true, TenantID: testTenant, ClientID: "nope", ClientSecret: "x"}, "invalid_client_id"},
		{intuneSettingsReq{Enabled: true, TenantID: testTenant, ClientID: testClient}, "credential_required"},
		{intuneSettingsReq{TenantID: testTenant, SyncIntervalMinutes: 2}, "invalid_interval"},
		{intuneSettingsReq{TenantID: testTenant, AuthMethod: "certificate", CertificatePEM: "x", PrivateKeyPEM: "y"}, "invalid_certificate"},
	} {
		if code := admin.do("PUT", "/api/v1/intune/settings", c.req, &ae); code != 400 || ae.Error != c.want {
			t.Errorf("%+v: %d %+v, want %s", c.req, code, ae, c.want)
		}
	}
	var te apiErr
	if code := admin.do("POST", "/api/v1/intune/sync", nil, &te); code != 409 || te.Error != "not_configured" {
		t.Errorf("sync unconfigured: %d %+v", code, te)
	}

	// Save with a secret: it is sealed and never sent back.
	req := intuneSettingsReq{Enabled: true, TenantID: strings.ToUpper(testTenant), ClientID: testClient, ClientSecret: "s3cret-value", SyncIntervalMinutes: 30}
	if code := admin.do("PUT", "/api/v1/intune/settings", req, &v); code != 200 || !v.ClientSecretSet || v.TenantID != testTenant || v.SyncIntervalMinutes != 30 {
		t.Fatalf("save: %d %+v", code, v)
	}
	var raw map[string]any
	if err := e.st.GetSetting(t.Context(), keyIntune, &raw); err != nil || raw["clientSecret"] == "s3cret-value" || raw["clientSecret"] == "" {
		t.Errorf("secret not sealed: %v %v", raw["clientSecret"], err)
	}

	var res intuneTestResult
	if code := admin.do("POST", "/api/v1/intune/test", nil, &res); code != 200 || !res.OK || len(res.Permissions) != 4 || res.Permissions[2].Granted != nil {
		t.Errorf("test: %d %+v", code, res)
	}

	// A FleetWarden device with the same serial gets matched.
	var grp store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Intune"}, &grp)
	devID := insertTestDevice(t, grp.ID, "PC-01")
	execSQL(t, "UPDATE devices SET serial = ' ser-1' WHERE id = $1", devID)
	other := insertTestDevice(t, grp.ID, "PC-02")

	if code := admin.do("POST", "/api/v1/intune/sync", nil, nil); code != 202 {
		t.Fatalf("sync: %d", code)
	}
	waitFor(t, "intune sync", func() bool {
		admin.do("GET", "/api/v1/intune/settings", nil, &v)
		return v.LastSync != nil
	})
	if v.DeviceCount != 2 || v.MatchedCount != 1 || v.IntuneOnlyCount != 1 || v.AutopilotOnlyCount != 1 || v.LastSyncError != "" {
		t.Fatalf("after sync: %+v", v)
	}

	var list struct {
		Devices []intune.Device `json:"devices"`
	}
	admin.do("GET", "/api/v1/intune/devices?filter=matched", nil, &list)
	if len(list.Devices) != 1 || list.Devices[0].FleetDeviceID != devID || list.Devices[0].AutopilotID != "a1" || list.Devices[0].GroupTag != "Sales" {
		t.Errorf("matched: %+v", list.Devices)
	}
	admin.do("GET", "/api/v1/intune/devices?filter=autopilot-only", nil, &list)
	if len(list.Devices) != 1 || list.Devices[0].Serial != "SER-2" {
		t.Errorf("autopilot-only: %+v", list.Devices)
	}
	admin.do("GET", "/api/v1/intune/devices?filter=intune-only&q=ser-2", nil, &list)
	if len(list.Devices) != 1 {
		t.Errorf("intune-only: %+v", list.Devices)
	}

	var one intune.Device
	if code := admin.do("GET", "/api/v1/devices/"+devID+"/intune", nil, &one); code != 200 || one.IntuneID != "m1" {
		t.Errorf("device intune: %d %+v", code, one)
	}
	// Part 2: a device not in Intune answers 200 with inIntune false.
	var notIn map[string]any
	if code := admin.do("GET", "/api/v1/devices/"+other+"/intune", nil, &notIn); code != 200 || notIn["inIntune"] != false || notIn["intuneId"] != nil {
		t.Errorf("not in intune: %d %+v", code, notIn)
	}

	// The device list carries the Intune state of matched devices.
	var devs struct {
		Items []struct {
			ID     string               `json:"id"`
			Intune *store.IntuneSummary `json:"intune"`
		} `json:"items"`
	}
	admin.do("GET", "/api/v1/devices", nil, &devs)
	for _, d := range devs.Items {
		if (d.ID == devID) != (d.Intune != nil) {
			t.Errorf("device %s intune %+v", d.ID, d.Intune)
		}
		if d.Intune != nil && (!d.Intune.Enrolled || !d.Intune.Autopilot || d.Intune.ComplianceState != "compliant" || d.Intune.GroupTag != "Sales") {
			t.Errorf("summary: %+v", d.Intune)
		}
	}

	intuneMatchingAndPaging(t, e, admin, grp.ID, devID, other)
	intuneScope(t, e, admin, grp.ID, devID)

	// Certificate: generated on the server; the key stays there.
	var gen map[string]string
	if code := admin.do("POST", "/api/v1/intune/settings/generate-certificate", nil, &gen); code != 200 || gen["thumbprint"] == "" ||
		!strings.Contains(gen["certificatePem"], "CERTIFICATE") || strings.Contains(fmt.Sprint(gen), "PRIVATE") {
		t.Fatalf("generate: %d %v", code, gen)
	}
	req = intuneSettingsReq{Enabled: true, TenantID: testTenant, ClientID: testClient, AuthMethod: "certificate"}
	if code := admin.do("PUT", "/api/v1/intune/settings", req, &v); code != 200 || !v.CertificateSet || v.CertificateThumbprint != gen["thumbprint"] || v.CertificateNotAfter == nil {
		t.Fatalf("certificate: %d %+v", code, v)
	}
	// The public certificate can be downloaded again, never the key.
	var rawView map[string]any
	admin.do("GET", "/api/v1/intune/settings", nil, &rawView)
	if rawView["certificatePem"] != gen["certificatePem"] || strings.Contains(fmt.Sprint(rawView), "PRIVATE") {
		t.Errorf("certificatePem: %v", rawView)
	}
	// The workers' copy of the settings follows a save at once.
	if c, err := e.srv.cachedIntune(t.Context()); err != nil || c.AuthMethod != "certificate" || !c.Enabled {
		t.Errorf("cached settings: %+v %v", c, err)
	}
	if code := admin.do("POST", "/api/v1/intune/test", nil, &res); code != 200 || !res.OK {
		t.Errorf("test with certificate: %d %+v", code, res)
	}

	// A read-only user can look but not change.
	viewer := e.newUserClient(admin, "intuneviewer", "readonly")
	if code := viewer.do("GET", "/api/v1/intune/devices", nil, nil); code != 200 {
		t.Errorf("viewer list: %d", code)
	}
	if code := viewer.do("POST", "/api/v1/intune/sync", nil, nil); code != 403 {
		t.Errorf("viewer sync: %d", code)
	}

	// Switched off: the routes are gone and the list has no Intune field.
	admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"intune": false}}, nil)
	if code := admin.do("GET", "/api/v1/intune/devices", nil, &ae); code != 404 || ae.Error != "module_disabled" {
		t.Errorf("module off: %d %+v", code, ae)
	}
	devs.Items = nil
	admin.do("GET", "/api/v1/devices", nil, &devs)
	for _, d := range devs.Items {
		if d.Intune != nil {
			t.Errorf("intune field while off: %+v", d)
		}
	}

	entries, _ := e.st.ListAudit(t.Context(), store.AuditQuery{Search: "intune."})
	actions := map[string]bool{}
	for _, a := range entries {
		actions[a.Action] = true
		if strings.Contains(fmt.Sprint(a.Details), "s3cret") {
			t.Errorf("secret in audit: %+v", a)
		}
	}
	if !actions["intune.settings"] || !actions["intune.sync"] {
		t.Errorf("audit: %v", actions)
	}
}

// intuneMatchingAndPaging checks that matching is live (no sync needed) and
// follows the rules of intune.Match before it moved into the database, and
// the optional paging of the Intune device list. After the first sync there
// are rows SER-1 (matched to devID) and SER-2.
func intuneMatchingAndPaging(t *testing.T, e *env, admin *client, groupID int64, devID, other string) {
	t.Helper()
	type listRes struct {
		Devices []intune.Device `json:"devices"`
		Total   int             `json:"total"`
	}
	fleetOf := func() map[string]string {
		var l listRes
		admin.do("GET", "/api/v1/intune/devices", nil, &l)
		out := map[string]string{}
		for _, d := range l.Devices {
			out[d.Serial] = d.FleetDeviceID
		}
		return out
	}
	summary := func(id string) *store.IntuneSummary {
		m, err := e.st.IntuneSummaries(t.Context(), []string{devID, other, id})
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := m[id]; ok {
			return &v
		}
		return nil
	}

	// A device that reports the serial of SER-2 is matched without a sync.
	execSQL(t, "UPDATE devices SET serial = 'Ser-2', last_seen_at = now() - interval '1 hour' WHERE id = $1", other)
	if got := fleetOf(); got["SER-2"] != other || got["SER-1"] != devID {
		t.Errorf("live match: %v", got)
	}
	var one intune.Device
	if code := admin.do("GET", "/api/v1/devices/"+other+"/intune", nil, &one); code != 200 || one.AutopilotID != "a2" || one.FleetDeviceID != other {
		t.Errorf("live match by device: %d %+v", code, one)
	}

	// Two devices with one serial: the most recently seen wins, the other is
	// not in Intune (and has no summary in the device list).
	third := insertTestDevice(t, groupID, "PC-03")
	execSQL(t, "UPDATE devices SET serial = 'SER-2 ', last_seen_at = now() WHERE id = $1", third)
	if got := fleetOf(); got["SER-2"] != third {
		t.Errorf("newest wins: %v", got)
	}
	var ae apiErr
	var loser map[string]any
	if code := admin.do("GET", "/api/v1/devices/"+other+"/intune", nil, &loser); code != 200 || loser["inIntune"] != false {
		t.Errorf("loser: %d %+v", code, loser)
	}
	if summary(other) != nil || summary(third) == nil || summary(third).Autopilot != true || summary(third).Enrolled {
		t.Errorf("summaries: other %+v third %+v", summary(other), summary(third))
	}
	// Equal last_seen_at: the lowest id wins, the same in every query.
	execSQL(t, "UPDATE devices SET last_seen_at = '2026-12-01T00:00:00Z' WHERE id = ANY($1::uuid[])", []string{other, third})
	win := min(other, third)
	if got := fleetOf(); got["SER-2"] != win || (summary(other) != nil) != (win == other) || (summary(third) != nil) != (win == third) {
		t.Errorf("tie: winner %s, list %v", win, got)
	}

	// Placeholder serials never match, also not each other.
	execSQL(t, "UPDATE devices SET serial = 'To be filled by O.E.M.' WHERE id = ANY($1::uuid[])", []string{other, third})
	if got := fleetOf(); got["SER-2"] != "" {
		t.Errorf("placeholder matched: %v", got)
	}
	// A deleted device drops out at once.
	execSQL(t, "DELETE FROM devices WHERE id = $1", third)

	// Paging (order: device name, then key): optional limit/offset, total
	// counts before paging; without
	// limit every row comes back as before.
	var l listRes
	if code := admin.do("GET", "/api/v1/intune/devices?limit=1", nil, &l); code != 200 || len(l.Devices) != 1 || l.Total != 2 || l.Devices[0].Serial != "SER-2" {
		t.Errorf("page 1: %d %+v", code, l)
	}
	if code := admin.do("GET", "/api/v1/intune/devices?limit=1&offset=1", nil, &l); code != 200 || len(l.Devices) != 1 || l.Total != 2 || l.Devices[0].Serial != "SER-1" {
		t.Errorf("page 2: %d %+v", code, l)
	}
	if code := admin.do("GET", "/api/v1/intune/devices?limit=1&offset=5&filter=intune-only", nil, &l); code != 200 || len(l.Devices) != 0 || l.Total != 1 {
		t.Errorf("past the end: %d %+v", code, l)
	}
	if code := admin.do("GET", "/api/v1/intune/devices?filter=matched", nil, &l); code != 200 || len(l.Devices) != 1 || l.Total != 1 {
		t.Errorf("unpaged: %d %+v", code, l)
	}
	for _, bad := range []string{"limit=-1", "limit=x", "limit=1001", "offset=-2"} {
		if code := admin.do("GET", "/api/v1/intune/devices?"+bad, nil, &ae); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	execSQL(t, "UPDATE devices SET serial = '' WHERE id = $1", other)
}

// TestIntuneSerialKey checks that the database function that normalizes the
// serial numbers of FleetWarden devices agrees with intune.NormalSerial.
func TestIntuneSerialKey(t *testing.T) {
	e := newEnv(t)
	for _, in := range []string{"", " ", "abc", " 5cg123 ", "\t5Cg-1x\r\n", "\v\fX", "Default string", "DEFAULT STRING ",
		"to be filled by o.e.m.", "System Serial Number", "0", " 0 ", "00", "vvv", "é-ser", "PF-3ABC/xyz", "a\u00a0"} {
		var got string
		queryRow(t, "SELECT intune_serial_key($1)", []any{in}, &got)
		if want := intune.NormalSerial(in); got != want {
			t.Errorf("intune_serial_key(%q) = %q, NormalSerial %q", in, got, want)
		}
	}
	_ = e
}

// intuneScope checks the device-group scope on the Intune list and counts: a
// scoped user sees only rows matched to a device in scope; rows without a
// FleetWarden device only users with full scope. Rows at the start: SER-1
// (matched to devID in group groupID) and SER-2 (Autopilot only, unmatched).
func intuneScope(t *testing.T, e *env, admin *client, groupID int64, devID string) {
	t.Helper()
	var lab store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "IntuneLab"}, &lab)
	scoped := func(name string, groups ...int64) *client {
		if code := admin.do("POST", "/api/v1/users", createUserReq{Username: name, Role: "technician", Password: "blue-kettle-orbit-91",
			Scoped: true, ScopeGroups: groups}, nil); code != 201 {
			t.Fatalf("create scoped user: %d", code)
		}
		c := e.client()
		c.login(name, "blue-kettle-orbit-91")
		c.do("POST", "/api/v1/me/password", map[string]string{"current": "blue-kettle-orbit-91", "new": "green-lantern-pivot-37"}, nil)
		return c
	}
	type listRes struct {
		Devices []intune.Device `json:"devices"`
		Total   int             `json:"total"`
	}
	serials := func(c *client, query string) ([]string, int) {
		var l listRes
		if code := c.do("GET", "/api/v1/intune/devices"+query, nil, &l); code != 200 {
			t.Fatalf("list %s: %d", query, code)
		}
		out := []string{}
		for _, d := range l.Devices {
			out = append(out, d.Serial)
		}
		return out, l.Total
	}
	counts := func(c *client) [4]int {
		var v intuneSettingsView
		if code := c.do("GET", "/api/v1/intune/settings", nil, &v); code != 200 {
			t.Fatalf("settings: %d", code)
		}
		return [4]int{v.DeviceCount, v.MatchedCount, v.IntuneOnlyCount, v.AutopilotOnlyCount}
	}

	inGroup := scoped("intunescoped", groupID)
	inLab := scoped("intunelab", lab.ID)
	if got, total := serials(inGroup, ""); fmt.Sprint(got) != "[SER-1]" || total != 1 {
		t.Errorf("scoped list: %v %d", got, total)
	}
	if got, _ := serials(inGroup, "?filter=intune-only"); len(got) != 0 {
		t.Errorf("scoped intune-only: %v", got)
	}
	if got, total := serials(inGroup, "?limit=1&offset=3&q=ser"); len(got) != 0 || total != 1 {
		t.Errorf("scoped past the end: %v %d", got, total)
	}
	if got := counts(inGroup); got != [4]int{1, 1, 0, 0} {
		t.Errorf("scoped counts: %v", got)
	}
	if got, total := serials(inLab, ""); len(got) != 0 || total != 0 {
		t.Errorf("lab list: %v %d", got, total)
	}
	if got := counts(inLab); got != [4]int{0, 0, 0, 0} {
		t.Errorf("lab counts: %v", got)
	}
	if got := counts(admin); got != [4]int{2, 1, 1, 1} {
		t.Errorf("admin counts: %v", got)
	}
	// A scoped user cannot read the Intune row of a device out of scope.
	var ae apiErr
	if code := inLab.do("GET", "/api/v1/devices/"+devID+"/intune", nil, &ae); code != 404 || ae.Error != "not_found" {
		t.Errorf("device out of scope: %d %+v", code, ae)
	}

	// Once SER-2 is matched to a Lab device, the Lab user sees it.
	labDev := insertTestDevice(t, lab.ID, "LAB-01")
	execSQL(t, "UPDATE devices SET serial = 'SER-2' WHERE id = $1", labDev)
	if got, _ := serials(inLab, "?filter=autopilot-only"); fmt.Sprint(got) != "[SER-2]" {
		t.Errorf("lab autopilot-only: %v", got)
	}
	if got := counts(inLab); got != [4]int{1, 1, 0, 1} {
		t.Errorf("lab counts after match: %v", got)
	}
	if got, _ := serials(inGroup, ""); fmt.Sprint(got) != "[SER-1]" {
		t.Errorf("scoped list after lab match: %v", got)
	}
	// The match follows the winning device: a more recently seen device in
	// another group takes SER-2 out of the Lab user's list.
	newer := insertTestDevice(t, groupID, "PC-NEWER")
	execSQL(t, "UPDATE devices SET serial = 'SER-2', last_seen_at = now() + interval '1 hour' WHERE id = $1", newer)
	if got, _ := serials(inLab, ""); len(got) != 0 {
		t.Errorf("lab list after newer device: %v", got)
	}
	execSQL(t, "DELETE FROM devices WHERE id = ANY($1::uuid[])", []string{labDev, newer})
}
