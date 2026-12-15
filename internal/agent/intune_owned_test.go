package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

func intuneConfig(owned ...string) agentproto.AgentConfig {
	return agentproto.AgentConfig{Modules: []string{"intune", "configurations"}, IntuneOwned: owned}
}

// TestIntuneOwnedPausesConfig: areas Intune owns are left alone (not set,
// not removed), the rest is applied; when ownership returns the agent
// enforces again.
func TestIntuneOwnedPausesConfig(t *testing.T) {
	be := newFakeConfig()
	a := testConfigAgent(t, be)
	defenderKey := `SOFTWARE\Policies\Microsoft\Windows Defender`
	policy := func(home, pua, mode string) agentproto.ConfigPolicy {
		return agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{
			{ID: 1, Revision: 1, Type: agentproto.ConfigBrowser, Browser: &agentproto.BrowserPolicy{Browsers: []string{"chrome"}, Homepage: home}},
			{ID: 2, Revision: 1, Type: agentproto.ConfigRegistry, Registry: &agentproto.RegistrySettings{Values: []agentproto.RegistryValue{
				{Hive: "HKLM", Key: defenderKey, Name: "PUAProtection", Type: "dword", Value: pua},
				{Hive: "HKLM", Key: `SOFTWARE\Contoso`, Name: "Mode", Type: "dword", Value: mode},
			}}},
			{ID: 3, Revision: 1, Type: agentproto.ConfigRegistry, Registry: &agentproto.RegistrySettings{Values: []agentproto.RegistryValue{
				{Hive: "HKLM", Key: defenderKey + `\Spynet`, Name: "SpynetReporting", Type: "dword", Value: "2"},
			}}},
		}}
	}
	a.setModules(intuneConfig())
	a.applyConfig(context.Background(), policy("https://old", "1", "1"), nil, nil)
	if v, _ := be.get("browser:chrome", "HomepageLocation"); v != `"https://old"` {
		t.Fatalf("homepage: %q", v)
	}

	a.setModules(intuneConfig(agentproto.AreaBrowsers, agentproto.AreaDefender))
	a.applyConfig(context.Background(), policy("https://new", "0", "2"), nil, nil)
	st := lastStatus(t, a)
	if v, _ := be.get("browser:chrome", "HomepageLocation"); v != `"https://old"` {
		t.Errorf("paused browser policy changed: %q", v)
	}
	if v, ok := be.get("HKLM:", defenderKey+`\\PUAProtection`); !ok || !strings.Contains(v, `"1"`) {
		t.Errorf("paused Defender value changed or removed: %q %v", v, ok)
	}
	if v, _ := be.get("HKLM:", `SOFTWARE\Contoso\\Mode`); !strings.Contains(v, `"2"`) {
		t.Errorf("other registry value not applied: %q", v)
	}
	if s := itemState(st, 1); s.State != agentproto.ConfigWaiting || !strings.Contains(s.Message, "Microsoft Intune manages browser policies") {
		t.Errorf("browser item: %+v", s)
	}
	if s := itemState(st, 2); s.State != agentproto.ConfigApplied || !strings.Contains(s.Message, "Microsoft Defender") {
		t.Errorf("mixed registry item: %+v", s)
	}
	if c1, c2 := itemState(st, 1).Code, itemState(st, 2).Code; c1 != "paused_intune:browsers" || c2 != "partly_paused_intune:defender" {
		t.Errorf("codes: %q %q", c1, c2)
	}
	if s := itemState(st, 3); s.State != agentproto.ConfigWaiting {
		t.Errorf("Defender-only item: %+v", s)
	}

	// Ownership back to FleetWarden: enforced again.
	a.setModules(intuneConfig())
	a.applyConfig(context.Background(), policy("https://new", "0", "2"), nil, nil)
	if v, _ := be.get("browser:chrome", "HomepageLocation"); v != `"https://new"` {
		t.Errorf("homepage after resume: %q", v)
	}
	if v, _ := be.get("HKLM:", defenderKey+`\\PUAProtection`); !strings.Contains(v, `"0"`) {
		t.Errorf("Defender after resume: %q", v)
	}

	// Without the module intune nothing is paused.
	a.setModules(agentproto.AgentConfig{Modules: []string{"configurations"}, IntuneOwned: []string{agentproto.AreaBrowsers}})
	if a.intuneOwns(agentproto.AreaBrowsers) {
		t.Error("owned while the module is off")
	}
}

func TestIntuneAreas(t *testing.T) {
	items := []agentproto.ConfigItem{
		{ID: 1, Type: agentproto.ConfigBitLocker, BitLocker: &agentproto.BitLockerSettings{EncryptOS: true}},
		{ID: 2, Type: agentproto.ConfigScript, Script: &agentproto.ScriptConfig{}},
		{ID: 3, Type: agentproto.ConfigRegistry, Registry: &agentproto.RegistrySettings{Values: []agentproto.RegistryValue{
			{Hive: "HKLM", Key: `\SOFTWARE\Policies\Microsoft\Windows Defender\Scan`, Name: "X"}}}},
	}
	if got := enforcedAreas(items, true); !slices.Equal(got, []string{"windowsUpdate", "bitlocker", "defender", "configurations"}) {
		t.Errorf("enforced: %v", got)
	}
	split := splitIntuneOwned(items, map[string]bool{agentproto.AreaBitLocker: true})
	if len(split.items) != 2 || split.paused[1] != agentproto.AreaBitLocker || len(split.keepRegistry) == 0 {
		t.Errorf("split: %+v", split)
	}
	owned := map[string]bool{agentproto.AreaConfigurations: true}
	for key, want := range map[string]bool{"registry:HKLM": false, "browser:edge": false, "power": true, "drives:S-1": true, SystemBitLocker: false} {
		if storePaused(key, owned) != want {
			t.Errorf("storePaused(%q) = %v", key, !want)
		}
	}
	for name, want := range map[string]string{"Update": "windowsUpdate", "BitLocker": "bitlocker", "Defender": "defender",
		"ADMX_MicrosoftDefenderAntivirus": "defender", "MdmFirewall": "firewall", "Browser": "browsers",
		"microsoft_edge~Policy~microsoft_edge": "browsers", "microsoft_edgev80diff~Policy~microsoft_edge": "browsers",
		"Chrome~Policy~googlechrome": "browsers", "DeviceLock": "configurations", "Power": "configurations",
		"LocalUsersAndGroups": "configurations", "RemoteDesktopServices": "configurations", "Storage": "configurations",
		// Areas FleetWarden does not configure (Intune writes some on every
		// enrolled PC): never a conflict.
		"Experience": "", "DeviceHealthMonitoring": "", "Accounts": "", "Privacy": "", "ConfigOperations": "",
		"Licensing": "", "Security": "", "System": "", "DeliveryOptimization": "", "": ""} {
		if got := mdmAreaOf(name); got != want {
			t.Errorf("mdmAreaOf(%q) = %q", name, got)
		}
	}
}

func TestEnrollError(t *testing.T) {
	for msg, want := range map[string][2]string{
		"":                                     {"", ""},
		"Auto MDM Enroll: Failed (0x82AA0008)": {"no_user", "no Entra user signed in yet: Auto MDM Enroll: Failed (0x82AA0008)"},
		"Auto MDM Enroll: Failed (Unknown Win32 Error code: 0x8018002b)": {"user_scope", "the user is outside the MDM user scope"},
		"Auto MDM Enroll: Failed (0x80180014)":                           {"enrollment_restricted", "an Intune enrollment restriction"},
		"Auto MDM Enroll: Failed (0x8018000a)":                           {"other_mdm", "the device is enrolled in another MDM"},
		"Auto MDM Enroll: Failed (0x80180026)":                           {"mdm_blocked", "MDM enrollment is blocked"},
		"Auto MDM Enroll: Failed (0x80070005)":                           {"enroll_failed", "Auto MDM Enroll: Failed (0x80070005)"},
	} {
		code, text := enrollError(msg)
		if code != want[0] || !strings.HasPrefix(text, want[1]) || !agentproto.ValidEnrollErrorCode(code) {
			t.Errorf("enrollError(%q) = %q, %q", msg, code, text)
		}
	}
	if _, text := enrollError("0x82aa0008 " + strings.Repeat("x", 400)); len(text) > 300 {
		t.Errorf("text not cut: %d", len(text))
	}
	for raw, want := range map[string]string{"Access denied": "wipe_access_denied", "Invalid class": "wipe_unavailable", "boom": "wipe_failed"} {
		if code, _ := intunePlainError(raw); code != want || !agentproto.ValidEnrollErrorCode(code) {
			t.Errorf("intunePlainError(%q) = %q", raw, code)
		}
	}
}

// TestEnrollStatusOffline: while offline only the newest status of a job is
// kept, and a status of another job never drops the final status of the
// first; a new session sends them in order.
func TestEnrollStatusOffline(t *testing.T) {
	a := &Agent{StateDir: t.TempDir()}
	a.init()
	a.emit(agentproto.TypePatchStatus, "scan 1")
	a.enrollStatus(7, agentproto.EnrollRunning, agentproto.EnrollStepPolicySet, "", "")
	a.enrollStatus(7, agentproto.EnrollRunning, agentproto.EnrollStepEnrolling, agentproto.EnrollErrNoUser, "no user")
	a.enrollStatus(7, agentproto.EnrollEnrolled, agentproto.EnrollStepEnrolled, "", "")
	a.enrollStatus(8, agentproto.EnrollError, "", agentproto.EnrollErrJobRunning, "another Intune enrollment runs on this device")
	a.emit(agentproto.TypePatchStatus, "scan 2")
	var got []agentproto.IntuneEnrollStatus
	var patches int
	a.attachPatchSession(func(typ string, v any) bool {
		switch typ {
		case agentproto.TypeIntuneEnrollStatus:
			got = append(got, v.(agentproto.IntuneEnrollStatus))
		case agentproto.TypePatchStatus:
			patches++
		}
		return true
	})
	if len(got) != 2 || got[0].JobID != 7 || got[0].Status != agentproto.EnrollEnrolled || got[0].ErrorCode != "" ||
		got[1].JobID != 8 || got[1].Status != agentproto.EnrollError || got[1].ErrorCode != agentproto.EnrollErrJobRunning {
		t.Errorf("sent after reconnect: %+v", got)
	}
	if patches != 1 {
		t.Errorf("patch statuses: %d, want only the newest", patches)
	}
}

func TestParseEnrollEvent(t *testing.T) {
	out := "Event[0]:\r\n  Log Name: Microsoft-Windows-DeviceManagement-Enterprise-Diagnostics-Provider/Admin\r\n" +
		"  Event ID: 76\r\n  Date: 2026-12-15T10:20:30.1230000Z\r\n  Level: Error\r\nDescription: \r\n" +
		"Auto MDM Enroll: Device Credential (0x0), Failed (Unknown Win32 Error code: 0x8018002b)\r\n\r\n"
	at, msg := parseEnrollEvent(out)
	if at.IsZero() || at.Minute() != 20 || !strings.Contains(msg, "0x8018002b") {
		t.Errorf("parsed %v %q", at, msg)
	}
}

// fakeIntune is an IntuneBackend: the device enrolls after a few polls
// (never with enrollAfter < 0). task/taskAt are the enrollment task and
// when it was created; startErr fails StartEnroll.
type fakeIntune struct {
	mu                       sync.Mutex
	joined                   bool
	polls, enrollAfter       int
	policy, started, stopped bool
	wiped                    bool
	task                     bool
	taskAt                   time.Time
	startErr                 error
}

func (f *fakeIntune) State(context.Context) (agentproto.MDMInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.started {
		f.polls++
	}
	return agentproto.MDMInfo{Enrolled: f.started && f.enrollAfter >= 0 && f.polls > f.enrollAfter, PolicyAreas: []string{"bitlocker"}}, nil
}
func (f *fakeIntune) EntraJoined(context.Context) bool { return f.joined }
func (f *fakeIntune) SetEnrollPolicy(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.policy = true
	return nil
}
func (f *fakeIntune) StartEnroll(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.task, f.taskAt = true, time.Now()
	if f.startErr != nil {
		return f.startErr
	}
	f.started = true
	return nil
}
func (f *fakeIntune) EnrollTask(context.Context) (bool, time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.task, f.taskAt
}
func (f *fakeIntune) StopEnroll(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped, f.task = true, false
	return nil
}
func (f *fakeIntune) ClearEnrollPolicy(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.policy = false
	return nil
}
func (f *fakeIntune) snapshot() (policy, task, stopped bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.policy, f.task, f.stopped
}
func (f *fakeIntune) LastEnrollError(context.Context, time.Time) string { return "no user signed in" }
func (f *fakeIntune) Wipe(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wiped = true
	return errors.New("Access denied")
}

// recordEnroll sends the agent's messages to a list; it returns the
// enrollment statuses sent so far, and a reset.
func recordEnroll(a *Agent) (func() []agentproto.IntuneEnrollStatus, func()) {
	var mu sync.Mutex
	var out []agentproto.IntuneEnrollStatus
	a.patch.mu.Lock()
	a.patch.sendFn = func(typ string, v any) bool {
		if typ == agentproto.TypeIntuneEnrollStatus {
			mu.Lock()
			out = append(out, v.(agentproto.IntuneEnrollStatus))
			mu.Unlock()
		}
		return true
	}
	a.patch.mu.Unlock()
	get := func() []agentproto.IntuneEnrollStatus {
		mu.Lock()
		defer mu.Unlock()
		return append([]agentproto.IntuneEnrollStatus(nil), out...)
	}
	reset := func() {
		mu.Lock()
		out = nil
		mu.Unlock()
	}
	return get, reset
}

func TestIntuneEnrollJobs(t *testing.T) {
	f := &fakeIntune{joined: true, enrollAfter: 2}
	a := &Agent{StateDir: t.TempDir(), Intune: f, Minute: 5 * time.Millisecond}
	a.init()
	enrollStatuses, reset := recordEnroll(a)
	a.setModules(intuneConfig())
	env, _ := agentproto.NewEnvelope(agentproto.TypeIntuneEnroll, "", 1, agentproto.IntuneEnroll{JobID: 7, Method: agentproto.EnrollMDM})
	a.handleIntuneEnroll(env)
	deadline := time.Now().Add(5 * time.Second)
	for a.intuneJobRunning.Load() != 0 || len(enrollStatuses()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the job did not end")
		}
		time.Sleep(5 * time.Millisecond)
	}
	got := enrollStatuses()
	last := got[len(got)-1]
	if last.JobID != 7 || last.Status != agentproto.EnrollEnrolled || !f.policy || !f.stopped {
		t.Fatalf("statuses %+v, fake %+v", got, f)
	}
	steps := []string{}
	for _, s := range got {
		steps = append(steps, s.Step)
	}
	if !slices.Contains(steps, agentproto.EnrollStepPolicySet) || !slices.Contains(steps, agentproto.EnrollStepEnrolling) {
		t.Errorf("steps: %v", steps)
	}

	// The MDM state goes into the inventory with the areas FleetWarden
	// configures.
	if m := a.mdmReport(context.Background(), agentproto.Inventory{}); m == nil || !m.Enrolled || len(m.PolicyAreas) != 1 {
		t.Errorf("mdm report: %+v", m)
	}

	// Autopilot reset: the step is reported before the wipe; its error in
	// plain words.
	reset()
	env, _ = agentproto.NewEnvelope(agentproto.TypeIntuneEnroll, "", 2, agentproto.IntuneEnroll{JobID: 8, Method: agentproto.EnrollAutopilotReset})
	a.handleIntuneEnroll(env)
	deadline = time.Now().Add(5 * time.Second)
	for len(enrollStatuses()) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("no reset status")
		}
		time.Sleep(5 * time.Millisecond)
	}
	got = enrollStatuses()
	if got[0].Step != agentproto.EnrollStepWiping || got[1].Status != agentproto.EnrollError || !strings.Contains(got[1].Error, "SYSTEM") ||
		got[1].ErrorCode != agentproto.EnrollErrWipeDenied || !f.wiped {
		t.Errorf("reset statuses: %+v", got)
	}

	// Not joined to Entra: error at once.
	f2 := &fakeIntune{}
	b := &Agent{StateDir: t.TempDir(), Intune: f2, Minute: 5 * time.Millisecond}
	b.init()
	bStatuses, _ := recordEnroll(b)
	b.runMDMEnroll(context.Background(), f2, 9)
	if s := bStatuses(); len(s) != 1 || s[0].Status != agentproto.EnrollError || s[0].ErrorCode != agentproto.EnrollErrNotEntraJoined || f2.policy {
		t.Errorf("not joined: %+v", s)
	}
}

// recPatches records the patch settings it is given.
type recPatches struct {
	stepPatches
	mu  sync.Mutex
	got []agentproto.PatchConfig
}

func (r *recPatches) Configure(c agentproto.PatchConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, c)
	return nil
}

func TestIntuneOwnsWindowsUpdate(t *testing.T) {
	p := &recPatches{}
	a := &Agent{StateDir: t.TempDir(), Patches: p, Drivers: nopDrivers{}}
	a.init()
	a.setModules(intuneConfig(agentproto.AreaWindowsUpdate))
	env, _ := agentproto.NewEnvelope(agentproto.TypePatchConfig, "", 1, agentproto.PatchConfig{Managed: true})
	a.handlePatchConfig(env)
	p.mu.Lock()
	if len(p.got) != 1 || p.got[0].Managed {
		t.Errorf("Windows Update not handed back: %+v", p.got)
	}
	p.mu.Unlock()
	// Ownership returns: the stored settings are applied again.
	a.setModules(intuneConfig())
	deadline := time.Now().Add(5 * time.Second)
	for {
		p.mu.Lock()
		n := len(p.got)
		ok := n == 2 && p.got[1].Managed
		p.mu.Unlock()
		if ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not taken over again")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestIntuneEnrollCleanup: an enrollment task no job follows is removed
// with the policy once older than a day, after an enrolled device only the
// task; a job that ends in an error removes both.
func TestIntuneEnrollCleanup(t *testing.T) {
	newAgent := func(f *fakeIntune) *Agent {
		a := &Agent{StateDir: t.TempDir(), Intune: f, Minute: time.Millisecond}
		a.init()
		recordEnroll(a)
		a.setModules(intuneConfig())
		return a
	}
	report := func(a *Agent) { a.mdmReport(context.Background(), agentproto.Inventory{}) }

	// A young task without a job stays (the agent may have restarted mid-job).
	f := &fakeIntune{policy: true, task: true, taskAt: time.Now().Add(-time.Hour), enrollAfter: -1}
	a := newAgent(f)
	report(a)
	if policy, task, _ := f.snapshot(); !policy || !task {
		t.Errorf("young task removed: policy %v task %v", policy, task)
	}
	// Of unknown age: stays too.
	f.mu.Lock()
	f.taskAt = time.Time{}
	f.mu.Unlock()
	report(a)
	if _, task, _ := f.snapshot(); !task {
		t.Error("task of unknown age removed")
	}
	// Older than a day: task and policy go.
	f.mu.Lock()
	f.taskAt = time.Now().Add(-25 * time.Hour)
	f.mu.Unlock()
	report(a)
	if policy, task, _ := f.snapshot(); policy || task {
		t.Errorf("old task kept: policy %v task %v", policy, task)
	}
	// A job running: its own task is left alone.
	f = &fakeIntune{policy: true, task: true, taskAt: time.Now().Add(-25 * time.Hour), enrollAfter: -1}
	a = newAgent(f)
	a.intuneJobRunning.Store(1)
	report(a)
	if policy, task, _ := f.snapshot(); !policy || !task {
		t.Errorf("task of a running job removed: policy %v task %v", policy, task)
	}
	// Enrolled: the task goes, the policy stays (as the Group Policy's).
	f = &fakeIntune{task: true, taskAt: time.Now(), started: true}
	a = newAgent(f)
	f.SetEnrollPolicy(context.Background())
	report(a)
	if policy, task, _ := f.snapshot(); !policy || task {
		t.Errorf("enrolled: policy %v task %v", policy, task)
	}

	// The job cannot start the task: error, task and policy removed.
	f = &fakeIntune{joined: true, startErr: errors.New("access denied")}
	a = newAgent(f)
	a.runMDMEnroll(context.Background(), f, 11)
	if policy, task, stopped := f.snapshot(); policy || task || !stopped {
		t.Errorf("start error: policy %v task %v stopped %v", policy, task, stopped)
	}
	// The device never enrolls: after the wait, error, task and policy
	// removed.
	f = &fakeIntune{joined: true, enrollAfter: -1}
	a = newAgent(f)
	statuses, _ := recordEnroll(a)
	a.runMDMEnroll(context.Background(), f, 12)
	got := statuses()
	if len(got) == 0 || got[len(got)-1].Status != agentproto.EnrollError {
		t.Fatalf("timeout statuses: %+v", got)
	}
	if policy, task, stopped := f.snapshot(); policy || task || !stopped {
		t.Errorf("timeout: policy %v task %v stopped %v", policy, task, stopped)
	}
}
