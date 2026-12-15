package server

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func TestGroupsOverlap(t *testing.T) {
	if !groupsOverlap([]int64{3, 7}, deviceGroups(1, []int64{1, 7})) {
		t.Error("dynamic member not reached")
	}
	if groupsOverlap([]int64{3}, deviceGroups(1, []int64{1, 7})) {
		t.Error("non-member reached")
	}
	if !groupsOverlap([]int64{1}, deviceGroups(1, nil)) {
		t.Error("static group missing from group_ids must still count")
	}
	if w := (wuSettings{OfflineGroups: []int64{7}}); w.offlineMode(deviceGroups(1, []int64{1, 7})) != "always" {
		t.Error("offline scan group not reached through a dynamic group")
	}
	profiles := []store.BrowserProfile{{ID: 1, Name: "p", Browser: "chrome", Enabled: true, GroupIDs: []int64{7}}}
	if len(browserProfileItems(profiles, []int64{1, 7}, "windows")) != 1 || len(browserProfileItems(profiles, []int64{1}, "windows")) != 0 {
		t.Error("browser profile targeting")
	}
}

// A device whose static group is Office and that is also a member of the
// (dynamic) group Laptops gets what targets Laptops.
func TestDynamicGroupTargeting(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	ctx := context.Background()
	var office, laptops store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Office", UpdateRing: 1}, &office)
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Laptops", UpdateRing: 1}, &laptops)
	pool, err := pgxpool.New(ctx, os.Getenv("FW_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	member := seedDevice(t, e.st, office.ID, "LNX-DYN1", "linux", nil, nil, nil)
	other := seedDevice(t, e.st, office.ID, "LNX-STATIC", "linux", nil, nil, nil)
	// Memberships are kept by another part of the server; set them directly here.
	if _, err := pool.Exec(ctx, "UPDATE devices SET group_ids = $2 WHERE id::text = $1", member, []int64{office.ID, laptops.ID}); err != nil {
		t.Fatal(err)
	}

	// Configuration profile targeted at the dynamic group.
	var prof store.ConfigProfile
	if code := admin.do("POST", "/api/v1/config-profiles", map[string]any{"name": "Laptop baseline", "groupIds": []int64{laptops.ID}}, &prof); code != 201 {
		t.Fatalf("profile: %d", code)
	}
	var cfg store.Configuration
	if code := admin.do("POST", "/api/v1/configurations", map[string]any{"name": "Laptop script", "type": "script", "platform": "linux",
		"profileIds": []int64{prof.ID}, "settings": map[string]any{"shell": "sh", "content": "true", "runAs": "system", "trigger": "once"}}, &cfg); code != 201 {
		t.Fatalf("configuration: %d", code)
	}
	var v configView
	if code := admin.do("GET", fmt.Sprintf("/api/v1/configurations/%d", cfg.ID), nil, &v); code != 200 || len(v.Devices) != 1 || v.Devices[0].DeviceID != member {
		t.Errorf("configuration devices: %d %+v", code, v.Devices)
	}
	configs, err := e.st.EnabledConfigurations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	targets, err := e.st.ConfigTargets(ctx, []string{member, other})
	if err != nil || len(targets) != 2 {
		t.Fatalf("targets: %v %+v", err, targets)
	}
	for _, tg := range targets {
		p := configPolicyFor(configs, deviceGroups(tg.GroupID, tg.GroupIDs), tg.Platform, tg.Kind)
		if want := tg.DeviceID == member; (len(p.Items) == 1) != want {
			t.Errorf("policy of %s: %+v", tg.DeviceID, p.Items)
		}
	}

	// Software deployment targeted at the dynamic group.
	dep := store.NewDeployment{Deployment: store.Deployment{Name: "Remove foo", Action: "uninstall", Platform: "linux", UninstallName: "foo",
		GroupIDs: []int64{laptops.ID}, Ongoing: true, StartAt: time.Now(), ExpireDays: 7, RequestedBy: "test"}}
	id, jobs, err := e.st.CreateDeployment(ctx, dep)
	if err != nil || jobs != 1 {
		t.Fatalf("deployment: %v jobs=%d", err, jobs)
	}
	// The other device joins Laptops later; the ongoing deployment picks it up.
	if _, err := pool.Exec(ctx, "UPDATE devices SET group_ids = $2 WHERE id::text = $1", other, []int64{office.ID, laptops.ID}); err != nil {
		t.Fatal(err)
	}
	if n, err := e.st.ExpandDeployments(ctx); err != nil || n != 1 {
		t.Errorf("expand: %v %d", err, n)
	}
	if d, err := e.st.DeploymentByID(ctx, id, store.Scope{All: true}); err != nil || d.Counts.Total != 2 {
		t.Errorf("deployment jobs: %v %+v", err, d.Counts)
	}

	// A scoped user who targets the dynamic group only reaches devices whose
	// static group is in their scope, also when the deployment grows later.
	var lab store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Lab", UpdateRing: 1}, &lab)
	outside := seedDevice(t, e.st, lab.ID, "LNX-LAB", "linux", nil, nil, nil)
	if _, err := pool.Exec(ctx, "UPDATE devices SET group_ids = $2 WHERE id::text = $1", outside, []int64{lab.ID, laptops.ID}); err != nil {
		t.Fatal(err)
	}
	e.newUserClient(admin, "officetech", "technician")
	if _, err := pool.Exec(ctx, `UPDATE users SET scoped = true WHERE username = 'officetech';
		INSERT INTO user_group_scopes (user_id, group_id) SELECT id, `+fmt.Sprint(office.ID)+` FROM users WHERE username = 'officetech'`); err != nil {
		t.Fatal(err)
	}
	scoped := dep
	scoped.Name, scoped.RequestedBy = "Scoped removal", "officetech"
	sid, jobs, err := e.st.CreateDeployment(ctx, scoped)
	if err != nil || jobs != 2 {
		t.Errorf("scoped deployment: %v jobs=%d (want the 2 Office members only)", err, jobs)
	}
	if n, err := e.st.ExpandDeployments(ctx); err != nil || n != 1 {
		t.Errorf("expand after Lab member: %v %d (want only the unscoped deployment to grow)", err, n)
	}
	if d, err := e.st.DeploymentByID(ctx, sid, store.Scope{All: true}); err != nil || d.Counts.Total != 2 {
		t.Errorf("scoped deployment jobs: %v %+v", err, d.Counts)
	}

	// The patch policy of a dynamic group overrides the static group's one.
	pol, err := e.st.CreatePatchPolicy(ctx, defaultPatchPolicyNamed("Laptop patching"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE devices SET patch_policy_override = $2 WHERE id::text = $1", member, pol.ID); err != nil {
		t.Fatal(err)
	}
	if pid, err := e.st.DevicePatchPolicyID(ctx, member); err != nil || pid == nil || *pid != pol.ID {
		t.Errorf("effective policy: %v %v", err, pid)
	}
	if pid, err := e.st.DevicePatchPolicyID(ctx, other); err != nil || pid != nil {
		t.Errorf("effective policy without override: %v %v", err, pid)
	}
	devs, err := e.st.PatchDevices(ctx, []string{member})
	if err != nil || len(devs) != 1 || devs[0].PolicyID == nil || *devs[0].PolicyID != pol.ID {
		t.Errorf("scheduler policy: %v %+v", err, devs)
	}
}

func defaultPatchPolicyNamed(name string) store.PatchPolicy {
	p := defaultPatchPolicy()
	p.Name = name
	return p
}

// A dynamic group can hold devices of every static group, so it never counts
// as part of a user's scope: a scoped technician whose scope list holds one
// (picked by an administrator, or a static group that later became dynamic)
// must not reach devices outside their static groups through it, for example
// by adding it to a software set an administrator created.
func TestScopeIgnoresDynamicGroups(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	ctx := context.Background()
	var office, lab, dyn store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Office"}, &office)
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Lab"}, &lab)
	rules := map[string]any{"match": "all", "conditions": []map[string]string{{"field": "platform", "op": "eq", "value": "windows"}}}
	if code := admin.do("POST", "/api/v1/groups", map[string]any{"name": "All Windows", "rules": rules}, &dyn); code != 201 || !dyn.Dynamic {
		t.Fatalf("dynamic group: %d", code)
	}
	in := insertTestDevice(t, office.ID, "PC-OFFICE")
	out := insertTestDevice(t, lab.ID, "PC-LAB")
	execSQL(t, "UPDATE devices SET group_ids = ARRAY[group_id, $1::bigint]", dyn.ID)

	var pkg store.SoftwarePackage
	if code := admin.do("POST", "/api/v1/software/packages", map[string]any{"name": "Tool", "source": "url", "downloadUrl": "https://vendor.example/tool.msi",
		"installerKind": "msi", "detectName": "Tool"}, &pkg); code != 201 {
		t.Fatalf("package: %d", code)
	}
	var set setView
	if code := admin.do("POST", "/api/v1/software/sets", map[string]any{"name": "Office tools", "packageIds": []int64{pkg.ID}, "groupIds": []int64{office.ID}}, &set); code != 201 {
		t.Fatalf("set: %d", code)
	}

	tech := e.newUserClient(admin, "dyntech", "technician")
	u, err := e.st.UserByUsername(ctx, "dyntech")
	if err != nil {
		t.Fatal(err)
	}
	// Through the store (users page, role mappings) and as a leftover row.
	if err := e.st.SetUserScope(ctx, u.ID, true, []int64{office.ID, dyn.ID}); err != nil {
		t.Fatal(err)
	}
	execSQL(t, "INSERT INTO user_group_scopes (user_id, group_id) VALUES ($1, $2) ON CONFLICT DO NOTHING", u.ID, dyn.ID)
	if u, _ = e.st.UserByID(ctx, u.ID); store.UserScope(u).Allows(dyn.ID) || !store.UserScope(u).Allows(office.ID) {
		t.Errorf("scope of the technician: %+v", u.ScopeGroups)
	}

	code := tech.do("PUT", fmt.Sprintf("/api/v1/software/sets/%d", set.ID), map[string]any{"name": "Office tools", "packageIds": []int64{pkg.ID},
		"groupIds": []int64{office.ID, dyn.ID}}, nil)
	if code != 403 {
		t.Errorf("technician adds the dynamic group to the set: %d", code)
	}
	code = tech.do("POST", "/api/v1/devices/assign-policy", map[string]any{"ids": []string{in}, "kind": "softwareSet", "policyId": set.ID, "groupId": dyn.ID}, nil)
	if code != 400 {
		t.Errorf("technician assigns the set to the dynamic group: %d", code)
	}
	var jobs int
	queryRow(t, "SELECT count(*) FROM software_jobs WHERE device_id::text = $1", []any{out}, &jobs)
	if jobs != 0 {
		t.Errorf("device outside the technician's scope got %d jobs", jobs)
	}
}
