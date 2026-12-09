package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/m365"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func TestM365Packages(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	ctx := context.Background()
	newest := e.srv.now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	older := e.srv.now().Add(-10 * 24 * time.Hour).UTC().Format(time.RFC3339)
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `[{"channelId":"MonthlyEnterprise","officeVersions":[
			{"legacyVersion":"16.0.20625.20204","releaseVersion":"2611","availabilityDate":%q},
			{"legacyVersion":"16.0.20412.20100","releaseVersion":"2610","availabilityDate":%q}]}]`, newest, older)
	}))
	defer feed.Close()
	defer func(u string) { m365ReleasesURL = u }(m365ReleasesURL)
	m365ReleasesURL = feed.URL

	// Office updates itself from the CDN.
	var p store.SoftwarePackage
	code := admin.do("POST", "/api/v1/software/packages", map[string]any{"name": "Office", "source": "m365",
		"office":      map[string]any{"products": []string{"O365ProPlusRetail", "VisioProRetail"}, "languages": []string{"nl-nl"}, "excludeApps": []string{"Groove"}},
		"installArgs": "/evil", "downloadUrl": "https://x.example/a"}, &p)
	if code != 201 || p.InstallerKind != agentproto.KindODT || p.Platform != "windows" || p.InstallArgs != "" || p.DownloadURL != "" ||
		p.Office == nil || p.Office.Channel != "MonthlyEnterprise" || p.DetectName != "Microsoft 365 Apps" || p.TimeoutMinutes != 120 {
		t.Fatalf("m365 package: %d %+v", code, p)
	}
	job, err := e.srv.buildSoftwareJob(ctx, store.DueJob{JobID: 1, Arch: "amd64", Deployment: store.Deployment{Action: agentproto.ActionInstall}, Package: &p})
	if err != nil {
		t.Fatal(err)
	}
	in := job.Installer
	if in.Kind != agentproto.KindODT || in.URL != agentproto.ODTURL || !in.AnyHash || !strings.Contains(in.Config, `<Product ID="VisioProRetail">`) ||
		!strings.Contains(in.Config, `<Updates Enabled="TRUE" Channel="MonthlyEnterprise">`) || job.Detect == nil || len(job.Detect.Rules) != 2 {
		t.Errorf("job: %+v", in)
	}

	bad := []map[string]any{
		{"name": "b1", "source": "m365"},
		{"name": "b2", "source": "m365", "office": map[string]any{"products": []string{"O365ProPlusRetail"}, "channel": "Broad"}},
		{"name": "b3", "source": "m365", "office": map[string]any{"products": []string{"O365ProPlusRetail"}, "languages": []string{"nl\"><x"}}},
		{"name": "b4", "source": "url", "downloadUrl": "https://x.example/setup.exe", "installerKind": "odt"},
	}
	for i, b := range bad {
		if code := admin.do("POST", "/api/v1/software/packages", b, nil); code != 400 {
			t.Errorf("bad m365 package %d: %d", i, code)
		}
	}

	// FleetWarden manages the updates: 3 days behind the channel. Before the
	// feed is read there is no target, so no job yet.
	var fw store.SoftwarePackage
	code = admin.do("POST", "/api/v1/software/packages", map[string]any{"name": "Office managed", "source": "m365",
		"office": map[string]any{"products": []string{"O365BusinessRetail"}, "updates": "fleetwarden", "delayDays": 3}}, &fw)
	if code != 201 || fw.Office.Target != "" {
		t.Fatalf("managed: %d %+v", code, fw.Office)
	}
	if _, err := e.srv.buildSoftwareJob(ctx, store.DueJob{JobID: 2, Deployment: store.Deployment{Action: agentproto.ActionInstall}, Package: &fw}); err == nil {
		t.Error("job without a target")
	}

	// An ongoing deployment with one device that already finished.
	var grp store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "M365"}, &grp)
	devID := insertTestDevice(t, grp.ID, "PC-M365")
	var dep deploymentCreated
	if code := admin.do("POST", "/api/v1/deployments", map[string]any{"action": "install", "packageId": fw.ID, "groupIds": []int64{grp.ID}, "ongoing": true}, &dep); code != 201 || dep.Jobs != 1 {
		t.Fatalf("deploy: %d %+v", code, dep)
	}
	execSQL(t, "UPDATE software_jobs SET state = 'completed', finished_at = now() WHERE deployment_id = $1", dep.ID)

	e.srv.refreshM365(ctx)
	var rv struct {
		Channels []m365ChannelInfo `json:"channels"`
		Error    string            `json:"error"`
	}
	if code := admin.do("GET", "/api/v1/software/m365/releases", nil, &rv); code != 200 || rv.Error != "" || len(rv.Channels) != len(m365.Channels) || len(rv.Channels[1].Releases) != 2 {
		t.Errorf("releases: %d %+v", code, rv)
	}
	fw, _ = e.srv.st.SoftwarePackageByID(ctx, fw.ID)
	if fw.Office.Target != "16.0.20412.20100" || fw.Version != "16.0.20412.20100" {
		t.Errorf("followed target: %+v version %s", fw.Office, fw.Version)
	}
	var state string
	queryRow(t, "SELECT state FROM software_jobs WHERE deployment_id = $1 AND device_id::text = $2", []any{dep.ID, devID}, &state)
	if state != "pending" {
		t.Errorf("job after a new target: %s", state)
	}
	job, err = e.srv.buildSoftwareJob(ctx, store.DueJob{JobID: 3, Deployment: store.Deployment{Action: agentproto.ActionInstall}, Package: &fw})
	if err != nil || !strings.Contains(job.Installer.Config, `Version="16.0.20412.20100"`) || !strings.Contains(job.Installer.Config, `<Updates Enabled="FALSE">`) {
		t.Errorf("managed job: %v %s", err, job.Installer.Config)
	}

	// Pinning a version and the preview.
	var pv struct {
		XML    string `json:"xml"`
		Target string `json:"target"`
	}
	if code := admin.do("POST", "/api/v1/software/m365/preview", map[string]any{"products": []string{"O365ProPlusRetail"}, "updates": "fleetwarden"}, &pv); code != 200 ||
		pv.Target != "16.0.20625.20204" || !strings.Contains(pv.XML, "<Configuration>") {
		t.Errorf("preview: %d %+v", code, pv)
	}
	if code := admin.do("POST", "/api/v1/software/m365/preview", map[string]any{"products": []string{"Nope"}}, nil); code != 400 {
		t.Errorf("bad preview: %d", code)
	}
}

func execSQL(t *testing.T, q string, args ...any) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), os.Getenv("FW_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), q, args...); err != nil {
		t.Fatal(err)
	}
}

func queryRow(t *testing.T, q string, args []any, dst ...any) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), os.Getenv("FW_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if err := conn.QueryRow(context.Background(), q, args...).Scan(dst...); err != nil {
		t.Fatal(err)
	}
}

// insertTestDevice adds a Windows device without an agent.
func insertTestDevice(t *testing.T, groupID int64, host string) string {
	t.Helper()
	var id string
	queryRow(t, `INSERT INTO devices (id, group_id, public_key, hostname, platform, arch) VALUES (gen_random_uuid(), $1, $2, $3, 'windows', 'amd64') RETURNING id::text`,
		[]any{groupID, []byte(host), host}, &id)
	return id
}
