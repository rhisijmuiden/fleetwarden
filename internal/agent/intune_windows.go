//go:build windows

package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

const (
	// The Group Policy "Enable automatic MDM enrollment using default
	// Microsoft Entra credentials" writes these values.
	mdmPolicyKey = `SOFTWARE\Policies\Microsoft\Windows\CurrentVersion\MDM`
	// Enrollments holds one subkey per MDM enrollment.
	enrollmentsKey = `SOFTWARE\Microsoft\Enrollments`
	// PolicyManager holds the MDM policies in force, one subkey per area.
	policyManagerKey = `SOFTWARE\Microsoft\PolicyManager\current\device`
	// The Firewall CSP keeps its MDM policy here, apart from PolicyManager.
	mdmFirewallKey = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy\Mdm`
	// enrollTaskName is the scheduled task the agent creates.
	enrollTaskName = `\FleetWarden\Intune MDM enrollment`
	enrollEventLog = "Microsoft-Windows-DeviceManagement-Enterprise-Diagnostics-Provider/Admin"
)

type winIntune struct{}

func newPlatformIntuneBackend() IntuneBackend { return winIntune{} }

// run starts a program from System32 with fixed arguments; no shell.
func runSystem32(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, system32(name), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.CombinedOutput()
}

func (winIntune) State(context.Context) (agentproto.MDMInfo, error) {
	var info agentproto.MDMInfo
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, enrollmentsKey, registry.ENUMERATE_SUB_KEYS|registry.WOW64_64KEY); err == nil {
		names, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, n := range names {
			if !guidLineRE.MatchString(n) {
				continue
			}
			e, err := registry.OpenKey(registry.LOCAL_MACHINE, enrollmentsKey+`\`+n, registry.QUERY_VALUE|registry.WOW64_64KEY)
			if err != nil {
				continue
			}
			provider := regString(e, "ProviderID")
			state, _, serr := e.GetIntegerValue("EnrollmentState")
			if provider == mdmProvider && (serr != nil || state == 1) {
				info.Enrolled, info.Provider, info.UPN = true, provider, regString(e, "UPN")
				// Windows stores no enrollment time. The last write of the
				// enrollment key is the closest there is: it is set at the
				// enrollment and only moves when Windows rewrites the
				// enrollment (EnrollmentState), so it is an approximation.
				if st, err := e.Stat(); err == nil {
					t := st.ModTime().UTC()
					info.EnrolledAt = &t
				}
			}
			e.Close()
			if info.Enrolled {
				break
			}
		}
	}
	areas := map[string]bool{}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, policyManagerKey, registry.ENUMERATE_SUB_KEYS|registry.WOW64_64KEY); err == nil {
		names, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, n := range names {
			area := mdmAreaOf(n)
			if area == "" || areas[area] {
				continue // not an area FleetWarden configures, or known already
			}
			a, err := registry.OpenKey(registry.LOCAL_MACHINE, policyManagerKey+`\`+n, registry.QUERY_VALUE|registry.WOW64_64KEY)
			if err != nil {
				continue
			}
			values, _ := a.ReadValueNames(-1)
			a.Close()
			if slices.ContainsFunc(values, func(v string) bool { return !mdmMetaValue(v) }) {
				areas[area] = true
			}
		}
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, mdmFirewallKey, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS); err == nil {
		values, _ := k.ReadValueNames(-1)
		subs, _ := k.ReadSubKeyNames(-1)
		k.Close()
		if len(values) > 0 || len(subs) > 0 {
			areas[agentproto.AreaFirewall] = true
		}
	}
	for _, a := range agentproto.IntuneAreas {
		if areas[a] {
			info.PolicyAreas = append(info.PolicyAreas, a)
		}
	}
	return info, nil
}

func (winIntune) EntraJoined(ctx context.Context) bool { return dsregDeviceID(ctx) != "" }

// Automatic MDM enrollment of an Entra joined PC without Group Policy.
//
// The Group Policy "Enable automatic MDM enrollment using default Microsoft
// Entra credentials" (MDM.admx, MDM_JoinMDM) writes AutoEnrollMDM=1 and
// UseAADCredentialType under mdmPolicyKey: 1 = User Credential, 2 = Device
// Credential (the enum of MDM.admx, Windows 10 1903 and later). Windows then
// creates a task in Microsoft\Windows\EnterpriseMgmt that runs every five
// minutes for a day (learn.microsoft.com, "Enroll a Windows device
// automatically using Group Policy"). That task runs, as SYSTEM:
//
//   - User Credential:   %windir%\system32\deviceenroller.exe /c /AutoEnrollMDM
//   - Device Credential: %windir%\system32\deviceenroller.exe /c /AutoEnrollMDMUsingAADDeviceCredential
//
// (community sources: call4cloud.nl, maximerastello.com, brookspeppin.com;
// Microsoft does not document the action).
//
// We use the user credential, from SYSTEM, as the policy does by default:
//   - Microsoft supports the device credential for Intune only with
//     co-management or Azure Virtual Desktop multi-session host pools, "because
//     the Intune subscription is user centric"; on an ordinary PC it fails or
//     makes a userless enrollment, so there is no point in trying it first.
//   - From SYSTEM, deviceenroller impersonates the signed-in Entra user. With
//     no user signed in it logs event 76 with 0x82aa0008 (impersonation
//     failure) and the five-minute task tries again; the user needs an
//     Intune licence and must be in the MDM user scope.
//
// Neither the task nor its action has a variable part.
const (
	enrollCredentialUser = 1 // UseAADCredentialType: User Credential
	enrollTaskAction     = `%windir%\system32\deviceenroller.exe /c /AutoEnrollMDM`
)

// SetEnrollPolicy sets AutoEnrollMDM=1 and UseAADCredentialType=1 (user
// credential), as the Group Policy does.
func (winIntune) SetEnrollPolicy(context.Context) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, mdmPolicyKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetDWordValue("AutoEnrollMDM", 1); err != nil {
		return err
	}
	return k.SetDWordValue("UseAADCredentialType", enrollCredentialUser)
}

// StartEnroll creates the task the Group Policy would create (as SYSTEM,
// every five minutes, the fixed action enrollTaskAction; Task Scheduler
// expands %windir%) and runs it now.
func (winIntune) StartEnroll(ctx context.Context) error {
	out, err := runSystem32(ctx, "schtasks.exe", "/Create", "/F", "/TN", enrollTaskName, "/SC", "MINUTE", "/MO", "5",
		"/RU", "SYSTEM", "/RL", "HIGHEST", "/TR", enrollTaskAction)
	if err != nil {
		return fmt.Errorf("schtasks: %s", strings.TrimSpace(string(out)))
	}
	if out, err := runSystem32(ctx, "schtasks.exe", "/Run", "/TN", enrollTaskName); err != nil {
		return fmt.Errorf("schtasks: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// ClearEnrollPolicy deletes the two values SetEnrollPolicy writes. Where a
// real Group Policy sets them, the next policy refresh writes them again.
func (winIntune) ClearEnrollPolicy(context.Context) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, mdmPolicyKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	for _, v := range []string{"AutoEnrollMDM", "UseAADCredentialType"} {
		if err := k.DeleteValue(v); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
	}
	return nil
}

// enrollTaskFile is where Task Scheduler keeps the task definition. Its
// modification time is when the task was created (schtasks /Create /F
// rewrites it; running the task does not), and reading it starts no
// process, as mdmReport looks at every inventory.
func enrollTaskFile() string {
	return filepath.Join(os.Getenv("SystemRoot"), "System32", "Tasks", strings.TrimPrefix(enrollTaskName, `\`))
}

func (winIntune) EnrollTask(ctx context.Context) (bool, time.Time) {
	fi, err := os.Stat(enrollTaskFile())
	if err == nil {
		return true, fi.ModTime()
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, time.Time{}
	}
	// The folder cannot be read: ask Task Scheduler, age unknown.
	_, err = runSystem32(ctx, "schtasks.exe", "/Query", "/TN", enrollTaskName)
	return err == nil, time.Time{}
}

func (w winIntune) StopEnroll(ctx context.Context) error {
	if ok, _ := w.EnrollTask(ctx); !ok {
		return nil
	}
	if out, err := runSystem32(ctx, "schtasks.exe", "/Delete", "/F", "/TN", enrollTaskName); err != nil {
		return fmt.Errorf("schtasks: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// LastEnrollError reads the newest event 76 ("Auto MDM Enroll: Failed").
func (winIntune) LastEnrollError(ctx context.Context, since time.Time) string {
	out, err := runSystem32(ctx, "wevtutil.exe", "qe", enrollEventLog, "/q:*[System[(EventID=76)]]", "/c:1", "/rd:true", "/f:text")
	if err != nil {
		return ""
	}
	at, msg := parseEnrollEvent(string(out))
	if at.IsZero() || at.Before(since) {
		return ""
	}
	return msg
}

// remoteWipeScript calls MDM_RemoteWipe.doWipeMethod through the WMI
// bridge, as in Microsoft's example (learn.microsoft.com, "MDM_RemoteWipe
// class"). It has no variable parts.
const remoteWipeScript = `$ErrorActionPreference='Stop'
$ns='root\cimv2\mdm\dmmap'
$cls='MDM_RemoteWipe'
$session=New-CimSession
$inst=Get-CimInstance -Namespace $ns -ClassName $cls -Filter "ParentID='./Vendor/MSFT' and InstanceID='RemoteWipe'"
if(-not $inst){ throw 'MDM_RemoteWipe not found' }
$params=New-Object Microsoft.Management.Infrastructure.CimMethodParametersCollection
$params.Add([Microsoft.Management.Infrastructure.CimMethodParameter]::Create('param','','String','In'))
$session.InvokeMethod($ns,$inst,'doWipeMethod',$params) | Out-Null
'ok'`

func (winIntune) Wipe(ctx context.Context) error {
	if !runningAsSystem() {
		return errors.New("access denied: the agent must run as SYSTEM")
	}
	out, err := runPowerShell(ctx, remoteWipeScript)
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return errors.New(string(ee.Stderr))
		}
		return err
	}
	if !strings.Contains(string(out), "ok") {
		return errors.New("no answer from the MDM bridge")
	}
	return nil
}
