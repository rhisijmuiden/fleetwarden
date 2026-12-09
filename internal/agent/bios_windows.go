//go:build windows

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// biosScript reads the BIOS management state through the vendor's WMI
// interface: Dell (root\dcim\sysman, models from 2018), HP
// (root\HP\InstrumentedBIOS) and Lenovo (root\wmi Lenovo_*). It writes
// one JSON object that parseWinBIOS understands.
const biosScript = `$ErrorActionPreference='Stop'
$r=[ordered]@{ errors=@(); settings=@() }
$cs=Get-CimInstance Win32_ComputerSystem
$r.manufacturer=[string]$cs.Manufacturer
$m=$r.manufacturer.ToLower()
function B($x){ [bool]([int]$x) }
if($m -like 'dell*'){
  $r.vendor='dell'
  try {
    $pw=@(Get-CimInstance -Namespace root/dcim/sysman/wmisecurity -ClassName PasswordObject)
    $r.interface='dell-wmi'
    foreach($p in $pw){
      if([string]$p.NameId -eq 'Admin'){ $r.admin=(B $p.IsPasswordSet); $r.min=[int]$p.MinimumPasswordLength; $r.max=[int]$p.MaximumPasswordLength }
      if([string]$p.NameId -eq 'System'){ $r.poweron=(B $p.IsPasswordSet) }
    }
    $r.first=$true
  } catch { $r.errors+=('Dell WMI: '+$_.Exception.Message) }
  if($r.interface){
    foreach($c in 'EnumerationAttribute','IntegerAttribute','StringAttribute'){
      try { foreach($a in @(Get-CimInstance -Namespace root/dcim/sysman/biosattributes -ClassName $c)){
        $r.settings+=[pscustomobject]@{ name=[string]$a.AttributeName; value=[string]$a.CurrentValue
          options=@(@($a.PossibleValue) | Where-Object { $_ } | ForEach-Object { [string]$_ }); ro=[bool]$a.IsReadOnly } } } catch { }
    }
  }
} elseif($m -like 'hp*' -or $m -like 'hewlett*'){
  $r.vendor='hp'
  try {
    $all=@(Get-CimInstance -Namespace root/HP/InstrumentedBIOS -ClassName HP_BIOSSetting)
    $r.interface='hp-wmi'; $r.first=$true
    foreach($s in $all){
      $cls=[string]$s.CimClass.CimClassName
      if($cls -eq 'HP_BIOSPassword'){
        if([string]$s.Name -eq 'Setup Password'){ $r.admin=(B $s.IsSet); $r.min=[int]$s.MinLength; $r.max=[int]$s.MaxLength }
        if([string]$s.Name -eq 'Power-On Password'){ $r.poweron=(B $s.IsSet) }
        continue
      }
      $o=@(); $v=[string]$s.Value
      if($cls -eq 'HP_BIOSEnumeration'){ $v=[string]$s.CurrentValue; $o=@(@($s.PossibleValues) | Where-Object { $_ } | ForEach-Object { [string]$_ }) }
      $r.settings+=[pscustomobject]@{ name=[string]$s.Name; value=$v; options=$o; ro=(B $s.IsReadOnly) }
    }
  } catch { $r.errors+=('HP WMI: '+$_.Exception.Message) }
} elseif($m -like 'lenovo*'){
  $r.vendor='lenovo'
  try {
    $all=@(Get-CimInstance -Namespace root/wmi -ClassName Lenovo_BiosSetting)
    $r.interface='lenovo-wmi'; $r.first=$false
    foreach($s in $all){
      $c=[string]$s.CurrentSetting
      if(-not $c){ continue }
      $opt=@(); $i=$c.IndexOf(';[Optional:')
      if($i -ge 0){ $opt=@($c.Substring($i+11).TrimEnd(']').Split(',') | Where-Object { $_ }); $c=$c.Substring(0,$i) }
      $j=$c.IndexOf(',')
      if($j -lt 1){ continue }
      $r.settings+=[pscustomobject]@{ name=$c.Substring(0,$j); value=$c.Substring($j+1); options=$opt; ro=$false }
    }
  } catch { $r.errors+=('Lenovo WMI: '+$_.Exception.Message) }
  if($r.interface){
    try {
      $p=Get-CimInstance -Namespace root/wmi -ClassName Lenovo_BiosPasswordSettings
      $st=[int]$p.PasswordState
      $r.admin=(($st -band 2) -ne 0); $r.poweron=(($st -band 1) -ne 0)
      $r.min=[int]$p.MinimumLength; $r.max=[int]$p.MaximumLength
    } catch { $r.errors+=('Lenovo passwords: '+$_.Exception.Message) }
  }
}
[pscustomobject]$r | ConvertTo-Json -Depth 5 -Compress`

// biosPasswordScript changes the administrator password. The passwords
// come as JSON on standard input ({"current":"...","new":"..."}), so they
// never show on a command line. It writes {"ok":..,"code":..,"message":..}.
const biosPasswordScript = `$ErrorActionPreference='Stop'
$in=[Console]::In.ReadToEnd() | ConvertFrom-Json
$cur=[string]$in.current; $new=[string]$in.new
function Out($ok,$code,$msg){ [pscustomobject]@{ ok=$ok; code=$code; message=$msg } | ConvertTo-Json -Compress; exit 0 }
$m=([string](Get-CimInstance Win32_ComputerSystem).Manufacturer).ToLower()
if($m -like 'dell*'){
  try { $si=Get-WmiObject -Namespace root/dcim/sysman/wmisecurity -Class SecurityInterface } catch { Out $false 'no_interface' $_.Exception.Message }
  if($cur){ $b=[Text.Encoding]::UTF8.GetBytes($cur); $res=$si.SetNewPassword(1,$b.Length,$b,'Admin',$cur,$new) }
  else { $res=$si.SetNewPassword(0,0,0,'Admin','',$new) }
  $st=[int]$res.Status
  switch($st){ 0 { Out $true '' 'Dell BIOS password changed' } 3 { Out $false 'access_denied' 'Access denied (status 3)' }
    4 { Out $false 'not_supported' 'Not supported (status 4)' } 2 { Out $false 'invalid_password' 'Invalid parameter (status 2)' }
    default { Out $false '' ('Dell SetNewPassword status '+$st) } }
} elseif($m -like 'hp*' -or $m -like 'hewlett*'){
  try { $si=Get-WmiObject -Namespace root/HP/InstrumentedBIOS -Class HP_BIOSSettingInterface } catch { Out $false 'no_interface' $_.Exception.Message }
  $res=$si.SetBIOSSetting('Setup Password','<utf-16/>'+$new,'<utf-16/>'+$cur)
  $st=[int]$res.Return
  switch($st){ 0 { Out $true '' 'HP BIOS password changed' } 6 { Out $false 'access_denied' 'Access denied (return 6); with HP Sure Admin on, passwords cannot change from Windows' }
    1 { Out $false 'not_supported' 'Not supported (return 1)' } 5 { Out $false 'invalid_password' 'Invalid parameter (return 5)' }
    default { Out $false '' ('HP SetBIOSSetting return '+$st) } }
} elseif($m -like 'lenovo*'){
  try { $st=[int](Get-CimInstance -Namespace root/wmi -ClassName Lenovo_BiosPasswordSettings).PasswordState } catch { Out $false 'no_interface' $_.Exception.Message }
  if(($st -band 2) -eq 0){ Out $false 'first_password' 'Lenovo does not allow setting the first supervisor password from Windows' }
  $op=$null; try { $op=Get-WmiObject -Namespace root/wmi -Class Lenovo_WmiOpcodeInterface } catch { }
  if($op){
    $res='Success'
    foreach($c in @('WmiOpcodePasswordType:pap',('WmiOpcodePasswordCurrent01:'+$cur),('WmiOpcodePasswordNew01:'+$new),'WmiOpcodePasswordSetUpdate')){
      $res=[string]$op.WmiOpcodeInterface($c).Return
      if($res -ne 'Success'){ break }
    }
  } else {
    $res=[string](Get-WmiObject -Namespace root/wmi -Class Lenovo_SetBiosPassword).SetBiosPassword('pap,'+$cur+','+$new+',ascii,us').Return
  }
  switch($res){ 'Success' { Out $true '' 'Lenovo supervisor password changed' } 'Access Denied' { Out $false 'access_denied' 'Access Denied' }
    'Not Supported' { Out $false 'not_supported' 'Not Supported' } 'System Busy' { Out $false 'busy' 'System Busy: restart the device to apply earlier BIOS changes first' }
    'Invalid Parameter' { Out $false 'invalid_password' 'Invalid Parameter' } default { Out $false '' ('Lenovo: '+$res) } }
}
Out $false 'no_interface' 'No supported BIOS management interface'`

// biosSettingsScript changes BIOS settings. Input on standard input:
// {"current":"...","settings":[{"name":"..","value":".."}]}. It writes
// {"ok":..,"results":[{"name":..,"ok":..,"code":..,"message":..}]}.
const biosSettingsScript = `$ErrorActionPreference='Stop'
$in=[Console]::In.ReadToEnd() | ConvertFrom-Json
$cur=[string]$in.current
$res=@()
$denied=$false
function R($n,$ok,$code,$msg){ $script:res+=[pscustomobject]@{ name=$n; ok=$ok; code=$code; message=$msg }; if($code -eq 'access_denied'){ $script:denied=$true } }
function Skip($n){ R $n $false 'access_denied' 'Not tried: the BIOS refused the password' }
function Done(){ [pscustomobject]@{ ok=$true; results=@($script:res) } | ConvertTo-Json -Depth 4 -Compress; exit 0 }
function Fail($code,$msg){ [pscustomobject]@{ ok=$false; code=$code; message=$msg } | ConvertTo-Json -Compress; exit 0 }
$m=([string](Get-CimInstance Win32_ComputerSystem).Manufacturer).ToLower()
if($m -like 'dell*'){
  try { $ai=Get-WmiObject -Namespace root/dcim/sysman/biosattributes -Class BIOSAttributeInterface } catch { Fail 'no_interface' $_.Exception.Message }
  foreach($s in @($in.settings)){
    $n=[string]$s.name; $v=[string]$s.value
    if($script:denied){ Skip $n; continue }
    try {
      if($cur){ $b=[Text.Encoding]::UTF8.GetBytes($cur); $st=[int]$ai.SetAttribute(1,$b.Length,$b,$n,$v).Status }
      else { $st=[int]$ai.SetAttribute(0,0,0,$n,$v).Status }
    } catch { R $n $false '' $_.Exception.Message; continue }
    switch($st){ 0 { R $n $true '' 'changed' } 3 { R $n $false 'access_denied' 'Access denied (status 3)' }
      4 { R $n $false 'not_supported' 'Not supported (status 4)' } 2 { R $n $false 'invalid_value' 'Invalid parameter (status 2)' }
      default { R $n $false '' ('Dell SetAttribute status '+$st) } }
  }
  Done
} elseif($m -like 'hp*' -or $m -like 'hewlett*'){
  try { $si=Get-WmiObject -Namespace root/HP/InstrumentedBIOS -Class HP_BIOSSettingInterface } catch { Fail 'no_interface' $_.Exception.Message }
  $auth=''; if($cur){ $auth='<utf-16/>'+$cur }
  foreach($s in @($in.settings)){
    $n=[string]$s.name; $v=[string]$s.value
    if($script:denied){ Skip $n; continue }
    try { $st=[int]$si.SetBIOSSetting($n,$v,$auth).Return } catch { R $n $false '' $_.Exception.Message; continue }
    switch($st){ 0 { R $n $true '' 'changed' } 6 { R $n $false 'access_denied' 'Access denied (return 6)' }
      1 { R $n $false 'not_supported' 'Not supported (return 1)' } 4 { R $n $false 'unknown_setting' 'Unknown setting (return 4)' }
      5 { R $n $false 'invalid_value' 'Invalid parameter (return 5)' } default { R $n $false '' ('HP SetBIOSSetting return '+$st) } }
  }
  Done
} elseif($m -like 'lenovo*'){
  try { $set=Get-WmiObject -Namespace root/wmi -Class Lenovo_SetBiosSetting; $save=Get-WmiObject -Namespace root/wmi -Class Lenovo_SaveBiosSettings } catch { Fail 'no_interface' $_.Exception.Message }
  $op=$null; if($cur){ try { $op=Get-WmiObject -Namespace root/wmi -Class Lenovo_WmiOpcodeInterface } catch { } }
  function Auth(){ if($op){ return [string]$op.WmiOpcodeInterface('WmiOpcodePasswordAdmin:'+$cur).Return } return 'Success' }
  function Code($r){ switch($r){ 'Access Denied' { 'access_denied' } 'Not Supported' { 'unknown_setting' } 'Invalid Parameter' { 'invalid_value' } 'System Busy' { 'busy' } default { '' } } }
  $any=$false
  foreach($s in @($in.settings)){
    $n=[string]$s.name; $v=[string]$s.value
    if($script:denied){ Skip $n; continue }
    try {
      $a=Auth
      if($a -ne 'Success'){ R $n $false (Code $a) ('Lenovo: '+$a); continue }
      if($cur -and -not $op){ $r=[string]$set.SetBiosSetting($n+','+$v+','+$cur+',ascii,us').Return } else { $r=[string]$set.SetBiosSetting($n+','+$v).Return }
    } catch { R $n $false '' $_.Exception.Message; continue }
    if($r -eq 'Success'){ R $n $true '' 'changed'; $any=$true } else { R $n $false (Code $r) ('Lenovo: '+$r) }
  }
  if($any){
    try {
      $a=Auth
      if($cur -and -not $op){ $r=[string]$save.SaveBiosSettings($cur+',ascii,us').Return } else { $r=[string]$save.SaveBiosSettings().Return }
    } catch { $r=$_.Exception.Message }
    if($r -ne 'Success'){
      foreach($x in $script:res){ if($x.ok){ $x.ok=$false; $x.code=(Code $r); $x.message=('Lenovo save: '+$r) } }
    }
  }
  Done
}
Fail 'no_interface' 'No supported BIOS management interface'`

func collectBIOS(ctx context.Context) (agentproto.BIOSReport, error) {
	out, err := runPowerShell(ctx, biosScript)
	if err != nil && len(out) == 0 {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return agentproto.BIOSReport{}, fmt.Errorf("bios status: %v: %s", err, truncate(string(ee.Stderr), 300))
		}
		return agentproto.BIOSReport{}, fmt.Errorf("bios status: %w", err)
	}
	return parseWinBIOS(out)
}

func runBIOSAction(ctx context.Context, act agentproto.BIOSAction) BIOSResult {
	script := biosPasswordScript
	var in []byte
	if act.Action == agentproto.BIOSSetSettings {
		script = biosSettingsScript
		in, _ = json.Marshal(map[string]any{"current": act.Current, "settings": act.Settings})
	} else {
		in, _ = json.Marshal(map[string]string{"current": act.Current, "new": act.New})
	}
	exe := filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`)
	cmd := exec.CommandContext(ctx, exe, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = bytes.NewReader(in)
	out, err := cmd.Output()
	res, perr := parseBIOSResult(out)
	if perr != nil {
		msg := perr.Error()
		if err != nil {
			msg = err.Error()
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				msg += ": " + truncate(string(ee.Stderr), 300)
			}
		}
		// Never echo what went in: the output cannot hold the passwords,
		// but make sure.
		return BIOSResult{Message: scrubSecrets(msg, act.Current, act.New)}
	}
	res.Message = scrubSecrets(res.Message, act.Current, act.New)
	if act.Action == agentproto.BIOSSetSettings && res.OK {
		return settingsOutcome(res.Results)
	}
	return res
}
