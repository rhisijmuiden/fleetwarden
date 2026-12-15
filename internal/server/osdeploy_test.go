package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// osdEnv sets up a ready Windows source (without unpacking a real ISO) and a
// boot medium, and returns the boot key.
func osdSetup(t *testing.T, e *env, admin *client) (store.OSDSource, store.OSDMedia, string) {
	t.Helper()
	ctx := context.Background()
	src, err := e.st.CreateOSDSource(ctx, "Windows 11 24H2", "win11.iso", "admin")
	if err != nil {
		t.Fatal(err)
	}
	dir := e.srv.osdDir("sources", "1")
	os.MkdirAll(filepath.Join(dir, "sources"), 0o750)
	image := bytes.Repeat([]byte("WIM!"), 4096)
	os.WriteFile(filepath.Join(dir, "sources", "install.wim"), image, 0o640)
	src.State, src.ImageFile, src.ImageSize = "ready", "sources/install.wim", int64(len(image))
	src.Editions = []store.OSDEdition{{Index: 1, Name: "Windows 11 Pro", Edition: "Professional"}, {Index: 2, Name: "Windows Server 2025 Standard", Edition: "ServerStandard"}}
	if err := e.st.FinishOSDSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	var m store.OSDMedia
	if code := admin.do("POST", "/api/v1/osdeploy/media", osdMediaReq{Name: "Office", SourceID: src.ID, Wizard: true, ServerURL: "https://fw.example.com"}, &m); code != 202 {
		t.Fatalf("create medium: %d", code)
	}
	// The build fails without the WinPE client; the key works regardless.
	for i := 0; i < 100; i++ {
		cur, _ := e.st.OSDMediaByID(ctx, m.ID)
		if cur.State != "building" {
			m = cur
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	key, err := e.srv.box.Open(m.KeyEnc)
	if err != nil {
		t.Fatal(err)
	}
	return src, m, key
}

func osdCall(t *testing.T, e *env, method, path, session string, body, out any) int {
	t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, rd)
	if session != "" {
		req.Header.Set("Authorization", "Bearer "+session)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func TestOSDeployRegisteredMachineInstallsUnattended(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	src, _, key := osdSetup(t, e, admin)
	group := int64(1)
	pw := "Domain-Join-Secret-1"
	var prof store.OSDProfile
	if code := admin.do("POST", "/api/v1/osdeploy/profiles", osdProfileReq{Name: "Office laptops", SourceID: src.ID, ImageIndex: 1,
		GroupID: &group, JoinType: "domain", Domain: "corp.example.com", DomainOU: "OU=Laptops,DC=corp,DC=example,DC=com",
		DomainUser: `CORP\joiner`, DomainPassword: &pw, AdminPasswordMode: "random", InWizard: true, HostnameTemplate: "LT-{serial}"}, &prof); code != 200 {
		t.Fatalf("profile: %d", code)
	}
	if prof.HasDomainPassword != true || strings.Contains(mustJSON(prof), pw) {
		t.Fatalf("profile leaks or lost the password: %+v", prof)
	}
	var reg store.OSDRegistration
	if code := admin.do("POST", "/api/v1/osdeploy/registrations", osdRegReq{MAC: "00-11-22-AA-BB-CC", Hostname: "lt-0042", ProfileID: prof.ID}, &reg); code != 200 {
		t.Fatalf("registration: %d", code)
	}
	if reg.MAC != "00:11:22:aa:bb:cc" || reg.Hostname != "LT-0042" {
		t.Fatalf("registration: %+v", reg)
	}

	// A wrong key gets nothing.
	if code := osdCall(t, e, "POST", osdproto.PathHello, "", osdproto.HelloRequest{BootKey: "fwb_nope", Hardware: osdproto.Hardware{MACs: []string{"00:11:22:aa:bb:cc"}}}, nil); code != 401 {
		t.Fatalf("bad key: %d", code)
	}

	hw := osdproto.Hardware{MACs: []string{"00:11:22:AA:BB:CC"}, Serial: "5CD1234", Manufacturer: "HP", Model: "EliteBook 840 G9", Firmware: "uefi",
		Disks: []osdproto.Disk{{Number: 0, Model: "NVMe", SizeBytes: 512 << 30, Bus: "NVMe"}}}
	var hello osdproto.HelloResponse
	if code := osdCall(t, e, "POST", osdproto.PathHello, "", osdproto.HelloRequest{BootKey: key, Hardware: hw}, &hello); code != 200 {
		t.Fatalf("hello: %d", code)
	}
	if !hello.Known || hello.State != osdproto.StateApproved || hello.Plan == nil || hello.Plan.Hostname != "LT-0042" {
		t.Fatalf("hello: %+v", hello)
	}
	plan := hello.Plan
	for _, want := range []string{"<ComputerName>LT-0042</ComputerName>", "<JoinDomain>corp.example.com</JoinDomain>", "<Domain>CORP</Domain>",
		"<Username>joiner</Username>", "<Password>" + pw + "</Password>", "OU=Laptops", "fleetwarden-install.cmd"} {
		if !strings.Contains(plan.Unattend, want) {
			t.Errorf("unattend lacks %q", want)
		}
	}
	if strings.Contains(plan.Unattend, "AdministratorPassword") {
		t.Error("a client edition got the server Administrator password")
	}
	if !strings.Contains(plan.InstallScript, "SERVER=https://fw.example.com TOKEN=fwe_") {
		t.Errorf("install script: %s", plan.InstallScript)
	}

	// The image downloads with resume support.
	req, _ := http.NewRequest("GET", e.ts.URL+plan.Image.URL, nil)
	req.Header.Set("Authorization", "Bearer "+hello.Session)
	req.Header.Set("Range", "bytes=4-7")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 206 || string(body) != "WIM!" {
		t.Fatalf("range: %d %q", res.StatusCode, body)
	}
	if code := osdCall(t, e, "GET", plan.Image.URL, "fws_wrong", nil, nil); code != 401 {
		t.Fatalf("image without a session: %d", code)
	}

	// Progress, then the agent enrolls with the deployment's token.
	osdCall(t, e, "POST", osdproto.PathProgress, hello.Session, osdproto.Progress{Step: "apply", Percent: 40}, nil)
	if code := osdCall(t, e, "POST", osdproto.PathProgress, hello.Session, osdproto.Progress{Step: "reboot", Percent: 100, Done: true}, nil); code != 204 {
		t.Fatalf("progress: %d", code)
	}
	token := plan.InstallScript[strings.Index(plan.InstallScript, "TOKEN=")+6:]
	token = token[:strings.IndexAny(token, "\r\n ")]
	enrollRaw(t, e, token, "LT-0042", "")
	d, err := e.st.OSDDeploymentByID(context.Background(), hello.DeploymentID)
	if err != nil || d.State != osdproto.StateCompleted || d.DeviceID == nil {
		t.Fatalf("deployment after enroll: %+v %v", d, err)
	}

	// The local administrator password can be shown once installed.
	var pwView map[string]string
	if code := admin.do("GET", "/api/v1/osdeploy/deployments/"+d.ID+"/password", nil, &pwView); code != 200 || len(pwView["password"]) < 12 {
		t.Fatalf("password: %d %v", code, pwView)
	}

	// Booting the stick again right after the install does not reinstall.
	var again osdproto.HelloResponse
	osdCall(t, e, "POST", osdproto.PathHello, "", osdproto.HelloRequest{BootKey: key, Hardware: hw}, &again)
	if again.State != osdproto.StatePending || again.Plan != nil {
		t.Fatalf("second boot: %+v", again)
	}
}

func TestOSDeployUnknownMachineNeedsApproval(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	src, _, key := osdSetup(t, e, admin)
	group := int64(1)
	var prof store.OSDProfile
	if code := admin.do("POST", "/api/v1/osdeploy/profiles", osdProfileReq{Name: "Servers", SourceID: src.ID, ImageIndex: 2,
		GroupID: &group, JoinType: "workgroup", AdminPasswordMode: "random", InWizard: true}, &prof); code != 200 {
		t.Fatalf("profile: %d", code)
	}
	hw := osdproto.Hardware{MACs: []string{"de:ad:be:ef:00:01"}, UUID: "4C4C4544-0042-3510-8051-B7C04F4D3432", Firmware: "uefi",
		Disks: []osdproto.Disk{{Number: 0, SizeBytes: 256 << 30}}}
	var hello osdproto.HelloResponse
	osdCall(t, e, "POST", osdproto.PathHello, "", osdproto.HelloRequest{BootKey: key, Hardware: hw}, &hello)
	if hello.State != osdproto.StateWizard || len(hello.Profiles) != 1 || hello.Plan != nil {
		t.Fatalf("hello: %+v", hello)
	}
	// No files before approval.
	if code := osdCall(t, e, "GET", osdproto.PathFiles+"image", hello.Session, nil, nil); code != 403 {
		t.Fatalf("image before approval: %d", code)
	}
	var st osdproto.StatusResponse
	if code := osdCall(t, e, "POST", osdproto.PathRequest, hello.Session, osdproto.InstallRequest{ProfileID: prof.ID, Hostname: "srv-app01", DiskNum: 0}, &st); code != 200 || st.State != osdproto.StatePending {
		t.Fatalf("request: %d %+v", code, st)
	}
	// A technician approves in the web interface.
	if code := admin.do("POST", "/api/v1/osdeploy/deployments/"+hello.DeploymentID+"/approve", osdApproveReq{Hostname: "SRV-APP01", ProfileID: prof.ID}, nil); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	osdCall(t, e, "GET", osdproto.PathStatus, hello.Session, nil, &st)
	if st.State != osdproto.StateApproved || st.Plan == nil || !strings.Contains(st.Plan.Unattend, "<AdministratorPassword>") ||
		!strings.Contains(st.Plan.Unattend, "<JoinWorkgroup>WORKGROUP</JoinWorkgroup>") {
		t.Fatalf("status: %+v", st)
	}
	// Approving again is refused; the list shows it.
	if code := admin.do("POST", "/api/v1/osdeploy/deployments/"+hello.DeploymentID+"/approve", osdApproveReq{Hostname: "SRV-APP01", ProfileID: prof.ID}, nil); code != 409 {
		t.Fatalf("second approve: %d", code)
	}
	var list []store.OSDDeployment
	admin.do("GET", "/api/v1/osdeploy/deployments?active=1", nil, &list)
	if len(list) != 1 || list[0].Hostname != "SRV-APP01" || list[0].ApprovedBy != "admin" {
		t.Fatalf("list: %+v", list)
	}
	// Revoking the medium ends the session.
	var media []store.OSDMedia
	admin.do("GET", "/api/v1/osdeploy/media", nil, &media)
	admin.do("POST", "/api/v1/osdeploy/media/"+itoa(media[0].ID)+"/revoke", nil, nil)
	if code := osdCall(t, e, "GET", osdproto.PathStatus, hello.Session, nil, nil); code != 401 {
		t.Fatalf("status after revoke: %d", code)
	}
}

func TestOSDeployChunkedUploadAndCSV(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	var start struct {
		ID string `json:"id"`
	}
	if code := admin.do("POST", "/api/v1/osdeploy/uploads", map[string]any{"name": "win.iso", "size": 10}, &start); code != 201 {
		t.Fatalf("start: %d", code)
	}
	res, _ := admin.raw("PUT", "/api/v1/osdeploy/uploads/"+start.ID+"?offset=0", strings.NewReader("hello"))
	if res.StatusCode != 200 {
		t.Fatalf("chunk 1: %d", res.StatusCode)
	}
	res, body := admin.raw("PUT", "/api/v1/osdeploy/uploads/"+start.ID+"?offset=0", strings.NewReader("hello"))
	if res.StatusCode != 409 || !strings.Contains(string(body), `"received":5`) {
		t.Fatalf("repeat: %d %s", res.StatusCode, body)
	}
	if code := admin.do("POST", "/api/v1/osdeploy/uploads/"+start.ID+"/finish", map[string]string{}, nil); code != 400 {
		t.Fatalf("finish incomplete: %d", code)
	}
	if code := admin.do("POST", "/api/v1/osdeploy/uploads/..%2f..%2fetc/finish", map[string]string{}, nil); code != 404 {
		t.Fatalf("bad upload id: %d", code)
	}

	src, _, _ := osdSetup(t, e, admin)
	for _, bad := range []string{"http://fw.example.com", "https://fw.example.com/?a&calc.exe", "https://fw.example.com/%PATH%"} {
		if code := admin.do("POST", "/api/v1/osdeploy/media", osdMediaReq{Name: "Bad", SourceID: src.ID, ServerURL: bad}, nil); code != 400 {
			t.Errorf("medium with %s: %d", bad, code)
		}
	}
	group := int64(1)
	var prof store.OSDProfile
	admin.do("POST", "/api/v1/osdeploy/profiles", osdProfileReq{Name: "Std", SourceID: src.ID, ImageIndex: 1, GroupID: &group,
		JoinType: "workgroup", AdminPasswordMode: "random"}, &prof)
	csvBody := "hostname,mac,serial,profile\nPC-001,00:11:22:33:44:01,,Std\nPC-002,,SN2,Std\nPC-003,zz,,Std\n"
	res, body = admin.raw("POST", "/api/v1/osdeploy/registrations/import", strings.NewReader(csvBody))
	var out struct {
		Imported int `json:"imported"`
		Errors   []struct {
			Row   int    `json:"row"`
			Error string `json:"error"`
		} `json:"errors"`
	}
	json.Unmarshal(body, &out)
	if res.StatusCode != 200 || out.Imported != 2 || len(out.Errors) != 1 || out.Errors[0].Error != "invalid_mac" {
		t.Fatalf("csv: %d %s", res.StatusCode, body)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestOSDeployServerRolesAfterInventory(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	src, _, key := osdSetup(t, e, admin)
	group := int64(1)
	var prof store.OSDProfile
	if code := admin.do("POST", "/api/v1/osdeploy/profiles", osdProfileReq{Name: "Domain controllers", SourceID: src.ID, ImageIndex: 2,
		GroupID: &group, JoinType: "workgroup", AdminPasswordMode: "random", InWizard: true,
		ServerFeatures: []string{"AD-Domain-Services", "DNS", "dns"}}, &prof); code != 200 {
		t.Fatalf("profile: %d", code)
	}
	if len(prof.ServerFeatures) != 2 {
		t.Fatalf("features not deduplicated: %v", prof.ServerFeatures)
	}
	if code := admin.do("POST", "/api/v1/osdeploy/profiles", osdProfileReq{Name: "Bad", SourceID: src.ID, ImageIndex: 2,
		GroupID: &group, JoinType: "workgroup", AdminPasswordMode: "random", ServerFeatures: []string{"AD Domain; rm"}}, nil); code != 400 {
		t.Fatalf("bad feature: %d", code)
	}
	// Deployed machines enroll into a static group, never a dynamic one.
	var dyn store.DeviceGroup
	if code := admin.do("POST", "/api/v1/groups", map[string]any{"name": "All servers", "rules": map[string]any{"match": "all",
		"conditions": []map[string]string{{"field": "kind", "op": "eq", "value": "server"}}}}, &dyn); code != 201 {
		t.Fatalf("dynamic group: %d", code)
	}
	var apiE apiErr
	if code := admin.do("POST", "/api/v1/osdeploy/profiles", osdProfileReq{Name: "Dyn", SourceID: src.ID, ImageIndex: 2,
		GroupID: &dyn.ID, JoinType: "workgroup", AdminPasswordMode: "random"}, &apiE); code != 400 || apiE.Error != "group_is_dynamic" {
		t.Errorf("profile into dynamic group: %d %+v", code, apiE)
	}
	if code := admin.do("POST", "/api/v1/osdeploy/registrations", osdRegReq{MAC: "de:ad:be:ef:00:03", Hostname: "srv-dc02", ProfileID: prof.ID, GroupID: &dyn.ID}, &apiE); code != 400 ||
		apiE.Error != "group_is_dynamic" {
		t.Errorf("registration into dynamic group: %d %+v", code, apiE)
	}
	if code := admin.do("POST", "/api/v1/osdeploy/registrations", osdRegReq{MAC: "de:ad:be:ef:00:02", Hostname: "srv-dc01", ProfileID: prof.ID}, nil); code != 200 {
		t.Fatalf("registration: %d", code)
	}
	var hello osdproto.HelloResponse
	osdCall(t, e, "POST", osdproto.PathHello, "", osdproto.HelloRequest{BootKey: key,
		Hardware: osdproto.Hardware{MACs: []string{"de:ad:be:ef:00:02"}, Firmware: "uefi", Disks: []osdproto.Disk{{Number: 0, SizeBytes: 256 << 30}}}}, &hello)
	if hello.Plan == nil {
		t.Fatalf("hello: %+v", hello)
	}
	token := hello.Plan.InstallScript[strings.Index(hello.Plan.InstallScript, "TOKEN=")+6:]
	token = token[:strings.IndexAny(token, "\r\n ")]
	enrollRaw(t, e, token, "SRV-DC01", "")
	ctx := context.Background()
	d, err := e.st.OSDDeploymentByID(ctx, hello.DeploymentID)
	if err != nil || d.DeviceID == nil {
		t.Fatalf("deployment: %+v %v", d, err)
	}
	dev := *d.DeviceID

	// Before the first inventory the device is not known as a server: the
	// roles wait.
	e.srv.osdPostInstall(ctx, dev)
	if _, names, err := e.st.PendingOSDFeatures(ctx, dev); err != nil || len(names) != 2 {
		t.Fatalf("pending before inventory: %v %v", names, err)
	}
	if open, _ := e.st.OpenServerActions(ctx, dev); len(open) != 0 {
		t.Fatalf("queued too early: %+v", open)
	}

	// After it, they go to the Windows Server module once.
	makeServer(t, dev)
	e.srv.osdPostInstall(ctx, dev)
	open, err := e.st.OpenServerActions(ctx, dev)
	if err != nil || len(open) != 1 || len(open[0].Names) != 2 || open[0].RequestedBy != "system" {
		t.Fatalf("server actions: %+v %v", open, err)
	}
	if _, _, err := e.st.PendingOSDFeatures(ctx, dev); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("still pending: %v", err)
	}
	e.srv.osdPostInstall(ctx, dev)
	if open, _ := e.st.OpenServerActions(ctx, dev); len(open) != 1 {
		t.Fatalf("queued twice: %d", len(open))
	}
	if d, _ := e.st.OSDDeploymentByID(ctx, hello.DeploymentID); d.Message != "server roles and features queued" {
		t.Fatalf("message: %q", d.Message)
	}
}
