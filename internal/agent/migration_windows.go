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
	"regexp"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

const profileListKey = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList`

// Well-known group SIDs; their names depend on the language of Windows.
const usersSID = "S-1-5-32-545"

var (
	modNetapi32                 = windows.NewLazySystemDLL("netapi32.dll")
	procNetUserAdd              = modNetapi32.NewProc("NetUserAdd")
	procNetLocalGroupAddMembers = modNetapi32.NewProc("NetLocalGroupAddMembers")
	modUserenv                  = windows.NewLazySystemDLL("userenv.dll")
	procCreateProfile           = modUserenv.NewProc("CreateProfile")
)

type winMigration struct{}

func platformMigration() migrationPlatform { return winMigration{} }

// ---- file attributes ----

func migrationAttrs(fi fs.FileInfo) uint32 {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		return d.FileAttributes
	}
	return 0
}

// migrationIsLink reports symbolic links, junctions and folders that are
// reparse points. Files with other reparse tags (a OneDrive file that is on
// disk, deduplicated files) read like normal files and are copied.
func migrationIsLink(fi fs.FileInfo) bool {
	if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return true
	}
	// TODO(DevPiet): the OneDrive root folder is a reparse point too, so
	// with SkipOneDrive off it is still left out.
	return fi.IsDir() && migrationAttrs(fi)&attrReparsePoint != 0
}

func migrationSetAttrs(p string, attrs uint32) error {
	ptr, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return err
	}
	if attrs == 0 {
		attrs = attrNormal
	}
	return windows.SetFileAttributes(ptr, attrs)
}

// ---- profiles ----

func (winMigration) Profiles(ctx context.Context) ([]agentproto.MigrationProfile, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, profileListKey, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return nil, fmt.Errorf("reading the profile list: %w", err)
	}
	defer k.Close()
	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil, fmt.Errorf("reading the profile list: %w", err)
	}
	machine := machineSID()
	admins := localAdminSIDs(ctx)
	var out []agentproto.MigrationProfile
	for _, sid := range names {
		// Only users: S-1-5-21 (local and domain) and S-1-12-1 (Entra ID).
		// This leaves out SYSTEM, LocalService, NetworkService and the
		// service and app pool profiles. ".bak" keys are broken copies.
		if !agentproto.ValidSID(sid) || !(strings.HasPrefix(sid, "S-1-5-21-") || strings.HasPrefix(sid, "S-1-12-1-")) {
			continue
		}
		sk, err := registry.OpenKey(k, sid, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		p, _, err := sk.GetStringValue("ProfileImagePath")
		if err == nil {
			p, _ = registry.ExpandString(p)
		}
		high, _, herr := sk.GetIntegerValue("LocalProfileLoadTimeHigh")
		low, _, lerr := sk.GetIntegerValue("LocalProfileLoadTimeLow")
		sk.Close()
		if p == "" {
			continue
		}
		prof := agentproto.MigrationProfile{SID: sid, Path: p, UserName: sidName(sid), AccountType: accountTypeOf(sid, machine),
			Admin: admins[strings.ToUpper(sid)], Loaded: profileLoaded(sid)}
		if herr == nil && lerr == nil && (high != 0 || low != 0) {
			ft := windows.Filetime{HighDateTime: uint32(high), LowDateTime: uint32(low)}
			t := time.Unix(0, ft.Nanoseconds()).UTC()
			prof.LastUsed = &t
		} else if fi, err := os.Stat(filepath.Join(p, "NTUSER.DAT")); err == nil {
			t := fi.ModTime().UTC()
			prof.LastUsed = &t
		}
		out = append(out, prof)
	}
	markMainProfile(out)
	return out, nil
}

// sidName is DOMAIN\user, or "" when the SID does not resolve.
func sidName(sid string) string {
	s, err := windows.StringToSid(sid)
	if err != nil {
		return ""
	}
	acc, dom, _, err := s.LookupAccount("")
	if err != nil {
		return ""
	}
	if dom == "" {
		return acc
	}
	return dom + `\` + acc
}

// machineSID is the SID of the local account domain (S-1-5-21-a-b-c).
func machineSID() string {
	s, _, _, err := windows.LookupSID("", windowsComputerName())
	if err != nil {
		return ""
	}
	return s.String()
}

func accountTypeOf(sid, machine string) string {
	switch {
	case strings.HasPrefix(sid, "S-1-12-1-"):
		return agentproto.AccountEntra
	case machine != "" && sidDomain(sid) == strings.ToUpper(machine):
		return agentproto.AccountLocal
	}
	return agentproto.AccountDomain
}

// sidDomain is the SID without its last part (the RID).
func sidDomain(sid string) string {
	if i := strings.LastIndex(sid, "-"); i > 0 {
		return strings.ToUpper(sid[:i])
	}
	return ""
}

func profileLoaded(sid string) bool {
	k, err := registry.OpenKey(registry.USERS, sid, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	k.Close()
	return true
}

// localAdminSIDs lists the direct members of the local Administrators group.
func localAdminSIDs(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	raw, err := runPowerShell(cctx, adminMembersScript)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if sid, _, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
			out[strings.ToUpper(sid)] = true
		}
	}
	return out
}

// ---- shadow copy ----

var (
	shadowIDRE     = regexp.MustCompile(`^\{[0-9A-Fa-f-]{36}\}$`)
	shadowDeviceRE = regexp.MustCompile(`^\\\\\?\\GLOBALROOT\\Device\\HarddiskVolumeShadowCopy[0-9]+$`)
)

// Snapshot makes a client-accessible shadow copy of the profile's volume.
func (winMigration) Snapshot(ctx context.Context, profilePath string) (string, func(), error) {
	vol := filepath.VolumeName(profilePath)
	if len(vol) != 2 || vol[1] != ':' {
		return "", nil, fmt.Errorf("the profile %s is not on a drive letter", profilePath)
	}
	letter := strings.ToUpper(vol[:1])
	if letter < "A" || letter > "Z" {
		return "", nil, fmt.Errorf("invalid drive %s", vol)
	}
	script := `$ErrorActionPreference = 'Stop'
$r = Invoke-CimMethod -ClassName Win32_ShadowCopy -MethodName Create -Arguments @{Volume = '` + letter + `:\'; Context = 'ClientAccessible'}
if ($r.ReturnValue -ne 0) { throw "Win32_ShadowCopy.Create returned $($r.ReturnValue)" }
$s = Get-CimInstance -ClassName Win32_ShadowCopy -Filter "ID='$($r.ShadowID)'"
"$($s.ID)|$($s.DeviceObject)"`
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	raw, err := runPowerShell(cctx, script)
	cancel()
	if err != nil {
		return "", nil, fmt.Errorf("making a shadow copy: %w", psError(err))
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	id, dev, _ := strings.Cut(strings.TrimSpace(lines[len(lines)-1]), "|")
	if !shadowIDRE.MatchString(id) || !shadowDeviceRE.MatchString(dev) {
		return "", nil, fmt.Errorf("unexpected shadow copy answer %q", truncate(string(raw), 200))
	}
	cleanup := func() { deleteShadowCopy(id) }
	root := dev + profilePath[len(vol):]
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		cleanup()
		return "", nil, fmt.Errorf("the shadow copy cannot be read at %s: %v", root, err)
	}
	return root, cleanup, nil
}

// deleteShadowCopy removes the shadow copy, also when the job was canceled.
func deleteShadowCopy(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, _ = runPowerShell(ctx, `Get-CimInstance -ClassName Win32_ShadowCopy -Filter "ID='`+id+`'" | Remove-CimInstance`)
}

// psError adds what PowerShell wrote to stderr.
func psError(err error) error {
	var ex *exec.ExitError
	if errors.As(err, &ex) && len(ex.Stderr) > 0 {
		return fmt.Errorf("%w: %s", err, truncate(strings.TrimSpace(string(ex.Stderr)), 300))
	}
	return err
}

// ---- restore ----

// setupInProgress reports whether Windows setup (OOBE) still runs.
func setupInProgress() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\Setup`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return false
	}
	defer k.Close()
	for _, name := range []string{"SystemSetupInProgress", "OOBEInProgress"} {
		if v, _, err := k.GetIntegerValue(name); err == nil && v != 0 {
			return true
		}
	}
	return false
}

var localUserRE = regexp.MustCompile(`^[^"/\\\[\]:;|=,+*?<>@]{1,20}$`)

func (winMigration) PrepareRestore(ctx context.Context, r agentproto.MigrationRestore) (restoreTarget, string, error) {
	if setupInProgress() {
		return restoreTarget{}, agentproto.WaitSetupInProgress, nil
	}
	sid, same := r.UserSID, true
	if sidName(sid) == "" {
		switch {
		case r.AccountType == agentproto.AccountLocal && r.Options.RecreateLocalAccount:
			user := accountPart(r.UserName)
			if !localUserRE.MatchString(user) || strings.TrimRight(user, ". ") == "" {
				return restoreTarget{}, "", fmt.Errorf("cannot make the local account %q again: invalid name", r.UserName)
			}
			full := windowsComputerName() + `\` + user
			s, _, _, err := windows.LookupSID("", full)
			if err != nil {
				if r.Password == "" {
					return restoreTarget{}, "", errors.New("no password to make the local account again")
				}
				if err := createLocalUser(ctx, user, r.Password); err != nil {
					return restoreTarget{}, "", fmt.Errorf("making the local account %s: %w", user, err)
				}
				if s, _, _, err = windows.LookupSID("", full); err != nil {
					return restoreTarget{}, "", fmt.Errorf("the new account %s does not resolve: %w", user, err)
				}
			}
			sid = s.String()
			same = strings.EqualFold(sid, r.UserSID)
			if err := addToLocalGroup(usersSID, s); err != nil {
				return restoreTarget{}, "", fmt.Errorf("adding %s to Users: %w", user, err)
			}
			if r.WasAdmin && r.Options.RestoreAdmin {
				if err := addToLocalGroup(adminsSID, s); err != nil {
					return restoreTarget{}, "", fmt.Errorf("adding %s to Administrators: %w", user, err)
				}
			}
		case r.AccountType == agentproto.AccountLocal:
			return restoreTarget{}, agentproto.WaitAccountMissing, nil
		default:
			return restoreTarget{}, agentproto.WaitAccountUnknown, nil
		}
	}
	if profileLoaded(sid) {
		return restoreTarget{}, agentproto.WaitUserLoggedOn, nil
	}
	p, err := profilePathFor(sid, accountPart(r.UserName))
	if err != nil {
		return restoreTarget{}, "", err
	}
	return restoreTarget{Path: p, SID: sid, SameSID: same}, "", nil
}

// profilePathFor returns the profile folder of the account and makes the
// profile when there is none.
func profilePathFor(sid, user string) (string, error) {
	if p := registeredProfilePath(sid); p != "" {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			return p, nil
		}
	}
	sidPtr, err := windows.UTF16PtrFromString(sid)
	if err != nil {
		return "", err
	}
	userPtr, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, windows.MAX_PATH)
	hr, _, _ := procCreateProfile.Call(uintptr(unsafe.Pointer(sidPtr)), uintptr(unsafe.Pointer(userPtr)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	switch uint32(hr) {
	case 0:
		return windows.UTF16ToString(buf), nil
	case 0x800700B7: // already exists
		if p := registeredProfilePath(sid); p != "" {
			return p, nil
		}
	}
	return "", fmt.Errorf("CreateProfile failed: 0x%08X", uint32(hr))
}

func registeredProfilePath(sid string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, profileListKey+`\`+sid, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer k.Close()
	p, _, err := k.GetStringValue("ProfileImagePath")
	if err != nil {
		return ""
	}
	p, _ = registry.ExpandString(p)
	return p
}

// userInfo1 is USER_INFO_1.
type userInfo1 struct {
	Name        *uint16
	Password    *uint16
	PasswordAge uint32
	Priv        uint32
	HomeDir     *uint16
	Comment     *uint16
	Flags       uint32
	ScriptPath  *uint16
}

const (
	userPrivUser     = 1
	ufScript         = 0x1
	ufNormalAccount  = 0x200
	nerrUserExists   = 2224
	errMemberInAlias = 1378
)

// createLocalUser makes a local account with the one-time password. The
// password only goes to the API, never on a command line. The user must
// change it at the first sign-in.
func createLocalUser(ctx context.Context, user, password string) error {
	namePtr, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return err
	}
	pwPtr, err := windows.UTF16PtrFromString(password)
	if err != nil {
		return err
	}
	comment, _ := windows.UTF16PtrFromString("Made again by FleetWarden profile migration")
	info := userInfo1{Name: namePtr, Password: pwPtr, Priv: userPrivUser, Comment: comment, Flags: ufScript | ufNormalAccount}
	var parmErr uint32
	rc, _, _ := procNetUserAdd.Call(0, 1, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&parmErr)))
	if rc != 0 && rc != nerrUserExists {
		return fmt.Errorf("NetUserAdd: %w", syscall.Errno(rc))
	}
	// PasswordExpired is not in the small USER_INFO levels; ADSI sets it.
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	script := `$ErrorActionPreference = 'Stop'
$u = [ADSI]("WinNT://$env:COMPUTERNAME/" + ` + psq(user) + ` + ",user")
$u.PasswordExpired = 1
$u.SetInfo()`
	if _, err := runPowerShell(cctx, script); err != nil {
		return fmt.Errorf("setting 'must change password': %w", err)
	}
	return nil
}

// addToLocalGroup adds an account to a local group named by its SID.
func addToLocalGroup(groupSID string, member *windows.SID) error {
	gs, err := windows.StringToSid(groupSID)
	if err != nil {
		return err
	}
	name, _, _, err := gs.LookupAccount("")
	if err != nil {
		return fmt.Errorf("group %s: %w", groupSID, err)
	}
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	m := struct{ SID *windows.SID }{member} // LOCALGROUP_MEMBERS_INFO_0
	rc, _, _ := procNetLocalGroupAddMembers.Call(0, uintptr(unsafe.Pointer(namePtr)), 0, uintptr(unsafe.Pointer(&m)), 1)
	if rc != 0 && rc != errMemberInAlias {
		return fmt.Errorf("NetLocalGroupAddMembers: %w", syscall.Errno(rc))
	}
	return nil
}

// FinishRestore makes the user owner of everything in the profile.
func (winMigration) FinishRestore(ctx context.Context, t restoreTarget) error {
	if !agentproto.ValidSID(t.SID) {
		return errors.New("invalid SID")
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe")
	out, err := hiddenCommand(cctx, exe, t.Path, "/setowner", "*"+t.SID, "/T", "/C", "/Q").CombinedOutput()
	if err != nil {
		return fmt.Errorf("icacls: %v: %s", err, truncate(strings.TrimSpace(string(out)), 300))
	}
	return nil
}
