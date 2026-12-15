package agent

// Enrollment in Microsoft Intune (part 3) and the MDM state of the device.
//
//   - mdm: for a device joined to Microsoft Entra but not enrolled in MDM.
//     The agent sets the automatic MDM enrollment policy the Group Policy
//     "Enable automatic MDM enrollment using default Microsoft Entra
//     credentials" sets (user credential) and starts deviceenroller.exe the
//     way that policy does: a scheduled task, running as SYSTEM every five
//     minutes, until the device is enrolled (it needs a signed-in user with
//     an Intune licence; why not the device credential: intune_windows.go). Progress comes from the Enrollments registry and
//     the DeviceManagement-Enterprise-Diagnostics-Provider/Admin event log.
//   - autopilot-reset: resets Windows through the MDM WMI bridge
//     (MDM_RemoteWipe.doWipeMethod); the device boots into OOBE, where
//     Autopilot takes over. The reset removes the agent too.
//
// The platform work is behind IntuneBackend (intune_windows.go); other
// systems have none.

import (
	"bufio"
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

const (
	intuneEnrollWait  = 24 * 60 // minutes the agent follows an mdm enrollment
	intuneStateTime   = 30 * time.Second
	intuneWipeTimeout = 2 * time.Minute
	// intuneTaskMaxAge is the age after which an enrollment task no job
	// follows is removed, with the enrollment policy (the job's limit).
	intuneTaskMaxAge = intuneEnrollWait * time.Minute
	// mdmProvider is the ProviderID of an Intune enrollment.
	mdmProvider = "MS DM Server"
)

// IntuneBackend enrolls the device in Intune and reads its MDM state.
// Tests replace it.
type IntuneBackend interface {
	// State reads the MDM enrollment and the policy areas with MDM
	// policies (Enforced is filled in by the agent).
	State(ctx context.Context) (agentproto.MDMInfo, error)
	// EntraJoined reports whether the device is joined to Microsoft Entra.
	EntraJoined(ctx context.Context) bool
	// SetEnrollPolicy sets the automatic MDM enrollment policy.
	SetEnrollPolicy(ctx context.Context) error
	// StartEnroll creates and runs the enrollment task.
	StartEnroll(ctx context.Context) error
	// EnrollTask reports whether the agent's enrollment task is there and
	// when it was created (zero when that cannot be read).
	EnrollTask(ctx context.Context) (exists bool, created time.Time)
	// StopEnroll removes the enrollment task.
	StopEnroll(ctx context.Context) error
	// ClearEnrollPolicy removes the values SetEnrollPolicy set.
	ClearEnrollPolicy(ctx context.Context) error
	// LastEnrollError returns the newest automatic enrollment failure
	// logged after since, in plain words; "" for none.
	LastEnrollError(ctx context.Context, since time.Time) string
	// Wipe resets Windows and keeps nothing.
	Wipe(ctx context.Context) error
}

func (a *Agent) intuneBackend() IntuneBackend {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.Intune == nil {
		a.Intune = newPlatformIntuneBackend()
	}
	return a.Intune
}

// mdmReport returns the MDM state for the inventory, nil while the module
// intune is off or where there is no backend.
func (a *Agent) mdmReport(ctx context.Context, inv agentproto.Inventory) *agentproto.MDMInfo {
	be := a.intuneBackend()
	if be == nil || !a.intuneOn() || inv.OS.Kind == "hypervisor" {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, intuneStateTime)
	defer cancel()
	st, err := be.State(cctx)
	if err != nil {
		a.Log.Debug("reading the MDM state", "err", err)
		return nil
	}
	if a.intuneJobRunning.Load() == 0 {
		a.cleanupEnrollTask(cctx, be, st.Enrolled)
	}
	st.Enforced = enforcedAreas(a.loadConfigPolicy().Items, a.patchConfig().Managed && configGOOS == "windows")
	return &st
}

// cleanupEnrollTask removes an enrollment task no job follows (an agent
// restart cut the job short): once the device is enrolled (the policy stays,
// as the Group Policy would leave it), or with the enrollment policy when the
// task is older than intuneTaskMaxAge, so a PC that never enrolls does not
// run deviceenroller.exe every five minutes for ever.
func (a *Agent) cleanupEnrollTask(ctx context.Context, be IntuneBackend, enrolled bool) {
	exists, created := be.EnrollTask(ctx)
	switch {
	case !exists:
	case enrolled:
		if err := be.StopEnroll(ctx); err != nil {
			a.Log.Warn("removing the MDM enrollment task", "err", err)
		}
	case !created.IsZero() && time.Since(created) > intuneTaskMaxAge:
		a.Log.Info("intune: removing an MDM enrollment task older than a day", "created", created)
		a.stopEnroll(ctx, be, true)
	}
}

// stopEnroll removes the enrollment task and, with policy, the enrollment
// policy values (after an error or a timeout: nothing should try to enroll
// the device any more).
func (a *Agent) stopEnroll(ctx context.Context, be IntuneBackend, policy bool) {
	if err := be.StopEnroll(ctx); err != nil {
		a.Log.Warn("removing the MDM enrollment task", "err", err)
	}
	if policy {
		if err := be.ClearEnrollPolicy(ctx); err != nil {
			a.Log.Warn("removing the MDM enrollment policy", "err", err)
		}
	}
}

// intuneOwnershipChanged applies a new set of areas Intune owns: the
// configurations run again and Windows Update is handed back or taken over.
func (a *Agent) intuneOwnershipChanged() {
	a.wakeConfig()
	a.patch.mu.Lock()
	cfg, set := a.patch.cfg, a.patch.cfgSet
	a.patch.mu.Unlock()
	if set {
		go a.configurePatches(cfg)
	}
}

// handleIntuneEnroll starts an enrollment job. One job runs at a time; a
// second one is answered with an error.
func (a *Agent) handleIntuneEnroll(e *agentproto.Envelope) {
	var job agentproto.IntuneEnroll
	if err := e.Decode(&job); err != nil || job.JobID <= 0 {
		return
	}
	fail := func(code, msg string) { a.enrollStatus(job.JobID, agentproto.EnrollError, "", code, msg) }
	be := a.intuneBackend()
	if be == nil {
		fail(agentproto.EnrollErrUnsupported, "enrollment in Intune is only available on Windows")
		return
	}
	if !a.intuneJobRunning.CompareAndSwap(0, job.JobID) {
		fail(agentproto.EnrollErrJobRunning, "another Intune enrollment runs on this device")
		return
	}
	go func() {
		defer a.intuneJobRunning.Store(0)
		switch job.Method {
		case agentproto.EnrollMDM:
			a.runMDMEnroll(a.runCtx(), be, job.JobID)
		case agentproto.EnrollAutopilotReset:
			a.runAutopilotReset(a.runCtx(), be, job.JobID)
		default:
			fail(agentproto.EnrollErrUnknownMethod, "unknown enrollment method")
		}
	}()
}

// enrollStatus reports the progress of a job. While offline only the newest
// status of each job is kept, so the final status of a job is never dropped
// for a status of another job (emitKeyed).
func (a *Agent) enrollStatus(id int64, status, step, code, msg string) {
	a.emitKeyed(agentproto.TypeIntuneEnrollStatus, strconv.FormatInt(id, 10),
		agentproto.IntuneEnrollStatus{JobID: id, Status: status, Step: step, Error: msg, ErrorCode: code})
}

// runMDMEnroll sets the policy, starts the task and follows the enrollment
// for up to a day.
func (a *Agent) runMDMEnroll(ctx context.Context, be IntuneBackend, id int64) {
	started := time.Now()
	state := func() agentproto.MDMInfo {
		cctx, cancel := context.WithTimeout(ctx, intuneStateTime)
		defer cancel()
		st, _ := be.State(cctx)
		return st
	}
	if state().Enrolled {
		a.enrollStatus(id, agentproto.EnrollEnrolled, agentproto.EnrollStepEnrolled, "", "")
		return
	}
	cctx, cancel := context.WithTimeout(ctx, intuneStateTime)
	joined := be.EntraJoined(cctx)
	cancel()
	if !joined {
		a.enrollStatus(id, agentproto.EnrollError, "", agentproto.EnrollErrNotEntraJoined, "the device is not joined to Microsoft Entra ID")
		return
	}
	// stop removes the task, and the policy too when the job ends in an
	// error.
	stop := func(policy bool) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		a.stopEnroll(cctx, be, policy)
	}
	cctx, cancel = context.WithTimeout(ctx, time.Minute)
	err := be.SetEnrollPolicy(cctx)
	cancel()
	if err != nil {
		stop(true) // a value may have been written
		a.enrollStatus(id, agentproto.EnrollError, agentproto.EnrollStepPolicySet, agentproto.EnrollErrPolicy,
			"could not set the MDM enrollment policy: "+err.Error())
		return
	}
	a.enrollStatus(id, agentproto.EnrollRunning, agentproto.EnrollStepPolicySet, "", "")
	cctx, cancel = context.WithTimeout(ctx, time.Minute)
	err = be.StartEnroll(cctx)
	cancel()
	if err != nil {
		stop(true) // the task may have been created without running
		a.enrollStatus(id, agentproto.EnrollError, agentproto.EnrollStepPolicySet, agentproto.EnrollErrStart,
			"could not start the MDM enrollment: "+err.Error())
		return
	}
	a.enrollStatus(id, agentproto.EnrollRunning, agentproto.EnrollStepEnrolling, "", "")
	a.Log.Info("intune: MDM enrollment started", "job", id)
	lastErr, lastCode := "", ""
	t := time.NewTicker(a.minute())
	defer t.Stop()
	for i := 0; i < intuneEnrollWait; i++ {
		select {
		case <-ctx.Done():
			return // the task keeps going; mdmReport cleans up after a restart (cleanupEnrollTask)
		case <-t.C:
		}
		if state().Enrolled {
			stop(false)
			a.enrollStatus(id, agentproto.EnrollEnrolled, agentproto.EnrollStepEnrolled, "", "")
			a.Log.Info("intune: MDM enrollment done", "job", id)
			a.requestInventory()
			return
		}
		cctx, cancel := context.WithTimeout(ctx, intuneStateTime)
		code, msg := enrollError(be.LastEnrollError(cctx, started))
		cancel()
		if msg != "" && msg != lastErr {
			lastErr, lastCode = msg, code
			a.enrollStatus(id, agentproto.EnrollRunning, agentproto.EnrollStepEnrolling, code, msg)
		}
	}
	stop(true)
	msg := "the device did not enroll within 24 hours"
	if lastErr != "" {
		msg += ": " + lastErr
	}
	// The code says why it did not enroll where the event log told us.
	if lastCode == "" {
		lastCode = agentproto.EnrollErrAgentTimeout
	}
	a.enrollStatus(id, agentproto.EnrollError, agentproto.EnrollStepEnrolling, lastCode, msg)
}

// runAutopilotReset reports the step first (the wipe ends the agent), then
// resets Windows.
func (a *Agent) runAutopilotReset(ctx context.Context, be IntuneBackend, id int64) {
	a.enrollStatus(id, agentproto.EnrollRunning, agentproto.EnrollStepWiping, "", "")
	a.Log.Warn("intune: resetting Windows for Autopilot", "job", id)
	// Give the status message a moment to leave.
	select {
	case <-ctx.Done():
		return
	case <-time.After(a.minute() / 12):
	}
	cctx, cancel := context.WithTimeout(ctx, intuneWipeTimeout)
	defer cancel()
	if err := be.Wipe(cctx); err != nil {
		code, msg := intunePlainError(err.Error())
		a.enrollStatus(id, agentproto.EnrollError, agentproto.EnrollStepWiping, code, msg)
	}
}

// intunePlainError turns a WMI bridge error into a code and plain words.
func intunePlainError(raw string) (code, msg string) {
	l := strings.ToLower(raw)
	switch {
	case strings.Contains(l, "access denied") || strings.Contains(l, "0x80041003") || strings.Contains(l, "0x80070005"):
		return agentproto.EnrollErrWipeDenied, "access denied: the agent must run as SYSTEM to reset Windows"
	case strings.Contains(l, "invalid namespace") || strings.Contains(l, "invalid class") || strings.Contains(l, "0x8004100e") ||
		strings.Contains(l, "0x80041010") || strings.Contains(l, "not found"):
		return agentproto.EnrollErrWipeUnavailable, "MDM bridge unavailable: this Windows edition does not offer a remote reset"
	}
	raw = strings.TrimSpace(raw)
	if len(raw) > 200 {
		raw = raw[:200]
	}
	return agentproto.EnrollErrWipeFailed, "could not reset Windows: " + raw
}

// enrollError turns an automatic enrollment failure (event 76, as
// LastEnrollError returns it) into a code and the event text with the usual
// causes in plain words in front; "", "" for none.
func enrollError(msg string) (code, text string) {
	if msg == "" {
		return "", ""
	}
	l := strings.ToLower(msg)
	hint := ""
	switch {
	case strings.Contains(l, "0x82aa0008"):
		code, hint = agentproto.EnrollErrNoUser, "no Entra user signed in yet"
	case strings.Contains(l, "0x8018002b"):
		code, hint = agentproto.EnrollErrUserScope, "the user is outside the MDM user scope or has a UPN that is not verified"
	case strings.Contains(l, "0x80180014"):
		code, hint = agentproto.EnrollErrRestricted, "an Intune enrollment restriction blocks this device"
	case strings.Contains(l, "0x8018000a"):
		code, hint = agentproto.EnrollErrOtherMDM, "the device is enrolled in another MDM"
	case strings.Contains(l, "0x80180026"):
		code, hint = agentproto.EnrollErrBlocked, "MDM enrollment is blocked on this device (policy or Intune PC agent)"
	default:
		return agentproto.EnrollErrFailed, msg
	}
	text = hint + ": " + msg
	if len(text) > 300 {
		text = text[:300]
	}
	return code, text
}

// mdmAreas maps the PolicyManager areas (subkeys of
// PolicyManager\current\device, lower case) to the FleetWarden policy area
// they overlap. Only areas FleetWarden also configures are listed: every
// other area (Intune writes many on any enrolled PC, e.g. Experience,
// DeviceHealthMonitoring, Accounts, Privacy, ConfigOperations) is ignored,
// so it cannot show a conflict. Names are those of the Policy CSP
// (learn.microsoft.com, "Policy CSP"); ingested ADMX areas
// ("<app>~Policy~<category>") are matched by prefix in mdmAreaOf.
var mdmAreas = map[string]string{
	// Windows Update (patch policy).
	"update": agentproto.AreaWindowsUpdate,
	// BitLocker (the BitLocker CSP keeps its policies here too).
	"bitlocker": agentproto.AreaBitLocker,
	// Microsoft Defender Antivirus (Defender values of registry
	// configurations).
	"defender":                        agentproto.AreaDefender,
	"admx_microsoftdefenderantivirus": agentproto.AreaDefender,
	// Windows Firewall (the Firewall CSP itself lives under mdmFirewallKey).
	"firewall": agentproto.AreaFirewall,
	// Legacy Microsoft Edge.
	"browser": agentproto.AreaBrowsers,
	// The other configuration types, by type:
	"devicelock":            agentproto.AreaConfigurations, // desktop: screen lock
	"personalization":       agentproto.AreaConfigurations, // desktop: wallpaper, lock screen image
	"power":                 agentproto.AreaConfigurations, // power
	"localusersandgroups":   agentproto.AreaConfigurations, // admins: local groups
	"restrictedgroups":      agentproto.AreaConfigurations, // admins: local groups
	"printers":              agentproto.AreaConfigurations, // printers
	"deviceinstallation":    agentproto.AreaConfigurations, // device control
	"storage":               agentproto.AreaConfigurations, // device control: removable storage
	"autoplay":              agentproto.AreaConfigurations, // device control: autorun
	"start":                 agentproto.AreaConfigurations, // workstation: taskbar, Start
	"search":                agentproto.AreaConfigurations, // workstation: taskbar search
	"newsandinterests":      agentproto.AreaConfigurations, // workstation: widgets
	"windowsai":             agentproto.AreaConfigurations, // workstation: Copilot
	"fileexplorer":          agentproto.AreaConfigurations, // workstation: Explorer
	"remotedesktopservices": agentproto.AreaConfigurations, // Remote Desktop
	"remotedesktop":         agentproto.AreaConfigurations, // Remote Desktop
}

// mdmBrowserPrefixes are the ingested ADMX areas of the browsers
// (Edge "microsoft_edge~Policy~...", Chrome, Firefox).
var mdmBrowserPrefixes = []string{"microsoft_edge", "chrome", "googlechrome", "firefox", "mozilla"}

// mdmAreaOf maps a PolicyManager area (a subkey of
// PolicyManager\current\device) to a FleetWarden policy area; "" for an
// area FleetWarden does not configure.
func mdmAreaOf(name string) string {
	l := strings.ToLower(name)
	if a, ok := mdmAreas[l]; ok {
		return a
	}
	if strings.HasPrefix(l, "mdmfirewall") {
		return agentproto.AreaFirewall
	}
	for _, p := range mdmBrowserPrefixes {
		if strings.HasPrefix(l, p) {
			return agentproto.AreaBrowsers
		}
	}
	return ""
}

// mdmMetaValue reports whether a PolicyManager value is bookkeeping next to
// a policy rather than a policy.
func mdmMetaValue(name string) bool {
	return strings.HasSuffix(name, "_ProviderSet") || strings.HasSuffix(name, "_WinningProvider") || strings.HasSuffix(name, "_LastWrite")
}

// parseEnrollEvent reads the newest event of "wevtutil qe ... /f:text":
// its time and its description.
func parseEnrollEvent(out string) (time.Time, string) {
	var at time.Time
	var desc []string
	inDesc := false
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		trimmed := strings.TrimSpace(line)
		if inDesc {
			if strings.HasPrefix(trimmed, "Event[") {
				break // the next event
			}
			if trimmed != "" {
				desc = append(desc, trimmed)
			}
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "Date:"):
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(strings.TrimPrefix(trimmed, "Date:"))); err == nil {
				at = t
			}
		case strings.HasPrefix(trimmed, "Description:"):
			inDesc = true
			if rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "Description:")); rest != "" {
				desc = append(desc, rest)
			}
		}
	}
	msg := strings.Join(desc, " ")
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return at, msg
}
