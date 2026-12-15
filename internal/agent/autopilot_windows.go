//go:build windows

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// autopilotScript reads the hardware hash through the MDM WMI bridge, the
// Windows product ID and, as a fallback for dsregcmd, the Entra device ID
// from the certificate of the CloudDomainJoin registration. It writes one
// JSON object; the hash goes to standard output only.
const autopilotScript = `$ErrorActionPreference='Stop'
$r=[ordered]@{ hash=''; productId=''; entra=''; error='' }
try { $r.productId=[string](Get-CimInstance -ClassName Win32_OperatingSystem).SerialNumber } catch { }
try {
  $d=Get-CimInstance -Namespace root/cimv2/mdm/dmmap -ClassName MDM_DevDetail_Ext01 -Filter "InstanceID='Ext' AND ParentID='./DevDetail'"
  $r.hash=[string]$d.DeviceHardwareData
} catch { $r.error=[string]$_.Exception.Message }
try {
  $ji=Get-ChildItem 'HKLM:\SYSTEM\CurrentControlSet\Control\CloudDomainJoin\JoinInfo' -ErrorAction Stop | Select-Object -First 1
  if($ji){ $c=Get-Item ('Cert:\LocalMachine\My\'+$ji.PSChildName) -ErrorAction Stop; $r.entra=([string]$c.Subject) -replace '^CN=','' }
} catch { }
$r | ConvertTo-Json -Compress`

// runningAsSystem reports whether the agent runs as LocalSystem: the MDM
// bridge only answers SYSTEM.
func runningAsSystem() bool {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && tu.User.Sid.IsWellKnown(windows.WinLocalSystemSid)
}

func collectAutopilot(ctx context.Context) agentproto.AutopilotInfo {
	var info agentproto.AutopilotInfo
	if !runningAsSystem() {
		info.Error = "the agent must run as SYSTEM to read the hardware hash"
		return info
	}
	out, err := runPowerShell(ctx, autopilotScript)
	var r struct {
		Hash, ProductID, Entra, Error string
	}
	if jerr := json.Unmarshal(out, &r); jerr != nil {
		if ctx.Err() != nil {
			return info // the caller words the timeout
		}
		msg := "no answer from PowerShell"
		if err != nil {
			msg = err.Error()
			var ee *exec.ExitError
			if errors.As(err, &ee) && len(ee.Stderr) > 0 {
				msg = string(ee.Stderr)
			}
		}
		info.Error = autopilotPlainError(msg)
		return info
	}
	info.Hash, info.ProductID = strings.TrimSpace(r.Hash), strings.TrimSpace(r.ProductID)
	if info.Hash == "" && r.Error != "" {
		info.Error = autopilotPlainError(r.Error)
	}
	info.EntraDeviceID = dsregDeviceID(ctx)
	if info.EntraDeviceID == "" && guidLineRE.MatchString(strings.TrimSpace(r.Entra)) {
		info.EntraDeviceID = strings.ToLower(strings.TrimSpace(r.Entra))
	}
	return info
}

// dsregDeviceID asks dsregcmd for the Entra device ID.
func dsregDeviceID(ctx context.Context) string {
	cmd := exec.CommandContext(ctx, filepath.Join(os.Getenv("SystemRoot"), `System32\dsregcmd.exe`), "/status")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return parseDsregDeviceID(string(out))
}
