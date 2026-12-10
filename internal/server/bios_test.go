package server

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agent"
	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// fakeBIOS is a BIOS with an administrator password that the actions
// change the way the vendor interfaces do: a wrong current password is
// refused.
type fakeBIOS struct {
	mu       sync.Mutex
	vendor   string
	password string // "" = none
	firstOK  bool   // a first password can be set (not Lenovo)
	runs     []agentproto.BIOSAction
	failNext string        // answer the next action with this code
	hold     chan struct{} // when set, actions wait until it is closed
	values   map[string]string
}

func (f *fakeBIOS) value(name, def string) string {
	if v, ok := f.values[name]; ok {
		return v
	}
	return def
}

func (f *fakeBIOS) collect(context.Context) (agentproto.BIOSReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	set := f.password != ""
	off := false
	iface := map[string]string{"dell": agentproto.BIOSInterfaceDell, "hp": agentproto.BIOSInterfaceHP, "lenovo": agentproto.BIOSInterfaceLenovo}[f.vendor]
	return agentproto.BIOSReport{Vendor: f.vendor, Interface: iface, AdminPassword: &set, PowerOnPassword: &off, CanSetFirst: f.firstOK,
		PasswordMinLength: 4, PasswordMaxLength: 32, Settings: []agentproto.BIOSSetting{
			{Name: "UsbBootSupport", Value: f.value("UsbBootSupport", "Enabled"), Options: []string{"Disabled", "Enabled"}},
			{Name: "AssetTag", Value: f.value("AssetTag", "IJM-0042")},
			{Name: "SecureBoot", Value: "Enabled", Options: []string{"Disabled", "Enabled"}, ReadOnly: true},
		}}, nil
}

func (f *fakeBIOS) run(_ context.Context, a agentproto.BIOSAction) agent.BIOSResult {
	f.mu.Lock()
	hold := f.hold
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, a)
	if f.failNext != "" {
		code := f.failNext
		f.failNext = ""
		return agent.BIOSResult{Code: code, Message: "refused"}
	}
	if a.Current != f.password {
		return agent.BIOSResult{Code: agentproto.BIOSCodeAccessDenied, Message: "Access denied"}
	}
	if a.Action == agentproto.BIOSSetSettings {
		if f.values == nil {
			f.values = map[string]string{}
		}
		var res []agentproto.BIOSSettingResult
		for _, st := range a.Settings {
			f.values[st.Name] = st.Value
			res = append(res, agentproto.BIOSSettingResult{Name: st.Name, OK: true, Message: "changed"})
		}
		return agent.BIOSResult{OK: true, Message: "changed", Results: res}
	}
	if f.password == "" && !f.firstOK {
		return agent.BIOSResult{Code: agentproto.BIOSCodeFirstPassword, Message: "first"}
	}
	f.password = a.New
	return agent.BIOSResult{OK: true, Message: "changed"}
}

func (f *fakeBIOS) state() (string, []agentproto.BIOSAction) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.password, append([]agentproto.BIOSAction(nil), f.runs...)
}

func (f *fakeBIOS) set(pw string) {
	f.mu.Lock()
	f.password = pw
	f.mu.Unlock()
}

func biosView(t *testing.T, c *client, id string) deviceBIOSView {
	t.Helper()
	var v deviceBIOSView
	if code := c.do("GET", "/api/v1/devices/"+id+"/bios", nil, &v); code != 200 {
		t.Fatalf("device bios: %d", code)
	}
	return v
}

func waitBIOSAction(t *testing.T, c *client, id string, actionID int64, want string) store.BIOSAction {
	t.Helper()
	var got store.BIOSAction
	waitFor(t, "bios action "+want, func() bool {
		for _, a := range biosView(t, c, id).Actions {
			if a.ID == actionID {
				got = a
				return a.State == want
			}
		}
		return false
	})
	return got
}

func revealBIOS(t *testing.T, c *client, id int64) string {
	t.Helper()
	var out map[string]string
	if code := c.do("POST", "/api/v1/bios/passwords/"+itoa(id)+"/reveal", map[string]string{"reason": "service"}, &out); code != 200 {
		t.Fatalf("reveal: %d", code)
	}
	return out["password"]
}

func activePassword(v deviceBIOSView) *store.BIOSPassword {
	for i := range v.Passwords {
		if v.Passwords[i].State == "active" {
			return &v.Passwords[i]
		}
	}
	return nil
}

func TestBIOSPasswords(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-BIOS", false)
	fb := &fakeBIOS{vendor: "dell", firstOK: true, hold: make(chan struct{})}
	a.BIOS, a.BIOSRun = fb.collect, fb.run
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "PC-BIOS")

	waitFor(t, "bios report", func() bool { return biosView(t, admin, d.ID).Reported })
	v := biosView(t, admin, d.ID)
	var rep agentproto.BIOSReport
	_ = json.Unmarshal(v.Report, &rep)
	if rep.Interface != agentproto.BIOSInterfaceDell || rep.AdminPassword == nil || *rep.AdminPassword || len(rep.Settings) != 3 || v.HasActive ||
		v.Policy.Mode != "none" || !v.CanPasswords {
		t.Fatalf("view: %+v report %+v", v, rep)
	}
	var sum store.BIOSStats
	if code := admin.do("GET", "/api/v1/bios/summary", nil, &sum); code != 200 || sum.Devices != 1 || sum.Manageable != 1 || sum.Open != 1 {
		t.Errorf("summary: %d %+v", code, sum)
	}

	// Lock: a unique generated password.
	var act store.BIOSAction
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "lock"}, &act); code != 202 {
		t.Fatalf("lock: %d", code)
	}
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "unlock"}, nil); code != 409 {
		t.Errorf("second action while one is open: %d", code)
	}
	close(fb.hold)
	waitBIOSAction(t, admin, d.ID, act.ID, "completed")
	pw1, runs := fb.state()
	if len(runs) != 1 || runs[0].Action != agentproto.BIOSSetPassword || runs[0].Current != "" || len(pw1) != biosPasswordLen ||
		strings.Trim(pw1, biosAlphabet) != "" {
		t.Fatalf("lock run: %q %+v", pw1, runs)
	}
	waitFor(t, "locked report", func() bool {
		v = biosView(t, admin, d.ID)
		return v.HasActive && strings.Contains(string(v.Report), `"adminPassword":true`)
	})
	if strings.Contains(string(v.Report), pw1) {
		t.Fatal("report holds the password")
	}
	act1 := activePassword(v)
	if act1 == nil || act1.Source != "unique" || act1.Hostname != "PC-BIOS" {
		t.Fatalf("passwords: %+v", v.Passwords)
	}
	stored, err := e.st.BIOSPasswordByID(ctx, act1.ID)
	if err != nil || stored.Password() == pw1 || stored.Password() == "" {
		t.Fatalf("not sealed: %v", err)
	}
	if got := revealBIOS(t, admin, act1.ID); got != pw1 {
		t.Fatalf("reveal: %q want %q", got, pw1)
	}
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "lock"}, nil); code != 409 {
		t.Errorf("lock a locked device: %d", code)
	}

	// Rotate: from the active password to a new one.
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "rotate"}, &act); code != 202 {
		t.Fatalf("rotate: %d", code)
	}
	waitBIOSAction(t, admin, d.ID, act.ID, "completed")
	pw2, runs := fb.state()
	if pw2 == pw1 || runs[1].Current != pw1 || runs[1].New != pw2 {
		t.Fatalf("rotate run: %+v", runs[1])
	}
	v = biosView(t, admin, d.ID)
	if a2 := activePassword(v); a2 == nil || a2.ID == act1.ID || revealBIOS(t, admin, a2.ID) != pw2 {
		t.Fatalf("after rotate: %+v", v.Passwords)
	}

	// A refused change leaves the active password alone.
	fb.mu.Lock()
	fb.failNext = agentproto.BIOSCodeNotSupported
	fb.mu.Unlock()
	admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "rotate"}, &act)
	failed := waitBIOSAction(t, admin, d.ID, act.ID, "failed")
	if failed.Code != agentproto.BIOSCodeNotSupported {
		t.Errorf("code: %+v", failed)
	}
	v = biosView(t, admin, d.ID)
	if a2 := activePassword(v); a2 == nil || revealBIOS(t, admin, a2.ID) != pw2 {
		t.Fatalf("after failure: %+v", v.Passwords)
	}

	// Unlock removes it.
	admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "unlock"}, &act)
	waitBIOSAction(t, admin, d.ID, act.ID, "completed")
	if pw, runs := fb.state(); pw != "" || runs[len(runs)-1].Action != agentproto.BIOSClearPassword || runs[len(runs)-1].Current != pw2 {
		t.Fatalf("unlock: %q %+v", pw, runs[len(runs)-1])
	}
	waitFor(t, "open report", func() bool {
		v = biosView(t, admin, d.ID)
		return !v.HasActive && strings.Contains(string(v.Report), `"adminPassword":false`)
	})

	// Someone sets a password in the BIOS setup: FleetWarden does not know it.
	fb.set("Known1234")
	admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/refresh", nil, nil)
	waitFor(t, "unknown state", func() bool {
		var rows []store.BIOSRow
		admin.do("GET", "/api/v1/bios/devices?filter=unknown", nil, &rows)
		return len(rows) == 1
	})
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "rotate"}, nil); code != 409 {
		t.Errorf("rotate without a stored password: %d", code)
	}
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "takeover", "password": "bad,pw"}, nil); code != 400 {
		t.Errorf("bad takeover password: %d", code)
	}
	// A wrong password is refused by the BIOS.
	admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "takeover", "password": "Wrong1234"}, &act)
	if a := waitBIOSAction(t, admin, d.ID, act.ID, "failed"); a.Code != agentproto.BIOSCodeAccessDenied {
		t.Errorf("wrong takeover: %+v", a)
	}
	if v = biosView(t, admin, d.ID); v.HasActive {
		t.Fatal("a refused takeover became active")
	}
	admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "takeover", "password": "Known1234"}, &act)
	waitBIOSAction(t, admin, d.ID, act.ID, "completed")
	pw3, _ := fb.state()
	v = biosView(t, admin, d.ID)
	if a3 := activePassword(v); pw3 == "Known1234" || a3 == nil || a3.Source != "unique" || revealBIOS(t, admin, a3.ID) != pw3 {
		t.Fatalf("after takeover: %q %+v", pw3, v.Passwords)
	}

	// Group policy: one shared password, then open.
	if code := admin.do("PUT", "/api/v1/bios/policies/1", map[string]any{"mode": "shared"}, nil); code != 400 {
		t.Errorf("shared without a password: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/bios/policies/1", map[string]any{"mode": "shared", "sharedPassword": "Group-2026"}, nil); code != 200 {
		t.Fatalf("policy: %d", code)
	}
	e.srv.biosTick(ctx)
	waitFor(t, "shared password", func() bool { pw, _ := fb.state(); return pw == "Group-2026" })
	waitFor(t, "shared active", func() bool {
		a := activePassword(biosView(t, admin, d.ID))
		return a != nil && a.Source == "shared"
	})
	e.srv.biosTick(ctx) // in line now: nothing new
	if _, runs := fb.state(); len(runs) != 7 {
		t.Errorf("runs after a second tick: %d", len(runs))
	}
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "rotate"}, nil); code != 409 {
		t.Errorf("rotate onto the same shared password: %d", code)
	}
	admin.do("PUT", "/api/v1/bios/policies/1", map[string]any{"mode": "shared", "sharedPassword": "Group-2027"}, nil)
	e.srv.biosTick(ctx)
	waitFor(t, "new shared password", func() bool { pw, _ := fb.state(); return pw == "Group-2027" })
	waitFor(t, "new shared active", func() bool {
		a := activePassword(biosView(t, admin, d.ID))
		return a != nil && a.SharedVersion == 2
	})
	admin.do("PUT", "/api/v1/bios/policies/1", map[string]any{"mode": "open"}, nil)
	e.srv.biosTick(ctx)
	waitFor(t, "opened by policy", func() bool { pw, _ := fb.state(); return pw == "" })
	var pols []store.BIOSPolicy
	if code := admin.do("GET", "/api/v1/bios/policies", nil, &pols); code != 200 || len(pols) == 0 || pols[0].Mode != "open" || !pols[0].HasShared {
		t.Errorf("policies: %d %+v", code, pols)
	}
	if strings.Contains(jsonStr(pols), "Group-2027") {
		t.Fatal("policy list holds the shared password")
	}

	// Rights: read-only sees the state, not the passwords, and changes nothing.
	var created userWithPassword
	admin.do("POST", "/api/v1/users", createUserReq{Username: "viewer", Role: "readonly"}, &created)
	viewer := e.client()
	viewer.login("viewer", created.OneTimePassword)
	viewer.do("POST", "/api/v1/me/password", map[string]string{"current": created.OneTimePassword, "new": "another-secret-pass"}, nil)
	if vv := biosView(t, viewer, d.ID); vv.CanPasswords || len(vv.Passwords) != 0 {
		t.Errorf("viewer sees passwords: %+v", vv.Passwords)
	}
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/v1/devices/" + d.ID + "/bios/actions"}, {"GET", "/api/v1/bios/passwords"},
		{"POST", "/api/v1/bios/passwords/" + itoa(act1.ID) + "/reveal"}, {"PUT", "/api/v1/bios/policies/1"},
	} {
		if code := viewer.do(c.method, c.path, map[string]string{"action": "lock", "mode": "none"}, nil); code != 403 {
			t.Errorf("viewer %s %s: %d", c.method, c.path, code)
		}
	}
}

func TestBIOSLenovoFirstPassword(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "TP-01", false)
	fb := &fakeBIOS{vendor: "lenovo"}
	a.BIOS, a.BIOSRun = fb.collect, fb.run
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "TP-01")
	waitFor(t, "bios report", func() bool { return biosView(t, admin, d.ID).Reported })
	if code := admin.do("POST", "/api/v1/devices/"+d.ID+"/bios/actions", map[string]string{"action": "lock"}, nil); code != 400 {
		t.Errorf("lock a Lenovo: %d", code)
	}
	// A unique policy cannot set the first password either: nothing runs.
	admin.do("PUT", "/api/v1/bios/policies/1", map[string]any{"mode": "unique", "rotateDays": 90}, nil)
	e.srv.biosTick(ctx)
	time.Sleep(300 * time.Millisecond)
	if _, runs := fb.state(); len(runs) != 0 {
		t.Fatalf("runs: %+v", runs)
	}
}

func TestBIOSPolicyAction(t *testing.T) {
	now := time.Now()
	yes, no := true, false
	old := now.Add(-100 * 24 * time.Hour)
	for _, c := range []struct {
		d            store.BIOSPolicyDevice
		action, from string
	}{
		{store.BIOSPolicyDevice{Mode: "unique", Admin: &no, CanSetFirst: true}, "lock", "unique"},
		{store.BIOSPolicyDevice{Mode: "unique", Admin: &no}, "", ""},
		{store.BIOSPolicyDevice{Mode: "unique", Admin: nil, CanSetFirst: true}, "", ""},
		{store.BIOSPolicyDevice{Mode: "unique", Admin: &yes}, "", ""},
		{store.BIOSPolicyDevice{Mode: "unique", Admin: &yes, HasActive: true, ActiveSource: "shared"}, "rotate", "unique"},
		{store.BIOSPolicyDevice{Mode: "unique", Admin: &yes, HasActive: true, ActiveSource: "unique", RotateDays: 90, ActiveActivated: &old}, "rotate", "unique"},
		{store.BIOSPolicyDevice{Mode: "unique", Admin: &yes, HasActive: true, ActiveSource: "unique", RotateDays: 0, ActiveActivated: &old}, "", ""},
		{store.BIOSPolicyDevice{Mode: "shared", Admin: &yes, HasActive: true, ActiveSource: "shared", SharedVer: 2, ActiveSharedVer: 1}, "rotate", "shared"},
		{store.BIOSPolicyDevice{Mode: "shared", Admin: &yes, HasActive: true, ActiveSource: "shared", SharedVer: 2, ActiveSharedVer: 2}, "", ""},
		{store.BIOSPolicyDevice{Mode: "open", Admin: &yes, HasActive: true}, "unlock", ""},
		{store.BIOSPolicyDevice{Mode: "open", Admin: &yes}, "", ""},
	} {
		if a, f := biosPolicyAction(c.d, now); a != c.action || f != c.from {
			t.Errorf("%+v: %q %q, want %q %q", c.d, a, f, c.action, c.from)
		}
	}
}

// An action sent twice (the agent restarted before its answer arrived) that
// comes back refused may have run the first time: its new password stays
// and the outcome is unknown, and the policy leaves the device alone.
func TestBIOSResentActionUnknown(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-RESENT", true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var list deviceList
	admin.do("GET", "/api/v1/devices?search=PC-RESENT", nil, &list)
	id := list.Items[0].ID
	yes := true
	if err := e.st.SaveBIOS(ctx, store.BIOSUpdate{DeviceID: id, CollectedAt: time.Now(), Vendor: "dell", Interface: agentproto.BIOSInterfaceDell,
		Admin: &yes, CanSetFirst: true, Report: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	sealed := func(v string) string { s, _ := e.srv.box.Seal(v); return s }
	if _, err := e.st.ClaimBIOSPassword(ctx, id, store.NewBIOSPassword{Sealed: sealed("Old12345"), Source: "unique"}); err != nil {
		t.Fatal(err)
	}
	act, err := e.st.CreateBIOSAction(ctx, store.BIOSActionCreate{DeviceID: id, Action: "rotate", Trigger: "manual", RequestedBy: "t",
		New: &store.NewBIOSPassword{Sealed: sealed("New12345"), Source: "unique"}})
	if err != nil {
		t.Fatal(err)
	}
	e.st.MarkBIOSActionSent(ctx, act.ID)
	e.st.MarkBIOSActionSent(ctx, act.ID)
	got, done, err := e.st.FinishBIOSAction(ctx, id, act.ID, false, agentproto.BIOSCodeAccessDenied, "Access denied", nil)
	if err != nil || !done || got.State != "unknown" {
		t.Fatalf("finish: %v %v %+v", err, done, got)
	}
	np, _ := e.st.BIOSPasswordByID(ctx, *got.NewPasswordID)
	if np.State != "pending" {
		t.Errorf("new password: %s", np.State)
	}
	if a, _ := biosPolicyAction(store.BIOSPolicyDevice{Mode: "unique", Admin: &yes, HasActive: true, ActiveSource: "shared", HasPending: true}, time.Now()); a != "" {
		t.Errorf("policy acts on a device with a pending password: %q", a)
	}
}
