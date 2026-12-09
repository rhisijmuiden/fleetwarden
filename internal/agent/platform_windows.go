//go:build windows

package agent

import (
	"context"
	"encoding/json"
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

func programData() string {
	if p := os.Getenv("ProgramData"); p != "" {
		return p
	}
	return `C:\ProgramData`
}

func defaultConfigPath() string { return filepath.Join(programData(), "FleetWarden", "agent.json") }

// Security descriptors for the agent's private folders: owned by SYSTEM, a
// protected DACL (no inherited ACEs) with full control for SYSTEM and
// Administrators only. Folders pass the ACEs on to new children.
const privateDirSDDL = "O:SYD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

// restrictDir limits the folder and everything in it to SYSTEM and
// Administrators. ProgramData is writable by all users, so a standard user
// could have created the folder (or files in it) before the agent was
// installed and still own it, or have left explicit ACEs behind. When the
// folder is not already private, reparse points (junctions, symlinks) below it
// are removed instead of followed, and the owner and DACL of the folder and
// of every entry below it are reset in one pass (TreeSetNamedSecurityInfo):
// children keep only the ACEs they inherit from the folder.
func restrictDir(dir string) error {
	if isReparsePoint(dir) {
		if err := os.Remove(dir); err != nil {
			return fmt.Errorf("remove reparse point %s: %w", dir, err)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if isPrivate(dir) {
		// Once private, no standard user can have added anything below it.
		return nil
	}
	restore := enablePrivileges("SeTakeOwnershipPrivilege", "SeRestorePrivilege")
	defer restore()
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || path == dir {
			return nil //nolint:nilerr // best effort for children
		}
		if d.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 || isReparsePoint(path) {
			_ = os.Remove(path)
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
		return nil
	})
	return setPrivateTree(dir)
}

// isPrivate reports whether dir is owned by SYSTEM and its DACL (explicit
// or inherited from an already private parent) grants full control to SYSTEM
// and Administrators only.
func isPrivate(dir string) bool {
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.IsWellKnown(windows.WinLocalSystemSid) {
		return false
	}
	return privateDACL(sd.String())
}

// privateDACL checks the DACL part of an SDDL string, ignoring the
// protected/auto-inherited flags and the inherited (ID) ACE flag.
func privateDACL(sddl string) bool {
	i := strings.Index(sddl, "D:")
	if i < 0 {
		return false
	}
	d := sddl[i+2:]
	if j := strings.Index(d, "S:"); j >= 0 {
		d = d[:j]
	}
	if j := strings.IndexByte(d, '('); j >= 0 {
		d = d[j:]
	} else {
		return false
	}
	d = strings.ReplaceAll(d, ";OICIID;", ";OICI;")
	return d == "(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)" || d == "(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)"
}

var procTreeSetNamedSecurityInfo = windows.NewLazySystemDLL("advapi32.dll").NewProc("TreeSetNamedSecurityInfoW")

const (
	treeSecInfoReset    = 2 // TREE_SEC_INFO_RESET
	progressInvokeNever = 1 // ProgressInvokeNever
)

// setPrivateTree sets owner and the protected DACL on dir and resets every
// entry below it (owner, and a DACL with only the inherited ACEs). The owner
// is set first so we gain implicit WRITE_DAC even when a planted DACL
// denies us.
func setPrivateTree(dir string) error {
	sd, err := windows.SecurityDescriptorFromString(privateDirSDDL)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	tree := func(info windows.SECURITY_INFORMATION, o *windows.SID, acl *windows.ACL) error {
		r, _, _ := procTreeSetNamedSecurityInfo.Call(uintptr(unsafe.Pointer(name)), uintptr(windows.SE_FILE_OBJECT),
			uintptr(info), uintptr(unsafe.Pointer(o)), 0, uintptr(unsafe.Pointer(acl)), 0,
			treeSecInfoReset, 0, progressInvokeNever, 0)
		if r != 0 {
			return windows.Errno(r)
		}
		return nil
	}
	if err := tree(windows.OWNER_SECURITY_INFORMATION, owner, nil); err != nil {
		return fmt.Errorf("set owner of %s: %w", dir, err)
	}
	if err := tree(windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, dacl); err != nil {
		return fmt.Errorf("set permissions of %s: %w", dir, err)
	}
	return nil
}

// hardenStateDir secures the agent's state folder at every start.
func hardenStateDir(dir string) error {
	if _, err := os.Lstat(dir); err != nil {
		return nil //nolint:nilerr // not created yet: SaveConfig secures it
	}
	return restrictDir(dir)
}

func isReparsePoint(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return true
	}
	if a, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		return a.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
	}
	return false
}

// enablePrivileges turns on privileges the service token holds but has
// disabled by default, and returns a function that puts them back as they
// were (an enabled SeRestorePrivilege would let every later file open of the
// process bypass ACLs). Errors are ignored: without the privileges the ACL
// calls fail and report the problem themselves.
func enablePrivileges(names ...string) (restore func()) {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &tok); err != nil {
		return func() {}
	}
	var prev []windows.Tokenprivileges
	for _, n := range names {
		var luid windows.LUID
		if err := windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(n), &luid); err != nil {
			continue
		}
		tp := windows.Tokenprivileges{PrivilegeCount: 1}
		tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
		var old windows.Tokenprivileges
		var retLen uint32
		if windows.AdjustTokenPrivileges(tok, false, &tp, uint32(unsafe.Sizeof(old)), &old, &retLen) == nil && old.PrivilegeCount > 0 {
			prev = append(prev, old)
		}
	}
	return func() {
		for i := len(prev) - 1; i >= 0; i-- {
			_ = windows.AdjustTokenPrivileges(tok, false, &prev[i], 0, nil, nil)
		}
		tok.Close()
	}
}

func machineID() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue("MachineGuid")
	return v
}

var (
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	procTickCount64  = kernel32.NewProc("GetTickCount64")
	wtsapi32         = windows.NewLazySystemDLL("wtsapi32.dll")
	procWTSQuerySess = wtsapi32.NewProc("WTSQuerySessionInformationW")
	procWTSFree      = wtsapi32.NewProc("WTSFreeMemory")
)

func bootTime() time.Time {
	ms, _, _ := procTickCount64.Call()
	return time.Now().Add(-time.Duration(ms) * time.Millisecond).UTC().Truncate(time.Minute)
}

func wtsString(session uint32, class uint32) string {
	var buf *uint16
	var n uint32
	r, _, _ := procWTSQuerySess.Call(0, uintptr(session), uintptr(class), uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&n)))
	if r == 0 || buf == nil {
		return ""
	}
	defer procWTSFree.Call(uintptr(unsafe.Pointer(buf))) //nolint:errcheck
	return windows.UTF16PtrToString(buf)
}

// loggedInUser returns the users of active sessions (console and RDP).
func loggedInUser() string {
	var sessions *windows.WTS_SESSION_INFO
	var count uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &sessions, &count); err != nil {
		return ""
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(sessions)))
	list := unsafe.Slice(sessions, count)
	seen := map[string]bool{}
	var users []string
	for _, s := range list {
		if s.State != windows.WTSActive {
			continue
		}
		user := wtsString(s.SessionID, 5) // WTSUserName
		if user == "" {
			continue
		}
		if dom := wtsString(s.SessionID, 7); dom != "" { // WTSDomainName
			user = dom + `\` + user
		}
		if !seen[user] {
			seen[user] = true
			users = append(users, user)
		}
	}
	return strings.Join(users, ", ")
}

// inventoryScript asks CIM for the hardware in one PowerShell run.
const inventoryScript = `$ErrorActionPreference='SilentlyContinue'
$cs=Get-CimInstance Win32_ComputerSystem; $os=Get-CimInstance Win32_OperatingSystem; $bios=Get-CimInstance Win32_BIOS; $bb=Get-CimInstance Win32_BaseBoard
$cpu=@(Get-CimInstance Win32_Processor); $pd=@{}; foreach($d in @(Get-PhysicalDisk)){ $pd[[string]$d.DeviceId]=[string]$d.MediaType }
[pscustomobject]@{
 manufacturer=$cs.Manufacturer; model=$cs.Model; domain=$cs.Domain; partOfDomain=[bool]$cs.PartOfDomain; memory=[int64]$cs.TotalPhysicalMemory
 hypervisor=[bool]$cs.HypervisorPresent; osName=$os.Caption; osBuild=$os.BuildNumber; productType=[int]$os.ProductType
 serial=$bios.SerialNumber; bios=($bios.Manufacturer+' '+$bios.SMBIOSBIOSVersion)
 sku=$cs.SystemSKUNumber; baseboard=$bb.Product; biosVersion=$bios.SMBIOSBIOSVersion
 cpu=$cpu[0].Name; cores=($cpu|Measure-Object NumberOfCores -Sum).Sum; threads=($cpu|Measure-Object NumberOfLogicalProcessors -Sum).Sum
 disks=@(Get-CimInstance Win32_DiskDrive|ForEach-Object{[pscustomobject]@{name=$_.DeviceID;model=$_.Model;size=[int64]$_.Size;media=$pd[[string]$_.Index];iface=$_.InterfaceType}})
 volumes=@(Get-CimInstance Win32_LogicalDisk -Filter 'DriveType=3'|ForEach-Object{[pscustomobject]@{mount=$_.DeviceID;fs=$_.FileSystem;size=[int64]$_.Size;free=[int64]$_.FreeSpace}})
 gpus=@(Get-CimInstance Win32_VideoController|ForEach-Object{$_.Name})
}|ConvertTo-Json -Depth 4 -Compress`

type cimInventory struct {
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	Domain       string `json:"domain"`
	PartOfDomain bool   `json:"partOfDomain"`
	Memory       int64  `json:"memory"`
	Hypervisor   bool   `json:"hypervisor"`
	OSName       string `json:"osName"`
	OSBuild      string `json:"osBuild"`
	ProductType  int    `json:"productType"`
	Serial       string `json:"serial"`
	BIOS         string `json:"bios"`
	SKU          string `json:"sku"`
	Baseboard    string `json:"baseboard"`
	BIOSVersion  string `json:"biosVersion"`
	CPU          string `json:"cpu"`
	Cores        int    `json:"cores"`
	Threads      int    `json:"threads"`
	Disks        []struct {
		Name  string `json:"name"`
		Model string `json:"model"`
		Size  int64  `json:"size"`
		Media string `json:"media"`
		Iface string `json:"iface"`
	} `json:"disks"`
	Volumes []struct {
		Mount string `json:"mount"`
		FS    string `json:"fs"`
		Size  int64  `json:"size"`
		Free  int64  `json:"free"`
	} `json:"volumes"`
	GPUs []string `json:"gpus"`
}

func runPowerShell(ctx context.Context, script string) ([]byte, error) {
	exe := filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`)
	cmd := exec.CommandContext(ctx, exe, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Output()
}

func regString(k registry.Key, name string) string {
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

func collectOS(cim cimInventory) agentproto.OSInfo {
	info := agentproto.OSInfo{Name: strings.TrimSpace(cim.OSName), Build: cim.OSBuild, Kind: "workstation"}
	if cim.ProductType == 2 || cim.ProductType == 3 {
		info.Kind = "server"
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		info.Version = regString(k, "DisplayVersion")
		if info.Version == "" {
			info.Version = regString(k, "ReleaseId")
		}
		if ubr, _, err := k.GetIntegerValue("UBR"); err == nil && info.Build != "" {
			info.Build += "." + strconv.FormatUint(ubr, 10)
		}
		if info.Name == "" {
			info.Name = regString(k, "ProductName")
		}
		k.Close()
	}
	info.DomainJoined = cim.PartOfDomain
	if cim.PartOfDomain {
		info.Domain = cim.Domain
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Group Policy\State\Machine`, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		info.OU = regString(k, "Distinguished-Name")
		k.Close()
	}
	return info
}

func collectHardware(cim cimInventory) agentproto.Hardware {
	hw := agentproto.Hardware{Manufacturer: strings.TrimSpace(cim.Manufacturer), Model: strings.TrimSpace(cim.Model), Serial: strings.TrimSpace(cim.Serial),
		BIOS: strings.TrimSpace(cim.BIOS), SystemSKU: strings.TrimSpace(cim.SKU), Baseboard: strings.TrimSpace(cim.Baseboard),
		BIOSVersion: strings.TrimSpace(cim.BIOSVersion), CPU: strings.TrimSpace(cim.CPU), CPUCores: cim.Cores, CPUThreads: cim.Threads, MemoryBytes: cim.Memory,
		GPUs: cim.GPUs, Network: networkInterfaces()}
	for _, v := range []string{"virtual", "vmware", "kvm", "qemu", "xen", "parallels"} {
		if strings.Contains(strings.ToLower(hw.Manufacturer+" "+hw.Model), v) {
			hw.Virtual = true
		}
	}
	for _, d := range cim.Disks {
		media := map[string]string{"3": "hdd", "4": "ssd", "HDD": "hdd", "SSD": "ssd"}[d.Media]
		if strings.EqualFold(d.Iface, "NVMe") || strings.Contains(strings.ToUpper(d.Model), "NVME") {
			media = "nvme"
		}
		if hw.Virtual && media == "" {
			media = "virtual"
		}
		hw.Disks = append(hw.Disks, agentproto.Disk{Name: d.Name, Model: strings.TrimSpace(d.Model), SizeBytes: d.Size, Media: media})
	}
	for _, v := range cim.Volumes {
		hw.Volumes = append(hw.Volumes, agentproto.Volume{Mount: v.Mount, FileSystem: v.FS, SizeBytes: v.Size, FreeBytes: v.Free})
	}
	return hw
}

// collectSoftware reads the uninstall registry keys (64-bit, 32-bit and the
// per-user keys of loaded profiles), like "Apps & features".
func collectSoftware() []agentproto.Software {
	var sw []agentproto.Software
	const uninstall = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
	read := func(root registry.Key, path string, access uint32, source string) {
		k, err := registry.OpenKey(root, path, registry.ENUMERATE_SUB_KEYS|access)
		if err != nil {
			return
		}
		defer k.Close()
		names, _ := k.ReadSubKeyNames(-1)
		for _, n := range names {
			sk, err := registry.OpenKey(k, n, registry.QUERY_VALUE|access)
			if err != nil {
				continue
			}
			name := regString(sk, "DisplayName")
			sysComp, _, _ := sk.GetIntegerValue("SystemComponent")
			parent := regString(sk, "ParentKeyName")
			if name != "" && sysComp != 1 && parent == "" {
				s := agentproto.Software{Name: name, Version: regString(sk, "DisplayVersion"), Publisher: regString(sk, "Publisher"), Source: source}
				if d := regString(sk, "InstallDate"); len(d) == 8 {
					s.InstalledOn = d[0:4] + "-" + d[4:6] + "-" + d[6:8]
				}
				if size, _, err := sk.GetIntegerValue("EstimatedSize"); err == nil {
					s.SizeBytes = int64(size) * 1024
				}
				if wi, _, _ := sk.GetIntegerValue("WindowsInstaller"); wi == 1 {
					s.Source = "msi"
				}
				sw = append(sw, s)
			}
			sk.Close()
		}
	}
	read(registry.LOCAL_MACHINE, uninstall, registry.WOW64_64KEY, "registry")
	read(registry.LOCAL_MACHINE, uninstall, registry.WOW64_32KEY, "registry")
	if users, err := registry.OpenKey(registry.USERS, "", registry.ENUMERATE_SUB_KEYS); err == nil {
		sids, _ := users.ReadSubKeyNames(-1)
		users.Close()
		for _, sid := range sids {
			if strings.HasPrefix(sid, "S-1-5-21-") && !strings.HasSuffix(sid, "_Classes") {
				read(registry.USERS, sid+`\`+uninstall, 0, "user")
			}
		}
	}
	return sortSoftware(sw)
}

func collectInventory(ctx context.Context) (agentproto.Inventory, error) {
	var cim cimInventory
	out, err := runPowerShell(ctx, inventoryScript)
	if err == nil {
		err = json.Unmarshal(out, &cim)
	}
	inv := agentproto.Inventory{OS: collectOS(cim), Hardware: collectHardware(cim), Software: collectSoftware()}
	inv.Hostname, _ = os.Hostname()
	if err != nil {
		return inv, fmt.Errorf("hardware inventory: %w", err)
	}
	return inv, nil
}

// fixedVolumes lists the local fixed drives (like Win32_LogicalDisk with
// DriveType 3) through the Win32 API, cheap enough for every heartbeat.
func fixedVolumes() []agentproto.Volume {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []agentproto.Volume
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		mount := string(rune('A'+i)) + ":"
		root, _ := windows.UTF16PtrFromString(mount + `\`)
		if windows.GetDriveType(root) != windows.DRIVE_FIXED {
			continue
		}
		var avail, total, free uint64
		if windows.GetDiskFreeSpaceEx(root, &avail, &total, &free) != nil || total == 0 {
			continue
		}
		fs := make([]uint16, windows.MAX_PATH+1)
		_ = windows.GetVolumeInformation(root, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs)))
		out = append(out, agentproto.Volume{Mount: mount, FileSystem: windows.UTF16ToString(fs), SizeBytes: int64(total), FreeBytes: int64(free)})
	}
	return out
}
