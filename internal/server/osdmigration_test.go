package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

type migDevice struct {
	id  string
	key ed25519.PrivateKey
}

// migEnroll enrolls a Windows device and keeps its key, so the test can
// sign requests as its agent.
func migEnroll(t *testing.T, e *env, token, host, serial string) migDevice {
	t.Helper()
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	body, _ := json.Marshal(agentproto.EnrollRequest{Token: token, PublicKey: pub, MachineID: host, Hostname: host,
		Platform: "windows", Arch: "amd64", Proof: ed25519.Sign(key, agentproto.EnrollProof(token, pub))})
	res, err := http.Post(e.ts.URL+agentproto.PathEnroll, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out agentproto.EnrollResponse
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&out) != nil {
		t.Fatalf("enroll %s: %d", host, res.StatusCode)
	}
	if serial != "" {
		conn, err := pgx.Connect(context.Background(), os.Getenv("FW_TEST_DATABASE_URL"))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), `UPDATE devices SET serial = $2 WHERE id::text = $1`, out.DeviceID, serial); err != nil {
			t.Fatal(err)
		}
	}
	return migDevice{id: out.DeviceID, key: key}
}

// migConn puts a fake connection for a device in the hub; the test reads
// what the server sends from its queue.
func migConn(t *testing.T, e *env, d migDevice) *agentConn {
	t.Helper()
	c := &agentConn{deviceID: d.id, groupID: 1, out: make(chan *agentproto.Envelope, 64), cancel: func() {},
		sess: agentproto.NewSession(make([]byte, 32), e.srv.agentKey, d.key.Public().(ed25519.PublicKey), agentproto.ToAgent)}
	e.srv.hub.add(c)
	t.Cleanup(func() { e.srv.hub.remove(c) })
	return c
}

func migNext(t *testing.T, c *agentConn, typ string) *agentproto.Envelope {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case env := <-c.out:
			if env.Type == typ {
				return env
			}
		case <-timeout:
			t.Fatalf("no %s message", typ)
			return nil
		}
	}
}

func migSend(t *testing.T, e *env, c *agentConn, typ, id string, v any) {
	t.Helper()
	env, err := agentproto.NewEnvelope(typ, id, 0, v)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.srv.handleAgentMessage(context.Background(), c, "127.0.0.1", env); err != nil {
		t.Fatalf("%s: %v", typ, err)
	}
}

// migData posts (body != nil) or gets a chunk as a device's agent.
func migData(t *testing.T, e *env, d migDevice, id, off int64, body []byte) (int, []byte) {
	t.Helper()
	path := agentproto.PathMigration + strconv.FormatInt(id, 10) + "/data"
	method := "GET"
	var rd io.Reader
	if body != nil {
		method, rd = "POST", bytes.NewReader(body)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path+"?offset="+strconv.FormatInt(off, 10), rd)
	if d.key != nil {
		req.Header.Set(agentproto.HeaderAuth, agentproto.SignRequest(d.key, d.id, method, path, time.Now()))
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func migGet(t *testing.T, e *env, id int64) store.OSDMigration {
	t.Helper()
	m, err := e.st.OSDMigrationByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func migProfile(t *testing.T, e *env, admin *client) store.OSDProfile {
	t.Helper()
	src, _, _ := osdSetup(t, e, admin)
	group := int64(1)
	var prof store.OSDProfile
	if code := admin.do("POST", "/api/v1/osdeploy/profiles", osdProfileReq{Name: "Laptops", SourceID: src.ID, ImageIndex: 1,
		GroupID: &group, JoinType: "workgroup", AdminPasswordMode: "random"}, &prof); code != 200 {
		t.Fatalf("profile: %d", code)
	}
	return prof
}

// migCapture uploads data as the source agent and reports completion.
func migCapture(t *testing.T, e *env, c *agentConn, d migDevice, id int64, parts [][]byte, sha string) {
	t.Helper()
	var off int64
	for _, p := range parts {
		if code, body := migData(t, e, d, id, off, p); code != 204 {
			t.Fatalf("chunk at %d: %d %s", off, code, body)
		}
		off += int64(len(p))
	}
	migSend(t, e, c, agentproto.TypeMigrationStatus, "", agentproto.MigrationStatus{ID: id, Phase: agentproto.MigrationPhaseCapture,
		State: agentproto.MigrationCompleted, Size: off, SHA256: sha, Files: 3, FilesDone: 3})
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func TestOSDMigrationReinstall(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	_, _, key := osdSetup(t, e, admin)
	prof := migProfile(t, e, admin)
	_, info := e.createToken(admin, 1)
	src := migEnroll(t, e, info.Token, "LT-0042", "5CD-MIG-1")
	other := migEnroll(t, e, info.Token, "LT-0099", "5CD-MIG-2")
	sc := migConn(t, e, src)

	// The profiles on the device, answered live by its agent.
	go func() {
		env := migNext(t, sc, agentproto.TypeMigrationProfiles)
		migSend(t, e, sc, agentproto.TypeMigrationProfileList, env.ID, agentproto.MigrationProfileList{Profiles: []agentproto.MigrationProfile{
			{SID: "S-1-5-21-1-2-3-1001", UserName: `LT-0042\jan`, AccountType: "local", Main: true}, {SID: "bogus"}}})
	}()
	var profiles struct {
		Profiles []agentproto.MigrationProfile `json:"profiles"`
	}
	if code := admin.do("GET", "/api/v1/osdeploy/devices/"+src.id+"/profiles", nil, &profiles); code != 200 || len(profiles.Profiles) != 1 || !profiles.Profiles[0].Main {
		t.Fatalf("profiles: %d %+v", code, profiles)
	}
	if code := admin.do("GET", "/api/v1/osdeploy/devices/"+other.id+"/profiles", nil, nil); code != 502 {
		t.Fatalf("profiles of an offline device: %d", code)
	}

	// Create: a capture goes to the agent.
	var m store.OSDMigration
	if code := admin.do("POST", "/api/v1/osdeploy/migrations", osdMigrationReq{DeviceID: src.id, ProfileID: prof.ID}, &m); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if m.State != store.MigCaptureQueued || m.Hostname != "LT-0042" || m.RegistrationID == nil || !m.Options.SkipOneDrive {
		t.Fatalf("migration: %+v", m)
	}
	var capture agentproto.MigrationCapture
	migNext(t, sc, agentproto.TypeMigrationCapture).Decode(&capture)
	if capture.ID != m.ID {
		t.Fatalf("capture: %+v", capture)
	}
	if code := admin.do("POST", "/api/v1/osdeploy/migrations", osdMigrationReq{DeviceID: src.id, ProfileID: prof.ID}, nil); code != 409 {
		t.Fatalf("second migration: %d", code)
	}

	// The machine boots the medium before the capture is done: it waits.
	hw := osdproto.Hardware{Serial: "5CD-MIG-1", MACs: []string{"00:11:22:33:44:55"}, Firmware: "uefi"}
	var hello osdproto.HelloResponse
	osdCall(t, e, "POST", osdproto.PathHello, "", osdproto.HelloRequest{BootKey: key, Hardware: hw}, &hello)
	if hello.State != osdproto.StatePending || hello.Message != osdMigWaitMsg || hello.Plan != nil {
		t.Fatalf("hello: %+v", hello)
	}
	var dep store.OSDDeployment
	admin.do("GET", "/api/v1/osdeploy/deployments/"+hello.DeploymentID, nil, &dep)
	if dep.MigrationID == nil || *dep.MigrationID != m.ID {
		t.Fatalf("deployment: %+v", dep)
	}
	if code := admin.do("POST", "/api/v1/osdeploy/deployments/"+hello.DeploymentID+"/approve", osdApproveReq{Hostname: "LT-0042", ProfileID: prof.ID}, nil); code != 409 {
		t.Fatalf("approve during capture: %d", code)
	}

	// The agent streams the profile.
	migSend(t, e, sc, agentproto.TypeMigrationStatus, "", agentproto.MigrationStatus{ID: m.ID, Phase: agentproto.MigrationPhaseCapture,
		State: agentproto.MigrationRunning, UserSID: "S-1-5-21-1-2-3-1001", UserName: `LT-0042\jan`, AccountType: "local", WasAdmin: true})
	parts := [][]byte{randBytes(5 << 20), randBytes(5 << 20), randBytes(100)}
	plain := bytes.Join(parts, nil)
	sum := sha256.Sum256(plain)
	if code, _ := migData(t, e, src, m.ID, 0, parts[0]); code != 204 {
		t.Fatalf("chunk 0: %d", code)
	}
	if code, _ := migData(t, e, src, m.ID, 0, parts[0]); code != 204 {
		t.Fatalf("last chunk again: %d", code)
	}
	if code, _ := migData(t, e, src, m.ID, 1234, parts[1]); code != 409 {
		t.Fatalf("out of order: %d", code)
	}
	if code, _ := migData(t, e, other, m.ID, 5<<20, parts[1]); code != 404 {
		t.Fatalf("other device: %d", code)
	}
	if code, _ := migData(t, e, migDevice{id: src.id}, m.ID, 5<<20, parts[1]); code != 401 {
		t.Fatalf("unsigned: %d", code)
	}
	for i, off := range []int64{5 << 20, 10 << 20} {
		if code, body := migData(t, e, src, m.ID, off, parts[i+1]); code != 204 {
			t.Fatalf("chunk %d: %d %s", i+1, code, body)
		}
	}
	raw, _ := os.ReadFile(e.srv.osdMigDir(m.ID) + "/" + osdChunkName(0))
	if bytes.Contains(raw, parts[0][:64]) {
		t.Fatal("chunk stored in the clear")
	}
	migSend(t, e, sc, agentproto.TypeMigrationStatus, "", agentproto.MigrationStatus{ID: m.ID, Phase: agentproto.MigrationPhaseCapture,
		State: agentproto.MigrationCompleted, Size: int64(len(plain)), SHA256: hex.EncodeToString(sum[:])})
	m = migGet(t, e, m.ID)
	if m.State != store.MigCaptured || m.Size != int64(len(plain)) || m.UserName != `LT-0042\jan` || !m.WasAdmin || m.ExpiresAt == nil {
		t.Fatalf("captured: %+v", m)
	}

	// The waiting deployment was approved; the client gets its plan.
	var st osdproto.StatusResponse
	osdCall(t, e, "GET", osdproto.PathStatus, hello.Session, nil, &st)
	if st.State != osdproto.StateApproved || st.Plan == nil {
		t.Fatalf("status after capture: %+v", st)
	}

	// The new Windows enrolls: the restore is queued with a password.
	token := st.Plan.InstallScript[strings.Index(st.Plan.InstallScript, "TOKEN=")+6:]
	token = token[:strings.IndexAny(token, "\r\n ")]
	tgt := migEnroll(t, e, token, "LT-0042", "")
	m = migGet(t, e, m.ID)
	if m.State != store.MigRestoreQueued || m.TargetDeviceID == nil || *m.TargetDeviceID != tgt.id || !m.HasPassword {
		t.Fatalf("after enroll: %+v", m)
	}
	tc := migConn(t, e, tgt)
	e.srv.osdMigrationOnConnect(context.Background(), tgt.id)
	var restore agentproto.MigrationRestore
	migNext(t, tc, agentproto.TypeMigrationRestore).Decode(&restore)
	if restore.ID != m.ID || restore.Size != int64(len(plain)) || restore.SHA256 != hex.EncodeToString(sum[:]) || len(restore.Password) < 12 ||
		restore.AccountType != "local" {
		t.Fatalf("restore: %+v", restore)
	}

	// The target reads the stream in TransferChunk pieces; nobody else can.
	var got []byte
	for off := int64(0); off < int64(len(plain)); off += agentproto.TransferChunk {
		code, body := migData(t, e, tgt, m.ID, off, nil)
		if code != 200 {
			t.Fatalf("get %d: %d", off, code)
		}
		got = append(got, body...)
	}
	if !bytes.Equal(got, plain) {
		t.Fatal("restored stream differs")
	}
	if code, _ := migData(t, e, src, m.ID, 0, nil); code != 404 {
		t.Fatalf("source reads: %d", code)
	}
	if code, _ := migData(t, e, tgt, m.ID, 100, nil); code != 400 {
		t.Fatalf("unaligned offset: %d", code)
	}

	// The one-time password needs security.keys.
	var pw map[string]string
	if code := admin.do("GET", "/api/v1/osdeploy/migrations/"+itoa(m.ID)+"/password", nil, &pw); code != 200 || pw["password"] != restore.Password ||
		pw["userName"] != `LT-0042\jan` {
		t.Fatalf("password: %d %v", code, pw)
	}
	ro := e.newUserClient(admin, "viewer", "readonly")
	if code := ro.do("GET", "/api/v1/osdeploy/migrations/"+itoa(m.ID)+"/password", nil, nil); code != 403 {
		t.Fatalf("password as read-only: %d", code)
	}

	// Waiting, then done; the data goes 7 days later.
	migSend(t, e, tc, agentproto.TypeMigrationStatus, "", agentproto.MigrationStatus{ID: m.ID, Phase: agentproto.MigrationPhaseRestore,
		State: agentproto.MigrationWaiting, Reason: agentproto.WaitUserLoggedOn})
	if m = migGet(t, e, m.ID); m.State != store.MigRestoreWaiting || m.Message != agentproto.WaitUserLoggedOn {
		t.Fatalf("waiting: %+v", m)
	}
	migSend(t, e, tc, agentproto.TypeMigrationStatus, "", agentproto.MigrationStatus{ID: m.ID, Phase: agentproto.MigrationPhaseRestore,
		State: agentproto.MigrationCompleted, FilesDone: 3})
	if m = migGet(t, e, m.ID); m.State != store.MigRestored || m.RestoredAt == nil {
		t.Fatalf("restored: %+v", m)
	}
	e.srv.osdMigrationHousekeeping(context.Background())
	if _, err := os.Stat(e.srv.osdMigDir(m.ID)); err != nil {
		t.Fatalf("data removed too early: %v", err)
	}
	e.srv.now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	e.srv.osdMigrationHousekeeping(context.Background())
	if _, err := os.Stat(e.srv.osdMigDir(m.ID)); !os.IsNotExist(err) {
		t.Fatalf("data still there: %v", err)
	}
	if m = migGet(t, e, m.ID); m.State != store.MigRestored || m.PurgedAt == nil {
		t.Fatalf("after purge: %+v", m)
	}
}

func TestOSDMigrationHashCancelExpire(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	prof := migProfile(t, e, admin)
	_, info := e.createToken(admin, 1)
	src := migEnroll(t, e, info.Token, "PC-1", "SN-HASH-1")
	sc := migConn(t, e, src)
	var m store.OSDMigration
	if code := admin.do("POST", "/api/v1/osdeploy/migrations", osdMigrationReq{DeviceID: src.id, ProfileID: prof.ID,
		Options: &agentproto.MigrationOptions{LimitGB: 1, Excludes: []string{"../x"}}}, nil); code != 400 {
		t.Fatalf("bad excludes: %d", code)
	}
	if code := admin.do("POST", "/api/v1/osdeploy/migrations", osdMigrationReq{DeviceID: src.id, ProfileID: prof.ID}, &m); code != 201 {
		t.Fatalf("create: %d", code)
	}
	data := randBytes(1000)
	sum := sha256.Sum256(data)

	// A wrong checksum fails the capture and drops the data.
	migCapture(t, e, sc, src, m.ID, [][]byte{data}, strings.Repeat("0", 64))
	if m = migGet(t, e, m.ID); m.State != store.MigCaptureFailed {
		t.Fatalf("bad hash: %+v", m)
	}
	if _, err := os.Stat(e.srv.osdMigDir(m.ID)); !os.IsNotExist(err) {
		t.Fatal("data of a failed capture kept")
	}
	if code, _ := migData(t, e, src, m.ID, 0, data); code != 409 {
		t.Fatalf("upload to a failed capture: %d", code)
	}

	// Again; offset 0 starts the stream over.
	if code := admin.do("POST", "/api/v1/osdeploy/migrations/"+itoa(m.ID)+"/capture", nil, &m); code != 200 || m.State != store.MigCaptureQueued {
		t.Fatalf("capture again: %d %+v", code, m)
	}
	migData(t, e, src, m.ID, 0, randBytes(500))
	migCapture(t, e, sc, src, m.ID, [][]byte{data}, hex.EncodeToString(sum[:]))
	if m = migGet(t, e, m.ID); m.State != store.MigCaptured || m.Size != 1000 {
		t.Fatalf("captured: %+v", m)
	}

	// Cancel stops it and removes the data.
	if code := admin.do("POST", "/api/v1/osdeploy/migrations/"+itoa(m.ID)+"/cancel", nil, &m); code != 200 || m.State != store.MigCanceled || m.PurgedAt == nil {
		t.Fatalf("cancel: %d %+v", code, m)
	}
	if _, err := os.Stat(e.srv.osdMigDir(m.ID)); !os.IsNotExist(err) {
		t.Fatal("data kept after cancel")
	}
	if code := admin.do("DELETE", "/api/v1/osdeploy/migrations/"+itoa(m.ID), nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}

	// A capture nobody restores expires after 30 days.
	var m2 store.OSDMigration
	if code := admin.do("POST", "/api/v1/osdeploy/migrations", osdMigrationReq{DeviceID: src.id, ProfileID: prof.ID, Hostname: "PC-NEW"}, &m2); code != 201 {
		t.Fatalf("create 2: %d", code)
	}
	migCapture(t, e, sc, src, m2.ID, [][]byte{data}, hex.EncodeToString(sum[:]))
	if code := admin.do("POST", "/api/v1/osdeploy/migrations/"+itoa(m2.ID)+"/restore", map[string]string{}, nil); code != 400 {
		t.Fatalf("restore without a device: %d", code)
	}
	e.srv.now = func() time.Time { return time.Now().Add(31 * 24 * time.Hour) }
	e.srv.osdMigrationHousekeeping(context.Background())
	if m2 = migGet(t, e, m2.ID); m2.State != store.MigExpired || m2.PurgedAt == nil {
		t.Fatalf("expired: %+v", m2)
	}
	e.srv.now = time.Now
	if code := admin.do("POST", "/api/v1/osdeploy/migrations/"+itoa(m2.ID)+"/restore", map[string]string{"deviceId": src.id}, nil); code != 409 {
		t.Fatalf("restore expired: %d", code)
	}

	// A capture without progress fails after 2 hours.
	var m3 store.OSDMigration
	admin.do("POST", "/api/v1/osdeploy/migrations", osdMigrationReq{DeviceID: src.id, ProfileID: prof.ID}, &m3)
	migData(t, e, src, m3.ID, 0, data)
	e.srv.now = func() time.Time { return time.Now().Add(3 * time.Hour) }
	e.srv.osdMigrationHousekeeping(context.Background())
	if m3 = migGet(t, e, m3.ID); m3.State != store.MigCaptureFailed {
		t.Fatalf("stalled: %+v", m3)
	}

	// With the module off the data path is gone.
	e.srv.mods.Set(map[string]bool{"osdeploy": false})
	if code, _ := migData(t, e, src, m3.ID, 0, data); code != 404 {
		t.Fatalf("module off: %d", code)
	}
}

func TestOSDDeviceMAC(t *testing.T) {
	hw := func(n ...agentproto.NetIface) json.RawMessage {
		raw, _ := json.Marshal(agentproto.Hardware{Network: n})
		return raw
	}
	cases := []struct {
		name string
		raw  json.RawMessage
		want string
	}{
		{"wired before wifi", hw(agentproto.NetIface{Name: "Wi-Fi", MAC: "a4:c3:f0:11:22:33", IPs: []string{"10.0.0.5"}},
			agentproto.NetIface{Name: "Ethernet", MAC: "98:fa:9b:11:22:33"}), "98:fa:9b:11:22:33"},
		{"virtual ones left out", hw(agentproto.NetIface{Name: "vEthernet (Default Switch)", MAC: "00:15:5d:01:02:03", IPs: []string{"172.20.0.1"}},
			agentproto.NetIface{Name: "Local Area Connection* 2", MAC: "a6:c3:f0:11:22:33"},
			agentproto.NetIface{Name: "TAP-Windows Adapter V9", MAC: "00:ff:11:22:33:44"},
			agentproto.NetIface{Name: "Tailscale", MAC: "7c:11:22:33:44:55"},
			agentproto.NetIface{Name: "Wi-Fi", MAC: "a4:c3:f0:11:22:33"}), "a4:c3:f0:11:22:33"},
		{"a name with 'tap' inside a word is fine", hw(agentproto.NetIface{Name: "Startap USB adapter", MAC: "00:0e:c6:aa:bb:cc"}), "00:0e:c6:aa:bb:cc"},
		{"locally administered", hw(agentproto.NetIface{Name: "Ethernet", MAC: "02:42:ac:11:00:02"}), ""},
		{"nothing", nil, ""},
	}
	for _, c := range cases {
		if got := osdDeviceMAC(c.raw); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// The data path: aligned chunks read back without listing, a lost
// hash.json, hash checkpoints, leftover folders and the lock map.
func TestOSDMigrationDataPathRobust(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	prof := migProfile(t, e, admin)
	_, info := e.createToken(admin, 1)
	src := migEnroll(t, e, info.Token, "PC-ROB", "SN-ROB-1")
	tgt := migEnroll(t, e, info.Token, "PC-ROB-2", "SN-ROB-2")
	sc := migConn(t, e, src)
	var m store.OSDMigration
	if code := admin.do("POST", "/api/v1/osdeploy/migrations", osdMigrationReq{DeviceID: src.id, ProfileID: prof.ID}, &m); code != 201 {
		t.Fatalf("create: %d", code)
	}
	old := osdHashCheckpointEvery
	osdHashCheckpointEvery = agentproto.TransferChunk
	t.Cleanup(func() { osdHashCheckpointEvery = old })

	parts := [][]byte{randBytes(agentproto.TransferChunk), randBytes(agentproto.TransferChunk), randBytes(agentproto.TransferChunk), randBytes(777)}
	plain := bytes.Join(parts, nil)
	sum := sha256.Sum256(plain)
	for i, p := range parts[:3] {
		if code, body := migData(t, e, src, m.ID, int64(i)*agentproto.TransferChunk, p); code != 204 {
			t.Fatalf("chunk %d: %d %s", i, code, body)
		}
	}
	// hash.json is lost: the hash goes on from the last checkpoint, without
	// the chunks before it.
	m = migGet(t, e, m.ID)
	if err := os.Remove(e.srv.osdHashPath(m.ID)); err != nil {
		t.Fatal(err)
	}
	moved := e.srv.osdMigDir(m.ID) + "/" + osdChunkName(0)
	if err := os.Rename(moved, moved+".away"); err != nil {
		t.Fatal(err)
	}
	h, err := e.srv.osdStreamHash(context.Background(), m, m.Size)
	want := sha256.Sum256(plain[:3*agentproto.TransferChunk])
	if err != nil || !bytes.Equal(h.Sum(nil), want[:]) {
		t.Fatalf("hash from the checkpoint: %v", err)
	}
	if err := os.Rename(moved+".away", moved); err != nil {
		t.Fatal(err)
	}
	// Without checkpoints too, the stream is read once.
	ents, _ := os.ReadDir(e.srv.osdMigDir(m.ID))
	for _, en := range ents {
		if strings.HasPrefix(en.Name(), "hash") {
			os.Remove(e.srv.osdMigDir(m.ID) + "/" + en.Name())
		}
	}
	if code, body := migData(t, e, src, m.ID, 3*agentproto.TransferChunk, parts[3]); code != 204 {
		t.Fatalf("last chunk: %d %s", code, body)
	}
	migSend(t, e, sc, agentproto.TypeMigrationStatus, "", agentproto.MigrationStatus{ID: m.ID, Phase: agentproto.MigrationPhaseCapture,
		State: agentproto.MigrationCompleted, Size: int64(len(plain)), SHA256: hex.EncodeToString(sum[:])})
	if m = migGet(t, e, m.ID); m.State != store.MigCaptured {
		t.Fatalf("captured: %+v", m)
	}
	if code := admin.do("POST", "/api/v1/osdeploy/migrations/"+itoa(m.ID)+"/restore", map[string]string{"deviceId": tgt.id}, nil); code != 200 {
		t.Fatalf("restore: %d", code)
	}
	var got []byte
	for off := int64(0); off < int64(len(plain)); off += agentproto.TransferChunk {
		code, body := migData(t, e, tgt, m.ID, off, nil)
		if code != 200 {
			t.Fatalf("get %d: %d", off, code)
		}
		got = append(got, body...)
	}
	if !bytes.Equal(got, plain) {
		t.Fatal("stream differs")
	}
	// A damaged chunk is an error, not wrong data.
	raw, _ := os.ReadFile(moved)
	raw[100] ^= 1
	os.WriteFile(moved, raw, 0o600)
	if code, _ := migData(t, e, tgt, m.ID, 0, nil); code != 500 {
		t.Fatalf("damaged chunk: %d", code)
	}

	// Leftover folders: of a deleted migration and of purged data go; the
	// data of a live migration stays.
	orphan := e.srv.osdMigDir(987654)
	os.MkdirAll(orphan, 0o700)
	os.WriteFile(orphan+"/"+osdChunkName(0), []byte("x"), 0o600)
	e.srv.osdMigrationHousekeeping(context.Background())
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Errorf("orphan folder kept: %v", err)
	}
	if _, err := os.Stat(moved); err != nil {
		t.Errorf("live data removed: %v", err)
	}
	e.srv.osd.mig.mu.Lock()
	locks := len(e.srv.osd.mig.locks)
	e.srv.osd.mig.mu.Unlock()
	if locks != 0 {
		t.Errorf("%d locks left", locks)
	}
}

// Capturing again makes a used registration usable and links a new one
// when the old one was deleted.
func TestOSDMigrationCaptureAgainRegistration(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	prof := migProfile(t, e, admin)
	_, info := e.createToken(admin, 1)
	src := migEnroll(t, e, info.Token, "PC-REG", "SN-REG-1")
	var m store.OSDMigration
	if code := admin.do("POST", "/api/v1/osdeploy/migrations", osdMigrationReq{DeviceID: src.id, ProfileID: prof.ID}, &m); code != 201 {
		t.Fatalf("create: %d", code)
	}
	ctx := context.Background()
	reg, err := e.st.OSDRegistrationByID(ctx, *m.RegistrationID)
	if err != nil || reg.UsedAt != nil || !reg.Once {
		t.Fatalf("registration %+v %v", reg, err)
	}
	cancel := func() {
		if code := admin.do("POST", "/api/v1/osdeploy/migrations/"+itoa(m.ID)+"/cancel", nil, &m); code != 200 {
			t.Fatalf("cancel: %d", code)
		}
	}
	cancel()
	_ = e.st.UseOSDRegistration(ctx, reg.ID)
	if code := admin.do("POST", "/api/v1/osdeploy/migrations/"+itoa(m.ID)+"/capture", nil, &m); code != 200 {
		t.Fatalf("capture again: %d", code)
	}
	if reg, _ = e.st.OSDRegistrationByID(ctx, reg.ID); reg.UsedAt != nil {
		t.Error("used registration not reset")
	}

	cancel()
	if code := admin.do("DELETE", "/api/v1/osdeploy/registrations/"+itoa(reg.ID), nil, nil); code != 204 && code != 200 {
		t.Fatalf("delete registration: %d", code)
	}
	group := int64(1)
	var reg2 store.OSDRegistration
	if code := admin.do("POST", "/api/v1/osdeploy/registrations", osdRegReq{Serial: "SN-REG-1", Hostname: "PC-REG", ProfileID: prof.ID,
		GroupID: &group, Once: true}, &reg2); code != 200 && code != 201 {
		t.Fatalf("new registration: %d", code)
	}
	if code := admin.do("POST", "/api/v1/osdeploy/migrations/"+itoa(m.ID)+"/capture", nil, &m); code != 200 {
		t.Fatalf("capture again: %d", code)
	}
	if m.RegistrationID == nil || *m.RegistrationID != reg2.ID {
		t.Errorf("registration %v, want %d", m.RegistrationID, reg2.ID)
	}
}
