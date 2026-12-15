package server

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/grouprules"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func TestMembershipFor(t *testing.T) {
	compile := func(r grouprules.Rules) *grouprules.Compiled {
		c, err := grouprules.Compile(r)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	win := grouprules.Rules{Conditions: []grouprules.Condition{{Field: "platform", Op: "eq", Value: "windows"}}}
	lin := grouprules.Rules{Conditions: []grouprules.Condition{{Field: "platform", Op: "eq", Value: "linux"}}}
	p1, p2 := int64(1), int64(2)
	groups := []compiledGroup{
		{DynamicGroup: store.DynamicGroup{ID: 10, RulePriority: 50, PatchPolicy: &p1}, rules: compile(win)},
		{DynamicGroup: store.DynamicGroup{ID: 11, RulePriority: 10, PatchPolicy: &p2}, rules: compile(win)},
		{DynamicGroup: store.DynamicGroup{ID: 12, RulePriority: 1, PatchPolicy: &p1}, rules: compile(lin)},
		{DynamicGroup: store.DynamicGroup{ID: 13, RulePriority: 0}, rules: compile(win)},
		{DynamicGroup: store.DynamicGroup{ID: 14}, rules: nil}, // broken rules: no members
	}
	m := membershipFor(groups, store.GroupFacts{ID: "a", Facts: grouprules.DeviceFacts{Platform: "windows"}})
	if !slices.Equal(m.Dynamic, []int64{10, 11, 13}) || m.PatchOverride == nil || *m.PatchOverride != 2 {
		t.Errorf("windows: %+v", m)
	}
	m = membershipFor(groups, store.GroupFacts{ID: "b", Facts: grouprules.DeviceFacts{Platform: "macos"}})
	if len(m.Dynamic) != 0 || m.PatchOverride != nil {
		t.Errorf("macos: %+v", m)
	}
}

func TestDynamicGroups(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	ctx := context.Background()
	var office store.DeviceGroup
	if code := admin.do("POST", "/api/v1/groups", groupReq{Name: "Office"}, &office); code != 201 || office.Dynamic {
		t.Fatalf("static group: %d %+v", code, office)
	}
	pc1 := insertTestDevice(t, office.ID, "pc-01")
	pc2 := insertTestDevice(t, office.ID, "=cmd|calc")
	srv := insertTestDevice(t, office.ID, "srv-01")
	execSQL(t, `UPDATE devices SET local_ips = '{10.1.2.15}', os_name = 'Windows 11 Pro', os_build = '22631.4460', model = 'Latitude 5440' WHERE id::text = $1`, pc1)
	execSQL(t, `UPDATE devices SET local_ips = '{10.1.2.16,fe80::1%eth0}', os_name = 'Windows 10 Pro', os_build = '19045.5011' WHERE id::text = $1`, pc2)
	execSQL(t, `UPDATE devices SET local_ips = '{10.9.0.4}', os_name = 'Windows Server 2022', kind = 'server', os_build = '20348.2849' WHERE id::text = $1`, srv)

	// Invalid rules are refused.
	bad := map[string]any{"name": "Bad", "rules": map[string]any{"match": "all", "conditions": []map[string]string{{"field": "subnet", "op": "in", "value": "10.1.2.0/33"}}}}
	var apiE apiErr
	if code := admin.do("POST", "/api/v1/groups", bad, &apiE); code != 400 || apiE.Error != "invalid_rules" || apiE.Detail == "" {
		t.Errorf("bad rules: %d %+v", code, apiE)
	}
	rules := map[string]any{"match": "all", "conditions": []map[string]string{
		{"field": "subnet", "op": "in", "value": "10.1.2.0/24"}, {"field": "osBuild", "op": "versionGte", "value": "22000"}}}

	// Preview.
	var pv rulesPreview
	if code := admin.do("POST", "/api/v1/groups/rules/preview", map[string]any{"rules": rules}, &pv); code != 200 || pv.Count != 1 || pv.Sample[0].Hostname != "pc-01" || pv.Sample[0].IP != "10.1.2.15" {
		t.Errorf("preview: %d %+v", code, pv)
	}

	var dyn store.DeviceGroup
	if code := admin.do("POST", "/api/v1/groups", map[string]any{"name": "Win11 office", "rules": rules, "rulePriority": 5, "updateRing": 2}, &dyn); code != 201 ||
		!dyn.Dynamic || dyn.Rules == nil || dyn.RulePriority != 5 || dyn.UpdateRing != 0 {
		t.Fatalf("dynamic group: %d %+v", code, dyn)
	}
	changes, err := e.srv.recomputeMemberships(ctx, nil)
	if err != nil || len(changes) != 1 || changes[0].DeviceID != pc1 {
		t.Fatalf("recompute: %+v %v", changes, err)
	}
	if again, err := e.srv.recomputeMemberships(ctx, nil); err != nil || len(again) != 0 {
		t.Errorf("second recompute changed: %+v %v", again, err)
	}
	if audit, _ := e.st.ListAudit(ctx, store.AuditQuery{Search: "group.membership"}); len(audit) != 1 || audit[0].Actor != "system" {
		t.Errorf("membership audit: %+v", audit)
	}

	var list deviceList
	if code := admin.do("GET", "/api/v1/devices?group="+strconv.FormatInt(dyn.ID, 10), nil, &list); code != 200 || list.Total != 1 {
		t.Fatalf("list by dynamic group: %d %+v", code, list)
	}
	d := list.Items[0]
	if !slices.Contains(d.GroupIDs, office.ID) || !slices.Contains(d.GroupIDs, dyn.ID) || len(d.DynamicGroups) != 1 || d.DynamicGroups[0].Name != "Win11 office" || d.IP != "10.1.2.15" {
		t.Errorf("device: %+v %+v %q", d.GroupIDs, d.DynamicGroups, d.IP)
	}
	var groups []store.DeviceGroup
	admin.do("GET", "/api/v1/groups", nil, &groups)
	for _, g := range groups {
		if (g.ID == dyn.ID && g.DeviceCount != 1) || (g.ID == office.ID && g.DeviceCount != 3) {
			t.Errorf("count %s: %d", g.Name, g.DeviceCount)
		}
	}

	// A dynamic group is never a static group or an enrollment target.
	if code := admin.do("POST", "/api/v1/devices/move", moveReq{IDs: []string{pc2}, GroupID: dyn.ID}, &apiE); code != 400 || apiE.Error != "group_is_dynamic" {
		t.Errorf("move into dynamic: %d %+v", code, apiE)
	}
	if code := admin.do("POST", "/api/v1/enrollment-tokens", createTokenReq{GroupID: dyn.ID}, &apiE); code != 400 || apiE.Error != "group_is_dynamic" {
		t.Errorf("token for dynamic: %d %+v", code, apiE)
	}
	// A static group with devices cannot get rules.
	if code := admin.do("PUT", "/api/v1/groups/"+strconv.FormatInt(office.ID, 10), map[string]any{"name": "Office", "rules": rules}, &apiE); code != 409 || apiE.Error != "group_not_empty" {
		t.Errorf("static to dynamic: %d %+v", code, apiE)
	}

	// Filters and sorting.
	for q, want := range map[string]int{
		"subnet=10.1.2.0/24": 2, "subnet=10.9.0.4": 1, "kind=server": 1, "osName=windows%2011%20pro": 1, "osBuild=190": 1,
		"model=LATITUDE%205440": 1, "domainJoined=false": 3, "sort=ip&dir=desc": 3, "sort=osBuild": 3, "sort=status": 3, "sort=patchMissing&dir=desc": 3,
	} {
		var l deviceList
		if code := admin.do("GET", "/api/v1/devices?"+q, nil, &l); code != 200 || l.Total != want {
			t.Errorf("%s: %d total %d, want %d", q, code, l.Total, want)
		}
	}
	var l deviceList
	admin.do("GET", "/api/v1/devices?sort=osBuild&dir=desc", nil, &l)
	if len(l.Items) != 3 || l.Items[0].Hostname != "pc-01" || l.Items[2].Hostname != "=cmd|calc" {
		t.Errorf("sort by build: %+v", l.Items)
	}
	for q, code := range map[string]int{"subnet=nope": 400, "sort=password": 400, "dir=sideways": 400, "kind=toaster": 400, "domainJoined=maybe": 400} {
		if got := admin.do("GET", "/api/v1/devices?"+q, nil, &apiE); got != code {
			t.Errorf("%s: %d", q, got)
		}
	}
	if admin.do("GET", "/api/v1/devices?subnet=nope", nil, &apiE); apiE.Error != "invalid_subnet" {
		t.Errorf("subnet error: %+v", apiE)
	}

	// Facets.
	var f store.DeviceFacets
	if code := admin.do("GET", "/api/v1/devices/facets", nil, &f); code != 200 || len(f.Subnets) != 2 || f.Subnets[0].Value != "10.1.2.0/24" || f.Subnets[0].Count != 2 ||
		len(f.OSNames) != 3 || len(f.OSBuilds) != 3 || len(f.Kinds) != 2 {
		t.Errorf("facets: %d %+v", code, f)
	}

	// CSV export is safe for spreadsheets.
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/v1/devices/export.csv?sort=hostname&ids="+pc1+","+pc2, nil)
	req.Header.Set("X-Requested-With", "fleetwarden")
	res, err := admin.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	recs, err := csv.NewReader(strings.NewReader(string(raw))).ReadAll()
	if res.StatusCode != 200 || err != nil || len(recs) != 3 || recs[1][0] != "'=cmd|calc" || recs[2][0] != "pc-01" || recs[2][8] != "Win11 office" {
		t.Errorf("export: %d %v %q", res.StatusCode, err, recs)
	}
	// A selection goes in the body (POST): ids plus the list filters; unknown
	// filter keys are ignored, invalid ones refused like on GET.
	exportPost := func(body any) (int, [][]string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", e.ts.URL+"/api/v1/devices/export.csv", bytes.NewReader(raw))
		req.Header.Set("X-Requested-With", "fleetwarden")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		recs, _ := csv.NewReader(bytes.NewReader(out)).ReadAll()
		return res.StatusCode, recs
	}
	if code, recs := exportPost(map[string]any{"ids": []string{pc1, pc2, srv}, "filters": map[string]string{"sort": "hostname", "dir": "desc", "kind": "workstation", "bogus": "x"}}); code != 200 ||
		len(recs) != 3 || recs[1][0] != "pc-01" || recs[2][0] != "'=cmd|calc" {
		t.Errorf("export POST: %d %q", code, recs)
	}
	if code, _ := exportPost(map[string]any{"ids": []string{pc1}, "filters": map[string]string{"sort": "nope"}}); code != 400 {
		t.Errorf("export POST bad sort: %d", code)
	}
	if code, _ := exportPost(map[string]any{"ids": make([]string, maxBulkIDs+1)}); code != 400 {
		t.Errorf("export POST too many ids: %d", code)
	}
	var exported int
	queryRow(t, "SELECT count(*)::int FROM audit_log WHERE action = 'device.export' AND details->>'selected' = '3'", nil, &exported)
	if exported != 1 {
		t.Errorf("export POST audit entries: %d", exported)
	}

	// Bulk actions.
	var br bulkResult
	if code := admin.do("POST", "/api/v1/devices/bulk", map[string]any{"ids": []string{pc1, pc2, "00000000-0000-0000-0000-000000000000"}, "action": "inventory"}, &br); code != 200 ||
		br.Offline != 2 || br.Skipped != 1 {
		t.Errorf("bulk inventory: %d %+v", code, br)
	}
	if code := admin.do("POST", "/api/v1/devices/bulk", map[string]any{"ids": []string{pc1}, "action": "explode"}, nil); code != 400 {
		t.Errorf("bulk unknown action: %d", code)
	}
	var lab store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Lab"}, &lab)
	if code := admin.do("POST", "/api/v1/devices/bulk", map[string]any{"ids": []string{pc1}, "action": "move", "groupId": lab.ID}, &br); code != 200 || br.Done != 1 {
		t.Errorf("bulk move: %d %+v", code, br)
	}
	moved, _ := e.st.DeviceByID(ctx, pc1)
	if moved.GroupID != lab.ID || !slices.Contains(moved.GroupIDs, lab.ID) || slices.Contains(moved.GroupIDs, office.ID) || !slices.Contains(moved.GroupIDs, dyn.ID) {
		t.Errorf("after move: %d %v", moved.GroupID, moved.GroupIDs)
	}

	// Assign a configuration profile to the groups of the selected devices.
	var prof store.ConfigProfile
	if code := admin.do("POST", "/api/v1/config-profiles", map[string]any{"name": "Baseline"}, &prof); code != 201 {
		t.Fatalf("profile: %d", code)
	}
	var ar assignPolicyResult
	if code := admin.do("POST", "/api/v1/devices/assign-policy", map[string]any{"ids": []string{pc2}, "kind": "configProfile", "policyId": prof.ID, "dryRun": true}, &ar); code != 200 ||
		ar.Applied || len(ar.Groups) != 1 || ar.Groups[0].ID != office.ID || ar.Devices != 2 || ar.ExtraDevices != 1 {
		t.Errorf("assign dry run: %d %+v", code, ar)
	}
	if code := admin.do("POST", "/api/v1/devices/assign-policy", map[string]any{"ids": []string{pc2}, "kind": "configProfile", "policyId": prof.ID, "groupId": dyn.ID}, &ar); code != 200 ||
		!ar.Applied || ar.Devices != 1 || ar.ExtraDevices != 1 {
		t.Errorf("assign to dynamic group: %d %+v", code, ar)
	}
	if code := admin.do("POST", "/api/v1/devices/assign-policy", map[string]any{"ids": []string{pc2}, "kind": "nope", "policyId": prof.ID}, nil); code != 400 {
		t.Errorf("assign bad kind: %d", code)
	}
	got, _ := e.st.ConfigProfileByID(ctx, prof.ID, store.Scope{All: true})
	if !slices.Equal(got.GroupIDs, []int64{dyn.ID}) {
		t.Errorf("profile groups: %v", got.GroupIDs)
	}

	// Deleting a dynamic group with members cleans up after it.
	if code := admin.do("DELETE", "/api/v1/groups/"+strconv.FormatInt(dyn.ID, 10), nil, nil); code != 204 {
		t.Fatalf("delete dynamic: %d", code)
	}
	got, _ = e.st.ConfigProfileByID(ctx, prof.ID, store.Scope{All: true})
	after, _ := e.st.DeviceByID(ctx, pc1)
	if len(got.GroupIDs) != 0 || !slices.Equal(after.GroupIDs, []int64{lab.ID}) || len(after.DynamicGroups) != 0 {
		t.Errorf("after delete: profile %v device %v", got.GroupIDs, after.GroupIDs)
	}

	// Saving a dynamic group recomputes in the background.
	var servers store.DeviceGroup
	if code := admin.do("POST", "/api/v1/groups", map[string]any{"name": "Servers", "rules": map[string]any{"match": "any",
		"conditions": []map[string]string{{"field": "kind", "op": "eq", "value": "server"}}}}, &servers); code != 201 {
		t.Fatalf("servers group: %d", code)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		d, _ := e.st.DeviceByID(ctx, srv)
		if slices.Contains(d.GroupIDs, servers.ID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background recompute did not run: %v", d.GroupIDs)
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Updating without rules keeps them; dynamic=false makes the group static.
	path := "/api/v1/groups/" + strconv.FormatInt(servers.ID, 10)
	var upd store.DeviceGroup
	if code := admin.do("PUT", path, map[string]any{"name": "Server park"}, &upd); code != 200 || !upd.Dynamic || upd.Rules == nil {
		t.Errorf("update keeps rules: %d %+v", code, upd)
	}
	if code := admin.do("PUT", path, map[string]any{"name": "Server park", "dynamic": true, "rules": nil}, &upd); code != 200 || !upd.Dynamic {
		t.Errorf("dynamic true without rules keeps rules: %d %+v", code, upd)
	}
	if code := admin.do("PUT", path, map[string]any{"name": "Server park", "dynamic": false}, &upd); code != 200 || upd.Dynamic || upd.Rules != nil {
		t.Errorf("make static: %d %+v", code, upd)
	}
	if code := admin.do("POST", "/api/v1/groups", map[string]any{"name": "Empty", "dynamic": true}, &apiE); code != 400 || apiE.Error != "invalid_rules" {
		t.Errorf("dynamic without rules: %d %+v", code, apiE)
	}
}
