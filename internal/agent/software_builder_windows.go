//go:build windows

package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

var _ SoftwareExtras = winSoftware{}

func init() { powershellExe = powershellPath() }

func powershellPath() string {
	return filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`)
}

// windowsPowerShellEnv is the environment without PSModulePath. When the
// agent is started from PowerShell 7 that variable lists PowerShell 7's own
// modules first, and Windows PowerShell 5.1 then fails to load built-in
// modules such as Microsoft.PowerShell.Security; without it 5.1 uses its
// default module path.
func windowsPowerShellEnv() []string {
	env := os.Environ()
	out := env[:0:0]
	for _, kv := range env {
		if len(kv) > len("PSModulePath=") && strings.EqualFold(kv[:len("PSModulePath=")], "PSModulePath=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func (winSoftware) RunScript(ctx context.Context, script, dir, name string) (RunResult, error) {
	file := filepath.Join(dir, name+".ps1")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		return RunResult{}, err
	}
	defer os.Remove(file)
	ps := powershellPath()
	return runWindowsCommand(ctx, ps, scriptCommandLine(ps, file, ""), "")
}

func (winSoftware) CheckRule(ctx context.Context, r agentproto.DetectRule) (bool, string, error) {
	switch r.Type {
	case agentproto.RuleProgram:
		ok, v := findInstalled(arpEntries(), agentproto.Detect{Name: r.Name})
		return compareFound(ok, v, r.Op, r.Version), v, nil
	case agentproto.RuleMSI:
		for _, e := range arpEntries() {
			if strings.EqualFold(e.Key, r.ProductCode) {
				return compareFound(true, e.DisplayVersion, r.Op, r.Version), e.DisplayVersion, nil
			}
		}
		return false, "", nil
	case agentproto.RuleFile:
		p := os.ExpandEnv(expandPercent(r.Path))
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			return false, "", nil
		}
		if r.Op == agentproto.OpExists {
			return true, "", nil
		}
		v := fileVersion(p)
		return compareFound(v != "", v, r.Op, r.Version), v, nil
	case agentproto.RuleRegistry:
		got, found := registryRule(r.Key, r.Value)
		want := r.Data
		if want == "" {
			want = r.Version
		}
		return compareFound(found, got, r.Op, want), "", nil
	case agentproto.RuleScript:
		dir, err := os.MkdirTemp("", "fw-detect-")
		if err != nil {
			return false, "", err
		}
		defer os.RemoveAll(dir)
		res, err := winSoftware{}.RunScript(ctx, r.Script, dir, "detect")
		if err != nil {
			return false, "", err
		}
		return res.ExitCode == 0, "", nil
	}
	return false, "", fmt.Errorf("unknown rule type %q", r.Type)
}

// expandPercent turns %ProgramFiles% style variables into $ProgramFiles
// form for os.ExpandEnv (which also keeps ${ProgramFiles(x86)} working).
func expandPercent(p string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(p, '%')
		if i < 0 {
			b.WriteString(p)
			return b.String()
		}
		j := strings.IndexByte(p[i+1:], '%')
		if j < 0 {
			b.WriteString(p)
			return b.String()
		}
		name := p[i+1 : i+1+j]
		b.WriteString(p[:i])
		if v, ok := os.LookupEnv(name); ok {
			b.WriteString(strings.ReplaceAll(v, "$", "$$"))
		} else {
			b.WriteString("%" + name + "%")
		}
		p = p[i+j+2:]
	}
}

// registryRule reads HKLM\...\key and value ("" checks that the key exists).
func registryRule(key, value string) (string, bool) {
	root, path, ok := splitRegistryKey(key)
	if !ok {
		return "", false
	}
	for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
		k, err := registry.OpenKey(root, path, registry.QUERY_VALUE|view)
		if err != nil {
			continue
		}
		if value == "" {
			k.Close()
			return "", true
		}
		if s, _, err := k.GetStringValue(value); err == nil {
			k.Close()
			return s, true
		}
		if n, _, err := k.GetIntegerValue(value); err == nil {
			k.Close()
			return strconv.FormatUint(n, 10), true
		}
		k.Close()
	}
	return "", false
}

func splitRegistryKey(key string) (registry.Key, string, bool) {
	root, path, _ := strings.Cut(strings.Trim(key, `\`), `\`)
	switch strings.ToUpper(root) {
	case "HKLM", "HKEY_LOCAL_MACHINE":
		return registry.LOCAL_MACHINE, path, path != ""
	case "HKCR", "HKEY_CLASSES_ROOT":
		return registry.CLASSES_ROOT, path, path != ""
	case "HKU", "HKEY_USERS":
		return registry.USERS, path, path != ""
	}
	return 0, "", false
}

// fileVersion returns the file version of an executable or DLL.
func fileVersion(path string) string {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 {
		return ""
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return ""
	}
	var info *windows.VS_FIXEDFILEINFO
	var n uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\`, unsafe.Pointer(&info), &n); err != nil || info == nil {
		return ""
	}
	fixed := fmt.Sprintf("%d.%d.%d.%d", info.FileVersionMS>>16, info.FileVersionMS&0xffff, info.FileVersionLS>>16, info.FileVersionLS&0xffff)
	// Windows' version lie reports 6.2 in the fixed info of system files such
	// as kernel32.dll to processes without a supportedOS manifest (the agent
	// service). The string FileVersion is not shimmed, and the lie only ever
	// lowers a version, so take the higher of the two.
	if str := stringFileVersion(buf); str != "" && compareVersions(str, fixed) > 0 {
		return str
	}
	return fixed
}

// stringFileVersion reads StringFileInfo\<lang><codepage>\FileVersion and
// keeps its leading numeric part ("10.0.26100.1 (WinBuild...)" -> "10.0.26100.1",
// "1, 2, 3, 4" -> "1.2.3.4").
func stringFileVersion(buf []byte) string {
	var tr *[2]uint16
	var n uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&tr), &n); err != nil || tr == nil || n < 4 {
		return ""
	}
	var p *uint16
	sub := fmt.Sprintf(`\StringFileInfo\%04x%04x\FileVersion`, tr[0], tr[1])
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), sub, unsafe.Pointer(&p), &n); err != nil || p == nil || n == 0 {
		return ""
	}
	return leadingVersion(windows.UTF16PtrToString(p))
}

func (winSoftware) Unmet(r agentproto.Requirements) string {
	if len(r.Arch) > 0 {
		arch := nativeArch()
		ok := false
		for _, a := range r.Arch {
			if a == arch {
				ok = true
			}
		}
		if !ok {
			return "architecture " + arch
		}
	}
	if r.MinOSBuild > 0 {
		full, _ := windowsBuild()
		parts := strings.Split(full, ".")
		if len(parts) >= 3 {
			if b, err := strconv.Atoi(parts[2]); err == nil && b < r.MinOSBuild {
				return fmt.Sprintf("Windows build %d is older than %d", b, r.MinOSBuild)
			}
		}
	}
	if r.MinFreeMB > 0 {
		drive := os.Getenv("SystemDrive") + `\`
		var free uint64
		p, _ := windows.UTF16PtrFromString(drive)
		if err := windows.GetDiskFreeSpaceEx(p, &free, nil, nil); err == nil && free/(1<<20) < uint64(r.MinFreeMB) {
			return fmt.Sprintf("only %d MB free on %s", free/(1<<20), drive)
		}
	}
	return ""
}

func nativeArch() string {
	a := os.Getenv("PROCESSOR_ARCHITEW6432")
	if a == "" {
		a = os.Getenv("PROCESSOR_ARCHITECTURE")
	}
	switch strings.ToUpper(a) {
	case "ARM64":
		return "arm64"
	case "X86":
		return "386"
	}
	return "amd64"
}

// verifyMicrosoftSignature checks that file carries a valid Authenticode
// signature of Microsoft Corporation (the Office Deployment Tool).
func verifyMicrosoftSignature(ctx context.Context, file string) error {
	const script = `$s = Get-AuthenticodeSignature -LiteralPath $env:FW_SIGNED_FILE
if ($s.Status -ne 'Valid') { Write-Output $s.Status; exit 2 }
if ($s.SignerCertificate.Subject -notmatch 'O=Microsoft Corporation') { Write-Output $s.SignerCertificate.Subject; exit 3 }
exit 0`
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, powershellPath(), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Env = append(windowsPowerShellEnv(), "FW_SIGNED_FILE="+file)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("the Office Deployment Tool is not signed by Microsoft (%s)", strings.TrimSpace(string(out)))
	}
	return nil
}
