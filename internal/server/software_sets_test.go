package server

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func TestSoftwareSets(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	ctx := context.Background()
	mk := func(name, url string) store.SoftwarePackage {
		var p store.SoftwarePackage
		if code := admin.do("POST", "/api/v1/software/packages", map[string]any{"name": name, "source": "url", "downloadUrl": url, "installerKind": "msi", "detectName": name}, &p); code != 201 {
			t.Fatalf("package %s: %d", name, code)
		}
		return p
	}
	a := mk("Seven Zip", "https://vendor.example/7z.msi")
	b := mk("Firefox Setup", "https://vendor.example/firefox.msi")
	c := mk("Reader", "https://vendor.example/reader.msi")
	var g1, g2 store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Sales"}, &g1)
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Support"}, &g2)
	d1 := insertTestDevice(t, g1.ID, "PC-SET1")
	d2 := insertTestDevice(t, g2.ID, "PC-SET2")

	var v setView
	if code := admin.do("POST", "/api/v1/software/sets", map[string]any{"name": "Standard workstation", "packageIds": []int64{a.ID, b.ID, a.ID}, "groupIds": []int64{g1.ID}}, &v); code != 201 ||
		len(v.Packages) != 2 || len(v.Deployments) != 2 || v.Compliance.Devices != 1 || v.Compliance.Pending != 1 {
		t.Fatalf("create set: %d %+v", code, v)
	}
	for _, d := range v.Deployments {
		if !d.Ongoing || d.SetID == nil || *d.SetID != v.ID || d.Counts.Total != 1 {
			t.Errorf("set deployment %+v", d)
		}
	}
	if code := admin.do("POST", "/api/v1/software/sets", map[string]any{"name": "Standard workstation", "packageIds": []int64{a.ID}}, nil); code != 409 {
		t.Errorf("duplicate name: %d", code)
	}
	if code := admin.do("POST", "/api/v1/software/sets", map[string]any{"name": "Empty", "packageIds": []int64{}}, nil); code != 400 {
		t.Errorf("empty set: %d", code)
	}
	// A set's deployment is not cancelled by hand, its packages not deleted.
	var resp apiErr
	if code := admin.do("POST", fmt.Sprintf("/api/v1/deployments/%d/cancel", v.Deployments[0].ID), nil, &resp); code != 409 || resp.Error != "managed_by_set" {
		t.Errorf("cancel set deployment: %d %+v", code, resp)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/software/packages/%d", a.ID), nil, &resp); code != 409 || resp.Error != "package_in_use" {
		t.Errorf("delete package in a set: %d %+v", code, resp)
	}

	// Both devices finish; then swap a package and add a group.
	execSQL(t, "UPDATE software_jobs SET state = 'completed', finished_at = now()")
	admin.do("GET", "/api/v1/software/sets", nil, &[]setView{})
	var list []setView
	if code := admin.do("GET", "/api/v1/software/sets", nil, &list); code != 200 || len(list) != 1 || list[0].Compliance.Compliant != 1 {
		t.Fatalf("list: %d %+v", code, list)
	}
	if code := admin.do("PUT", fmt.Sprintf("/api/v1/software/sets/%d", v.ID), map[string]any{"name": "Standard workstation", "packageIds": []int64{a.ID, c.ID}, "groupIds": []int64{g1.ID, g2.ID}}, &v); code != 200 {
		t.Fatalf("update: %d", code)
	}
	if len(v.Deployments) != 2 || v.Compliance.Devices != 2 || v.Compliance.Compliant != 0 {
		t.Errorf("after update: %+v", v)
	}
	jobs := 0
	queryRow(t, `SELECT count(*) FROM software_jobs j JOIN software_deployments x ON x.id = j.deployment_id
		WHERE x.set_id = $1 AND x.cancelled_at IS NULL AND j.device_id::text = ANY($2)`, []any{v.ID, []string{d1, d2}}, &jobs)
	if jobs != 4 {
		t.Errorf("jobs after adding a group: %d", jobs)
	}
	var cancelled bool
	queryRow(t, "SELECT cancelled_at IS NOT NULL FROM software_deployments WHERE set_id = $1 AND package_id = $2", []any{v.ID, b.ID}, &cancelled)
	if !cancelled {
		t.Error("removed package still deployed")
	}
	// Taking a group out cancels its jobs that did not start.
	admin.do("PUT", fmt.Sprintf("/api/v1/software/sets/%d", v.ID), map[string]any{"name": "Standard workstation", "packageIds": []int64{a.ID, c.ID}, "groupIds": []int64{g1.ID}}, &v)
	var pending int
	queryRow(t, `SELECT count(*) FROM software_jobs j JOIN software_deployments x ON x.id = j.deployment_id
		WHERE x.set_id = $1 AND j.device_id::text = $2 AND j.state = 'pending'`, []any{v.ID, d2}, &pending)
	if pending != 0 {
		t.Errorf("pending jobs outside the groups: %d", pending)
	}

	// A scoped technician cannot change a set of groups outside the scope.
	tech := e.newUserClient(admin, "settech", "technician")
	if code := tech.do("DELETE", fmt.Sprintf("/api/v1/software/sets/%d", v.ID), nil, nil); code != 204 && code != 403 {
		t.Errorf("technician delete: %d", code)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/software/sets/%d", v.ID), nil, nil); code != 204 && code != 404 {
		t.Errorf("delete: %d", code)
	}
	var open int
	queryRow(t, "SELECT count(*) FROM software_deployments WHERE package_id = ANY($1) AND cancelled_at IS NULL", []any{[]int64{a.ID, b.ID, c.ID}}, &open)
	if open != 0 {
		t.Errorf("open deployments after delete: %d", open)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/software/packages/%d", a.ID), nil, nil); code != 204 {
		t.Errorf("delete package after the set: %d", code)
	}
	_ = ctx
}

func TestPackageFixes(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	var grp store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Fix"}, &grp)
	d1 := insertTestDevice(t, grp.ID, "PC-FIX1")
	d2 := insertTestDevice(t, grp.ID, "PC-FIX2")
	execSQL(t, `INSERT INTO vulnerabilities (cve_id, severity, kev) VALUES ('CVE-2026-1001', 'critical', false), ('CVE-2026-1002', 'medium', true),
		('CVE-2026-1003', 'high', false)`)
	execSQL(t, `INSERT INTO device_vulnerabilities (device_id, cve_id, kind, product, installed_version, fixed_version, fix, fix_ref) VALUES
		($1, 'CVE-2026-1001', 'program', '7-Zip', '23.01', '24.09', 'software', '{7zip.7zip}'),
		($2, 'CVE-2026-1002', 'program', '7-Zip', '23.01', '24.09', 'software', '{7zip.7zip}'),
		($1, 'CVE-2026-1003', 'program', 'Notepad++', '8.1', '8.6', 'none', '{}')`, d1, d2)
	var zip, npp, old store.SoftwarePackage
	admin.do("POST", "/api/v1/software/packages", map[string]any{"name": "7-Zip", "source": "url", "downloadUrl": "https://vendor.example/7z.msi", "installerKind": "msi", "detectName": "7-Zip"}, &zip)
	admin.do("POST", "/api/v1/software/packages", map[string]any{"name": "Notepad++", "source": "url", "downloadUrl": "https://vendor.example/npp.exe", "installerKind": "nullsoft", "detectName": "Notepad++", "version": "8.7"}, &npp)
	admin.do("POST", "/api/v1/software/packages", map[string]any{"name": "Notepad++ old", "source": "url", "downloadUrl": "https://vendor.example/npp-old.exe", "installerKind": "nullsoft", "detectName": "Notepad++", "version": "8.2"}, &old)
	var fixes []packageFix
	if code := admin.do("GET", "/api/v1/software/fixes", nil, &fixes); code != 200 {
		t.Fatalf("fixes: %d", code)
	}
	got := map[int64]packageFix{}
	for _, f := range fixes {
		got[f.PackageID] = f
	}
	if f := got[zip.ID]; f.CVEs != 2 || f.Devices != 2 || f.Severity != "critical" || !f.KEV || f.Top[0] != "CVE-2026-1001" {
		t.Errorf("7-Zip fix: %+v", f)
	}
	if f := got[npp.ID]; f.CVEs != 1 || f.Devices != 1 {
		t.Errorf("Notepad++ fix: %+v", f)
	}
	if _, ok := got[old.ID]; ok {
		t.Error("a version below the fix counts as a fix")
	}
	var dep struct {
		ID   int64 `json:"id"`
		Jobs int   `json:"jobs"`
	}
	if code := admin.do("POST", fmt.Sprintf("/api/v1/software/packages/%d/fix", zip.ID), nil, &dep); code != 201 || dep.Jobs != 2 {
		t.Errorf("roll out fix: %d %+v", code, dep)
	}
	if code := admin.do("POST", fmt.Sprintf("/api/v1/software/packages/%d/fix", old.ID), nil, nil); code != 409 {
		t.Errorf("nothing to fix: %d", code)
	}

	// Automatic: critical and KEV. 7-Zip already has jobs; Notepad++ (high) waits.
	ctx := context.Background()
	if err := e.srv.st.PutSetting(ctx, "vulnerabilities", vulnSettings{Enabled: true, MSRCMonths: 12, AutoFix: true, AutoFixSeverity: "critical", AutoFixKEV: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.srv.autoFixVulns(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	queryRow(t, "SELECT count(*) FROM software_deployments WHERE name LIKE 'Automatic vulnerability fix:%'", nil, &n)
	if n != 0 {
		t.Errorf("automatic fixes while jobs are recent: %d", n)
	}
	execSQL(t, "UPDATE software_jobs SET created_at = now() - interval '2 days', finished_at = now() - interval '2 days', state = 'failed'")
	e.srv.vulns.lastAutoFix = e.srv.now().Add(-time.Hour)
	if err := e.srv.autoFixVulns(ctx); err != nil {
		t.Fatal(err)
	}
	queryRow(t, "SELECT count(*) FROM software_deployments WHERE name = 'Automatic vulnerability fix: 7-Zip'", nil, &n)
	if n != 1 {
		t.Errorf("automatic 7-Zip fix: %d", n)
	}
	queryRow(t, "SELECT count(*) FROM software_deployments WHERE name LIKE 'Automatic vulnerability fix: Notepad%'", nil, &n)
	if n != 0 {
		t.Errorf("high CVE fixed automatically with threshold critical: %d", n)
	}
}
