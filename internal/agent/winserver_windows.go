//go:build windows

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// serverScript lists the roles and features and checks the places Windows
// marks a pending restart. Get-WindowsFeature exists on Windows Server only
// (ServerManager module); Server Core has it too.
const serverScript = `$ErrorActionPreference='Stop'
$r=[ordered]@{ errors=@(); pending=@() }
try {
  Import-Module ServerManager
  $r.features=@(Get-WindowsFeature | ForEach-Object {
    [pscustomobject]@{ name=[string]$_.Name; display=[string]$_.DisplayName; type=[string]$_.FeatureType; parent=[string]$_.Parent
      depth=[int]$_.Depth; state=[string]$_.InstallState } })
} catch { $r.errors+=('features: '+$_.Exception.Message) }
try {
  if(Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending'){ $r.pending+='cbs' }
  if(Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired'){ $r.pending+='windows-update' }
  $p=Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager' -Name PendingFileRenameOperations -ErrorAction SilentlyContinue
  if($p -and $p.PendingFileRenameOperations){ $r.pending+='file-rename' }
  $a=(Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\ComputerName\ActiveComputerName').ComputerName
  $n=(Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\ComputerName\ComputerName').ComputerName
  if($a -ne $n){ $r.pending+='computer-rename' }
} catch { $r.errors+=('pending restart: '+$_.Exception.Message) }
$r | ConvertTo-Json -Depth 4 -Compress`

func collectServer(ctx context.Context) (agentproto.ServerReport, error) {
	out, err := runPowerShell(ctx, serverScript)
	if err != nil {
		return agentproto.ServerReport{}, fmt.Errorf("server status: %w", err)
	}
	return parseServerReport(out)
}

func runServerAction(ctx context.Context, act agentproto.ServerAction) (bool, string, error) {
	for _, n := range act.Names {
		if !agentproto.ValidFeatureName(n) {
			return false, "", errors.New("invalid feature name")
		}
	}
	out, err := runPowerShell(ctx, serverActionScript(act))
	if err != nil {
		return false, "", err
	}
	var res struct {
		Success bool     `json:"success"`
		Restart string   `json:"restart"`
		Exit    string   `json:"exit"`
		Changed []string `json:"changed"`
		Error   string   `json:"error"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return false, "", fmt.Errorf("unexpected answer: %w", err)
	}
	restart := strings.EqualFold(res.Restart, "Yes")
	if res.Error != "" {
		return false, "", errors.New(strings.TrimSpace(res.Error))
	}
	if !res.Success {
		return restart, "", fmt.Errorf("Windows reported %s", res.Exit)
	}
	msg := res.Exit
	if len(res.Changed) > 0 {
		msg += ": " + strings.Join(res.Changed, ", ")
	}
	return restart, msg, nil
}
