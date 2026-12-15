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
	"runtime"
	"strconv"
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

// migrationIsLink reports symbolic links, junctions and other reparse
// points that are not plain files to Go (ModeIrregular), for the restore's
// checks of what is in the way. The capture's walk uses migrationKind.
func migrationIsLink(fi fs.FileInfo) bool {
	if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return true
	}
	return fi.IsDir() && migrationAttrs(fi)&attrReparsePoint != 0
}

const (
	ioReparseTagCloud     = 0x9000001A // IO_REPARSE_TAG_CLOUD; _CLOUD_1.._CLOUD_F set bits 12-15
	ioReparseTagCloudMask = 0xFFFF0FFF
	ioReparseTagDedup     = 0x80000013
)

// migrationKind tells the walk what an entry is. Reparse points are left
// out, except those of the cloud filter (OneDrive and other sync clients
// keep ordinary folders and files with such a tag; what is only in the cloud
// has the recall attributes and is counted as cloud by the walk) and of
// data deduplication. Symbolic links and junctions are never followed.
func migrationKind(p string, fi fs.FileInfo) migKind {
	if fi.Mode()&fs.ModeSymlink != 0 {
		return migKindSkip
	}
	attrs := migrationAttrs(fi)
	if attrs&attrReparsePoint != 0 {
		tag := reparseTag(p)
		if tag&ioReparseTagCloudMask != ioReparseTagCloud && tag != ioReparseTagDedup {
			return migKindSkip
		}
		if attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
			return migKindDir
		}
		return migKindFile
	}
	switch {
	case fi.IsDir():
		return migKindDir
	case fi.Mode().IsRegular():
		return migKindFile
	}
	return migKindSkip
}

// reparseTag reads the reparse tag of an entry (0 when it cannot).
func reparseTag(p string) uint32 {
	ptr, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return 0
	}
	var d windows.Win32finddata
	h, err := windows.FindFirstFile(ptr, &d)
	if err != nil {
		return 0
	}
	_ = windows.FindClose(h)
	if d.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return 0
	}
	return d.Reserved0
}

// ---- privileges and file access ----

// The capture reads with SeBackupPrivilege and the restore writes with
// SeRestorePrivilege, so files whose ACL leaves out SYSTEM are not lost. Both
// open with FILE_FLAG_BACKUP_SEMANTICS (os.Open does for reads).
var (
	migrationCapturePrivileges = []string{"SeBackupPrivilege"}
	migrationRestorePrivileges = []string{"SeRestorePrivilege", "SeBackupPrivilege"}
)

// withMigrationPrivileges runs f on an OS thread of its own whose
// impersonation token has the privileges enabled. The rest of the agent
// keeps its token as it is (enabled backup and restore privileges let every
// file open bypass ACLs). f must open files on its own goroutine. Without
// the privileges f still runs.
func withMigrationPrivileges(names []string, f func() error) error {
	runtime.LockOSThread()
	if err := windows.ImpersonateSelf(windows.SecurityImpersonation); err != nil {
		runtime.UnlockOSThread()
		return f()
	}
	defer func() {
		// When the thread cannot drop the impersonation, it stays locked
		// and ends with the goroutine.
		if windows.RevertToSelf() == nil {
			runtime.UnlockOSThread()
		}
	}()
	var tok windows.Token
	if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, false, &tok); err == nil {
		for _, n := range names {
			var luid windows.LUID
			if windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(n), &luid) != nil {
				continue
			}
			tp := windows.Tokenprivileges{PrivilegeCount: 1}
			tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
			_ = windows.AdjustTokenPrivileges(tok, false, &tp, 0, nil, nil)
		}
		tok.Close()
	}
	return f()
}

var errMovedSinceWalk = errors.New("the path leads elsewhere than at the walk (a link in its place)")

// migrationOpener opens the files of a capture. Files open with backup
// semantics and for sequential reading. In a live copy (no shadow copy) a
// file opens deny-write, so it cannot change while it is read (a file that
// is open for writing counts as locked), and the file opened must be the
// one at the walked path: a link or junction that took the place of a file
// or folder since the walk is refused. A shadow copy does not change.
func migrationOpener(root string, live bool) func(string) (migFile, error) {
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE)
	base := strings.TrimRight(root, `\/`)
	var rootFinal string
	var rootErr error
	if live {
		share = windows.FILE_SHARE_READ
		rootFinal, rootErr = finalPathOf(base)
	}
	return func(p string) (migFile, error) {
		if rootErr != nil {
			return nil, rootErr
		}
		ptr, err := windows.UTF16PtrFromString(p)
		if err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(ptr, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: p, Err: err}
		}
		if live {
			got, err := finalPathByHandle(h)
			if err != nil || !strings.HasPrefix(p, base) || !strings.EqualFold(got, rootFinal+p[len(base):]) {
				windows.CloseHandle(h)
				return nil, &fs.PathError{Op: "open", Path: p, Err: errMovedSinceWalk}
			}
		}
		return os.NewFile(uintptr(h), p), nil
	}
}

// finalPathOf is the path of a file or folder with all links resolved.
func finalPathOf(p string) (string, error) {
	ptr, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(ptr, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return finalPathByHandle(h)
}

func finalPathByHandle(h windows.Handle) (string, error) {
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			return windows.UTF16ToString(buf[:n]), nil
		}
		if n > 1<<16 {
			return "", errors.New("path too long")
		}
		buf = make([]uint16, n+1)
	}
}

// The restore opens every file and folder it touches without following a
// link in the last part of the path, and then checks with
// GetFinalPathNameByHandle that the handle is at the path it must be (want,
// under the profile folder's final path). A link or junction that a process
// of the user put in place of a folder after the restore checked it would
// otherwise send a write, delete or attribute change of the restore (SYSTEM,
// SeRestorePrivilege) anywhere on the disk. The handle stays the object it
// was checked to be.

// migrationRealPath is the final path of the restore's profile folder.
func migrationRealPath(p string) (string, error) { return finalPathOf(p) }

// openChecked opens p (the entry itself, never a link's target) and checks
// that it is at want.
func openChecked(p, want string, access, share, disposition uint32) (windows.Handle, error) {
	ptr, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return windows.InvalidHandle, err
	}
	h, err := windows.CreateFile(ptr, access, share, nil, disposition,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err != nil {
		return windows.InvalidHandle, &fs.PathError{Op: "open", Path: p, Err: err}
	}
	if !handleAt(h, want) {
		if disposition == windows.CREATE_NEW {
			// Made by this call somewhere else: take it away again.
			_ = deleteByHandle(h)
		}
		windows.CloseHandle(h)
		return windows.InvalidHandle, &fs.PathError{Op: "open", Path: p, Err: errUnsafeDest}
	}
	return h, nil
}

// handleAt reports whether the open file or folder is at want. Names compare
// case-insensitively; a name that only differs in a way Windows folds and Go
// does not counts as elsewhere (the file is skipped, never misplaced).
func handleAt(h windows.Handle, want string) bool {
	got, err := finalPathByHandle(h)
	return err == nil && strings.EqualFold(got, want)
}

func deleteByHandle(h windows.Handle) error {
	del := byte(1) // FILE_DISPOSITION_INFO.DeleteFile
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &del, 1)
}

// fileBasicInfo is FILE_BASIC_INFO; zero fields are left as they are.
type fileBasicInfo struct {
	CreationTime, LastAccessTime, LastWriteTime, ChangeTime int64
	FileAttributes                                          uint32
	_                                                       uint32
}

func setBasicInfo(h windows.Handle, mtime time.Time, attrs uint32) error {
	var bi fileBasicInfo
	if !mtime.IsZero() {
		ft := windows.NsecToFiletime(mtime.UnixNano())
		bi.LastWriteTime = int64(ft.HighDateTime)<<32 | int64(ft.LowDateTime)
		bi.LastAccessTime = bi.LastWriteTime
	}
	bi.FileAttributes = attrs
	if bi.LastWriteTime == 0 && attrs == 0 {
		return nil
	}
	return windows.SetFileInformationByHandle(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&bi)), uint32(unsafe.Sizeof(bi)))
}

// migrationCreate opens a restored file for writing, empty. It opens with
// backup semantics (SeRestorePrivilege applies), does not follow a link that
// took the place of the file and refuses a file that is not at want.
func migrationCreate(p, want string) (*os.File, error) {
	// DELETE only for a new file: openChecked takes it away again when it
	// is in the wrong place.
	const access = windows.GENERIC_WRITE | windows.FILE_READ_ATTRIBUTES
	h, err := openChecked(p, want, access|windows.DELETE, windows.FILE_SHARE_READ, windows.CREATE_NEW)
	if errors.Is(err, windows.ERROR_FILE_EXISTS) {
		h, err = openChecked(p, want, access, windows.FILE_SHARE_READ, windows.OPEN_EXISTING)
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), p)
	if err := f.Truncate(0); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// migrationRemove deletes the entry at p (a link itself, not its target)
// when it is at want.
func migrationRemove(p, want string) error {
	h, err := openChecked(p, want, windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.OPEN_EXISTING)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	_ = setBasicInfo(h, time.Time{}, attrNormal) // a read-only file cannot be deleted
	return deleteByHandle(h)
}

// migrationSetInfo sets the time (when not zero) and the attributes (when
// not zero) of the entry at p when it is at want.
func migrationSetInfo(p, want string, mtime time.Time, attrs uint32) error {
	if mtime.IsZero() && attrs == 0 {
		return nil
	}
	h, err := openChecked(p, want, windows.FILE_READ_ATTRIBUTES|windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.OPEN_EXISTING)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return setBasicInfo(h, mtime, attrs)
}

// migrationCheckDir checks that a folder the restore made is at want.
func migrationCheckDir(p, want string) error {
	h, err := openChecked(p, want, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.OPEN_EXISTING)
	if err != nil {
		return err
	}
	windows.CloseHandle(h)
	return nil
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
	markMainProfile(out, deployAdminSIDs(out))
	return out, nil
}

// deployAdminSIDs finds the local accounts among the profiles that an OS
// deployment made as its administrator: their comment is
// agentproto.OSDAdminComment (unattend.xml sets it).
func deployAdminSIDs(list []agentproto.MigrationProfile) map[string]bool {
	out := map[string]bool{}
	for _, p := range list {
		if p.AccountType != agentproto.AccountLocal || p.UserName == "" {
			continue
		}
		name, err := windows.UTF16PtrFromString(accountPart(p.UserName))
		if err != nil {
			continue
		}
		var buf *byte
		if windows.NetUserGetInfo(nil, name, 10, &buf) != nil || buf == nil {
			continue
		}
		info := (*windows.UserInfo10)(unsafe.Pointer(buf))
		if info.Comment != nil && windows.UTF16PtrToString(info.Comment) == agentproto.OSDAdminComment {
			out[strings.ToUpper(p.SID)] = true
		}
		_ = windows.NetApiBufferFree(buf)
	}
	return out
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
	raw, err := runPowerShell(cctx, groupMembersScript(groupRef{sid: adminsSID}))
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

// localUserRE is a local account name Windows accepts; control characters and
// the typographic single quotes are left out too (the name goes into a
// PowerShell script, quoted with psq).
var localUserRE = regexp.MustCompile(`^[^"/\\\[\]:;|=,+*?<>@\x00-\x1f\x{2018}-\x{201b}]{1,20}$`)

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
			s, _, typ, err := windows.LookupSID("", full)
			if err != nil {
				if r.Password == "" {
					return restoreTarget{}, "", errors.New("no password to make the local account again")
				}
				if err := createLocalUser(ctx, user, r.Password); err != nil {
					return restoreTarget{}, "", fmt.Errorf("making the local account %s: %w", user, err)
				}
				if s, _, typ, err = windows.LookupSID("", full); err != nil {
					return restoreTarget{}, "", fmt.Errorf("the new account %s does not resolve: %w", user, err)
				}
			}
			sid = s.String()
			// The name comes from the source device: never a group or a
			// built-in account (Administrator, Guest, DefaultAccount, ...).
			if typ != windows.SidTypeUser || sidRID(sid) < 1000 {
				return restoreTarget{}, "", fmt.Errorf("cannot restore to the local account %s: not an ordinary user account", user)
			}
			same = strings.EqualFold(sid, r.UserSID)
			// Group memberships only for an account the migration made (now
			// or in an earlier try): an account of that name that was
			// already there keeps its groups, so a restore never makes an
			// existing account an administrator.
			if localUserComment(user) == migrationAccountComment {
				if err := addToLocalGroup(usersSID, s); err != nil {
					return restoreTarget{}, "", fmt.Errorf("adding %s to Users: %w", user, err)
				}
				if r.WasAdmin && r.Options.RestoreAdmin {
					if err := addToLocalGroup(adminsSID, s); err != nil {
						return restoreTarget{}, "", fmt.Errorf("adding %s to Administrators: %w", user, err)
					}
				}
			}
		case r.AccountType == agentproto.AccountLocal:
			return restoreTarget{}, agentproto.WaitAccountMissing, nil
		default:
			return restoreTarget{}, agentproto.WaitAccountUnknown, nil
		}
	}
	if strings.EqualFold(sid, r.UserSID) {
		// The SID and name come from the source device. A hostile source
		// could name "jan" but send an administrator's SID, so that his
		// profile gets the source's registry and startup files: the name the
		// SID resolves to here must be the name the capture reported, and
		// the built-in Administrator is never a target.
		if sidRID(sid) == 500 {
			return restoreTarget{}, "", errors.New("cannot restore to the built-in Administrator account")
		}
		if got := sidName(sid); !strings.EqualFold(accountPart(got), accountPart(r.UserName)) {
			return restoreTarget{}, "", fmt.Errorf("the account %s here is %s, not %s as captured", sid, got, r.UserName)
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
	comment, _ := windows.UTF16PtrFromString(migrationAccountComment)
	info := userInfo1{Name: namePtr, Password: pwPtr, Priv: userPrivUser, Comment: comment, Flags: ufScript | ufNormalAccount}
	var parmErr uint32
	rc, _, _ := procNetUserAdd.Call(0, 1, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&parmErr)))
	if rc == nerrUserExists {
		return nil // made meanwhile by someone else: leave it as it is
	}
	if rc != 0 {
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

// migrationAccountComment is the description of a local account that a
// restore made again; only such an account gets group memberships.
const migrationAccountComment = "Made again by FleetWarden profile migration"

// localUserComment is the description of a local account ("" when unknown).
func localUserComment(user string) string {
	name, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return ""
	}
	var buf *byte
	if windows.NetUserGetInfo(nil, name, 10, &buf) != nil || buf == nil {
		return ""
	}
	defer windows.NetApiBufferFree(buf)
	info := (*windows.UserInfo10)(unsafe.Pointer(buf))
	if info.Comment == nil {
		return ""
	}
	return windows.UTF16PtrToString(info.Comment)
}

// sidRID is the last part of a SID (0 when it has none).
func sidRID(sid string) uint64 {
	i := strings.LastIndex(sid, "-")
	if i < 0 {
		return 0
	}
	n, _ := strconv.ParseUint(sid[i+1:], 10, 32)
	return n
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

// FinishRestore makes the user owner of everything in the profile. It walks
// the profile itself instead of icacls /T, which goes into junctions: a
// junction the user put in the profile would otherwise give the user
// ownership of whatever it points to. Links are not followed, and every
// entry is changed through a handle checked to be in the profile.
func (winMigration) FinishRestore(ctx context.Context, t restoreTarget) error {
	if !agentproto.ValidSID(t.SID) {
		return errors.New("invalid SID")
	}
	sid, err := windows.StringToSid(t.SID)
	if err != nil {
		return err
	}
	root := strings.TrimRight(t.Path, `\/`)
	realRoot, err := finalPathOf(root)
	if err != nil {
		return err
	}
	failed := 0
	err = withMigrationPrivileges(migrationRestorePrivileges, func() error {
		return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			if err != nil {
				failed++
				return nil
			}
			if !strings.HasPrefix(p, root) {
				failed++
				return nil
			}
			if err := setOwnerChecked(p, realRoot+p[len(root):], sid); err != nil {
				failed++
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("could not set the owner of %d entries", failed)
	}
	return nil
}

// setOwnerChecked makes sid the owner of the entry at p (a link itself, not
// its target) when it is at want.
func setOwnerChecked(p, want string, sid *windows.SID) error {
	h, err := openChecked(p, want, windows.WRITE_OWNER|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.OPEN_EXISTING)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, sid, nil, nil, nil)
}
