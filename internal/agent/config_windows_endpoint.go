//go:build windows

package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

func publicDesktop() string {
	pub := os.Getenv("PUBLIC")
	if pub == "" {
		pub = `C:\Users\Public`
	}
	return filepath.Join(pub, "Desktop")
}

// BitLocker: "os" encrypts the system drive with the TPM and a recovery
// password, "fixed" the other internal drives with a recovery password and
// auto-unlock. The agent never decrypts: removing the setting only stops
// enforcing it. The recovery passwords reach the server with the security
// report that follows a change.

type bitLockerStore struct{ w *winConfig }

func toBitLockerValue(v any) BitLockerValue {
	if b, ok := v.(BitLockerValue); ok {
		return b
	}
	var b BitLockerValue
	raw, _ := json.Marshal(v)
	_ = json.Unmarshal(raw, &b)
	return b
}

// bitLockerCheckScript prints "ok" when every drive of the kind is
// encrypted (or encrypting) and has its protectors.
const bitLockerCheckScript = `
function Prot($v) { @($v.KeyProtector | ForEach-Object { [string]$_.KeyProtectorType }) }
$sys = $env:SystemDrive
$ok = $true
if ($kind -eq 'os') {
  $v = Get-BitLockerVolume -MountPoint $sys
  $p = Prot $v
  $ok = ([string]$v.VolumeStatus -ne 'FullyDecrypted') -and ($p -contains 'RecoveryPassword') -and (@($p | Where-Object { $_ -like 'Tpm*' }).Count -gt 0)
} else {
  foreach ($d in @(Get-Volume | Where-Object { $_.DriveType -eq 'Fixed' -and $_.DriveLetter -and $_.FileSystem })) {
    $m = "$($d.DriveLetter):"
    if ($m -eq $sys) { continue }
    $v = Get-BitLockerVolume -MountPoint $m
    if ([string]$v.VolumeStatus -eq 'FullyDecrypted' -or (Prot $v) -notcontains 'RecoveryPassword' -or -not $v.AutoUnlockEnabled) { $ok = $false }
  }
}
if ($ok) { 'ok' } else { 'no' }
`

// bitLockerSetScript turns BitLocker on for a kind of drive.
const bitLockerSetScript = `
function Prot($v) { @($v.KeyProtector | ForEach-Object { [string]$_.KeyProtectorType }) }
$sys = $env:SystemDrive
if ($kind -eq 'os') {
  $v = Get-BitLockerVolume -MountPoint $sys
  $p = Prot $v
  $tpm = @($p | Where-Object { $_ -like 'Tpm*' }).Count -gt 0
  if (-not $tpm) {
    $t = Get-Tpm
    if (-not $t.TpmPresent) { throw 'This PC has no TPM. BitLocker on the system drive needs one.' }
    if (-not $t.TpmReady) { throw 'The TPM is not ready. Turn it on and clear or initialise it in the BIOS/UEFI.' }
  }
  if ([string]$v.VolumeStatus -eq 'FullyDecrypted') {
    $a = @{ MountPoint = $sys; EncryptionMethod = $method; TpmProtector = $true; SkipHardwareTest = $true }
    if ($usedOnly) { $a.UsedSpaceOnly = $true }
    Enable-BitLocker @a | Out-Null
  } elseif (-not $tpm) {
    # Encrypted without protectors (Windows device encryption waiting for
    # activation): add the TPM and switch protection on.
    Add-BitLockerKeyProtector -MountPoint $sys -TpmProtector | Out-Null
    $resume = $true
  }
  if ($p -notcontains 'RecoveryPassword') { Add-BitLockerKeyProtector -MountPoint $sys -RecoveryPasswordProtector | Out-Null }
  if ($resume) { Resume-BitLocker -MountPoint $sys | Out-Null }
} else {
  if ([string](Get-BitLockerVolume -MountPoint $sys).VolumeStatus -eq 'FullyDecrypted') {
    throw 'The system drive is not encrypted yet; the other drives follow once it is.'
  }
  $errs = @()
  foreach ($d in @(Get-Volume | Where-Object { $_.DriveType -eq 'Fixed' -and $_.DriveLetter -and $_.FileSystem })) {
    $m = "$($d.DriveLetter):"
    if ($m -eq $sys) { continue }
    try {
      $v = Get-BitLockerVolume -MountPoint $m
      if ([string]$v.VolumeStatus -eq 'FullyDecrypted') {
        $a = @{ MountPoint = $m; EncryptionMethod = $method; RecoveryPasswordProtector = $true }
        if ($usedOnly) { $a.UsedSpaceOnly = $true }
        Enable-BitLocker @a | Out-Null
      } elseif ((Prot $v) -notcontains 'RecoveryPassword') {
        Add-BitLockerKeyProtector -MountPoint $m -RecoveryPasswordProtector | Out-Null
      }
      if (-not (Get-BitLockerVolume -MountPoint $m).AutoUnlockEnabled) { Enable-BitLockerAutoUnlock -MountPoint $m | Out-Null }
    } catch { $errs += "${m} $($_.Exception.Message)" }
  }
  if ($errs) { throw ($errs -join '; ') }
}
`

func (s *bitLockerStore) vars(name string, v any) (string, error) {
	if name != BitLockerOS && name != BitLockerFixed {
		return "", fmt.Errorf("unknown BitLocker setting %q", name)
	}
	b := toBitLockerValue(v)
	method := "XtsAes256"
	if b.Method == "XtsAes128" {
		method = "XtsAes128"
	}
	used := "$false"
	if b.UsedSpaceOnly {
		used = "$true"
	}
	return fmt.Sprintf("$kind = %s; $method = %s; $usedOnly = %s\n", psq(name), psq(method), used), nil
}

func (s *bitLockerStore) Matches(name string, v any) (bool, bool, error) {
	vars, err := s.vars(name, v)
	if err != nil {
		return false, false, err
	}
	out, err := s.w.output(vars + bitLockerCheckScript)
	if err != nil {
		return false, false, err
	}
	ok := strings.TrimSpace(out) == "ok"
	return ok, ok, nil
}

func (s *bitLockerStore) Set(name string, v any) error {
	vars, err := s.vars(name, v)
	if err != nil {
		return err
	}
	_, err = s.w.output(vars + bitLockerSetScript)
	return err
}

// Delete never decrypts a drive.
func (s *bitLockerStore) Delete(string) error { return nil }
func (s *bitLockerStore) Close() error        { return nil }

// Desktop shortcuts: .url files for web addresses, .lnk files for programs.
// The agent only removes shortcuts that carry its marker.

type shortcutStore struct {
	w   *winConfig
	dir string
}

func toShortcut(v any) agentproto.Shortcut {
	if s, ok := v.(agentproto.Shortcut); ok {
		return s
	}
	var s agentproto.Shortcut
	raw, _ := json.Marshal(v)
	_ = json.Unmarshal(raw, &s)
	return s
}

// lnkDescription is the description of a .lnk the agent made: the marker
// and what it was made from, so a changed shortcut is made again.
func lnkDescription(s agentproto.Shortcut) string {
	return ShortcutMarker + " " + valueHash(s)[:12]
}

func (s *shortcutStore) path(name, ext string) string {
	return filepath.Join(s.dir, name+ext)
}

// readLnk returns the description of a .lnk file, or "" when there is none.
func (s *shortcutStore) readLnk(path string) string {
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	out, err := s.w.output("(New-Object -ComObject WScript.Shell).CreateShortcut(" + psq(path) + ").Description")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (s *shortcutStore) Matches(_ string, v any) (bool, bool, error) {
	sc := toShortcut(v)
	if IsWebShortcut(sc.Target) {
		b, err := os.ReadFile(s.path(sc.Name, ".url"))
		if err != nil {
			return false, false, nil
		}
		return string(b) == URLShortcut(sc), true, nil
	}
	d := s.readLnk(s.path(sc.Name, ".lnk"))
	return d == lnkDescription(sc), d != "", nil
}

func (s *shortcutStore) Set(_ string, v any) error {
	sc := toShortcut(v)
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	// A shortcut that changed kind leaves its other file behind otherwise.
	s.remove(sc.Name)
	if IsWebShortcut(sc.Target) {
		return os.WriteFile(s.path(sc.Name, ".url"), []byte(URLShortcut(sc)), 0o644)
	}
	script := fmt.Sprintf("$l = (New-Object -ComObject WScript.Shell).CreateShortcut(%s)\n$l.TargetPath = %s\n$l.Arguments = %s\n$l.Description = %s\n",
		psq(s.path(sc.Name, ".lnk")), psq(sc.Target), psq(sc.Arguments), psq(lnkDescription(sc)))
	if sc.Icon != "" {
		script += "$l.IconLocation = " + psq(sc.Icon) + "\n"
	}
	if dir := filepath.Dir(sc.Target); filepath.IsAbs(sc.Target) {
		script += "$l.WorkingDirectory = " + psq(dir) + "\n"
	}
	_, err := s.w.output(script + "$l.Save()")
	return err
}

// remove deletes the shortcuts of a name that the agent made.
func (s *shortcutStore) remove(name string) error {
	var errs []error
	url := s.path(name, ".url")
	if b, err := os.ReadFile(url); err == nil && strings.Contains(string(b), "["+ShortcutMarker+"]") {
		errs = append(errs, os.Remove(url))
	}
	lnk := s.path(name, ".lnk")
	if strings.HasPrefix(s.readLnk(lnk), ShortcutMarker+" ") {
		errs = append(errs, os.Remove(lnk))
	}
	return errors.Join(errs...)
}

func (s *shortcutStore) Delete(name string) error {
	// The setting name holds the lower-case shortcut name; Windows file
	// names are not case-sensitive.
	return s.remove(strings.TrimPrefix(name, "shortcut:"))
}

func (s *shortcutStore) Close() error { return nil }
