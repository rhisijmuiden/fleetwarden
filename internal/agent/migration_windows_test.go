//go:build windows

package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// These tests need an elevated prompt (the CI runner is): shadow copies,
// local accounts and CreateProfile are admin-only.

func TestMigrationWindowsProfiles(t *testing.T) {
	list, err := winMigration{}.Profiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 {
		t.Fatal("no profiles")
	}
	mains := 0
	for _, p := range list {
		t.Logf("%s %q %s %s loaded=%v admin=%v main=%v last=%v", p.SID, p.UserName, p.AccountType, p.Path, p.Loaded, p.Admin, p.Main, p.LastUsed)
		if !agentproto.ValidSID(p.SID) || p.Path == "" || p.AccountType == "" {
			t.Errorf("incomplete profile %+v", p)
		}
		if p.Main {
			mains++
		}
	}
	if mains > 1 {
		t.Errorf("%d main profiles", mains)
	}
}

func TestMigrationWindowsShadowCopyRoundTrip(t *testing.T) {
	src, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, src, "Documents/a.txt", "alpha")
	writeTestFile(t, src, "Documents/hidden.txt", "secret")
	writeTestFile(t, src, "AppData/Roaming/x.json", "{}")
	writeTestFile(t, src, "AppData/Local/Temp/junk.tmp", "junk")
	hidden := filepath.Join(src, "Documents", "hidden.txt")
	if err := migrationSetAttrs(hidden, attrHidden|attrReadOnly); err != nil {
		t.Fatal(err)
	}
	// A junction like "Application Data" must not be followed.
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(src, "Application Data"), filepath.Join(src, "AppData")).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v %s", err, out)
	}

	root, cleanup, err := winMigration{}.Snapshot(context.Background(), src)
	if err != nil {
		t.Fatalf("shadow copy: %v", err)
	}
	defer cleanup()
	if !strings.HasPrefix(root, `\\?\GLOBALROOT\Device\HarddiskVolumeShadowCopy`) {
		t.Errorf("root %s", root)
	}
	// A file made after the shadow copy is not in it.
	writeTestFile(t, src, "Documents/later.txt", "after")

	prog := newMigProgress()
	entries, err := scanProfile(context.Background(), root, agentproto.DefaultMigrationOptions(), prog)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]migEntry{}
	for _, e := range entries {
		names[e.rel] = e
	}
	for _, want := range []string{"Documents", "Documents/a.txt", "Documents/hidden.txt", "AppData/Roaming/x.json"} {
		if _, ok := names[want]; !ok {
			t.Errorf("%s missing from the scan", want)
		}
	}
	for n := range names {
		if strings.HasPrefix(n, "Application Data") || strings.Contains(n, "Temp") || strings.Contains(n, "later") {
			t.Errorf("%s in the scan", n)
		}
	}
	if names["Documents/hidden.txt"].attrs&attrHidden == 0 {
		t.Error("hidden attribute not read")
	}

	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	srv := &fakeMigrationServer{t: t, pub: pub, id: 11}
	hs := httptest.NewServer(srv)
	defer hs.Close()
	a := &Agent{StateDir: t.TempDir()}
	a.init()
	a.cfg = Config{Server: hs.URL, DeviceID: "dev-1", PrivateKey: key.Seed()}
	size, sum, err := a.captureStream(context.Background(), 11, root, agentproto.DefaultMigrationOptions(), migrationOpener(root, false), 1<<30, prog)
	if err != nil {
		t.Fatal(err)
	}
	cleanup()

	dst := t.TempDir()
	r := agentproto.MigrationRestore{ID: 11, Size: size, SHA256: sum}
	if err := a.restoreStream(context.Background(), r, restoreTarget{Path: dst, SameSID: true}, newMigProgress()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "Documents", "a.txt")); string(b) != "alpha" {
		t.Errorf("a.txt = %q", b)
	}
	p, _ := windows.UTF16PtrFromString(filepath.Join(dst, "Documents", "hidden.txt"))
	attrs, err := windows.GetFileAttributes(p)
	if err != nil || attrs&(attrHidden|attrReadOnly) != attrHidden|attrReadOnly {
		t.Errorf("attributes %#x %v", attrs, err)
	}
	// Restoring over it again works although the file is read-only.
	if err := a.restoreStream(context.Background(), r, restoreTarget{Path: dst, SameSID: true}, newMigProgress()); err != nil {
		t.Fatal(err)
	}
}

// The capture reads a file whose ACL grants nobody anything, with
// SeBackupPrivilege on its own thread; the rest of the process does not get
// the privilege.
func TestMigrationWindowsBackupPrivilege(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "locked.txt", "only with backup semantics")
	p := filepath.Join(dir, "locked.txt")
	// An ACL without entries (revision 2, size 8, no ACEs): nobody gets access.
	emptyACL := [8]byte{2, 0, 8, 0, 0, 0, 0, 0}
	empty := (*windows.ACL)(unsafe.Pointer(&emptyACL[0]))
	if err := windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, empty, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Inherit from the folder again, so the clean-up can remove it.
		_ = windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT,
			windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, nil, nil)
	})
	if _, err := os.ReadFile(p); err == nil {
		t.Skip("the empty DACL does not stop this account")
	}
	var got []byte
	err := withMigrationPrivileges(migrationCapturePrivileges, func() error {
		f, err := migrationOpener(dir, false)(p)
		if err != nil {
			return err
		}
		defer f.Close()
		got, err = io.ReadAll(f)
		return err
	})
	if err != nil || string(got) != "only with backup semantics" {
		t.Fatalf("read with backup privilege: %q %v", got, err)
	}
	if _, err := os.ReadFile(p); err == nil {
		t.Error("the privilege leaked to the rest of the process")
	}
}

// In a live copy a file that is open for writing is not read, and a
// junction that replaced a folder since the walk is refused.
func TestMigrationWindowsLiveOpener(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "Documents/a.txt", "mine")
	writeTestFile(t, other, "a.txt", "someone else's")
	open := migrationOpener(root, true)
	f, err := open(filepath.Join(root, "Documents", "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	f.Close()

	w, err := os.OpenFile(filepath.Join(root, "Documents", "a.txt"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if f, err := open(filepath.Join(root, "Documents", "a.txt")); err == nil {
		f.Close()
		t.Error("opened a file that is open for writing")
	}
	w.Close()

	if err := os.RemoveAll(filepath.Join(root, "Documents")); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(root, "Documents"), other).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v %s", err, out)
	}
	if f, err := open(filepath.Join(root, "Documents", "a.txt")); err == nil || !errors.Is(err, errMovedSinceWalk) {
		if f != nil {
			f.Close()
		}
		t.Errorf("through a junction: %v", err)
	}
}

func TestMigrationWindowsLocalAccount(t *testing.T) {
	var rb [4]byte
	_, _ = rand.Read(rb[:])
	user := "fwmig" + hex.EncodeToString(rb[:])
	pw := "Fw!" + hex.EncodeToString(rb[:]) + "aA1-" + time.Now().Format("150405")
	t.Cleanup(func() {
		script := `$sid = (Get-LocalUser -Name ` + psq(user) + ` -ErrorAction SilentlyContinue).SID.Value
if ($sid) { Get-CimInstance -ClassName Win32_UserProfile | Where-Object SID -eq $sid | Remove-CimInstance -ErrorAction SilentlyContinue }
Remove-LocalUser -Name ` + psq(user) + ` -ErrorAction SilentlyContinue`
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if out, err := runPowerShell(ctx, script); err != nil {
			t.Logf("cleanup: %v %s", err, out)
		}
	})
	r := agentproto.MigrationRestore{ID: 1, UserSID: "S-1-5-21-1111111111-2222222222-3333333333-1001", UserName: `OLDPC\` + user,
		AccountType: agentproto.AccountLocal, WasAdmin: true, Password: pw,
		Options: agentproto.MigrationOptions{RecreateLocalAccount: true, RestoreAdmin: false}}

	if setupInProgress() {
		t.Skip("Windows setup is in progress on this machine")
	}
	// Without permission to make the account again it waits.
	noRecreate := r
	noRecreate.Options.RecreateLocalAccount = false
	if _, reason, err := (winMigration{}).PrepareRestore(context.Background(), noRecreate); err != nil || reason != agentproto.WaitAccountMissing {
		t.Fatalf("reason %q err %v", reason, err)
	}
	target, reason, err := winMigration{}.PrepareRestore(context.Background(), r)
	if err != nil || reason != "" {
		t.Fatalf("reason %q err %v", reason, err)
	}
	t.Logf("target %+v", target)
	if target.SameSID || !agentproto.ValidSID(target.SID) || target.SID == r.UserSID {
		t.Errorf("target %+v", target)
	}
	if fi, err := os.Stat(target.Path); err != nil || !fi.IsDir() {
		t.Fatalf("profile folder: %v", err)
	}
	if name := sidName(target.SID); !strings.EqualFold(accountPart(name), user) {
		t.Errorf("new SID resolves to %q", name)
	}
	out, _ := runPowerShell(context.Background(), `(Get-LocalGroupMember -SID S-1-5-32-544 | Where-Object { $_.SID.Value -eq '`+target.SID+`' }).Count`)
	if strings.TrimSpace(string(out)) != "0" && strings.TrimSpace(string(out)) != "" {
		t.Errorf("added to Administrators without RestoreAdmin: %q", out)
	}

	// Again (agent restart): the account exists, same SID and folder.
	again, reason, err := winMigration{}.PrepareRestore(context.Background(), r)
	if err != nil || reason != "" || again.SID != target.SID || !strings.EqualFold(again.Path, target.Path) {
		t.Fatalf("second prepare %+v %q %v", again, reason, err)
	}

	// Fill it and give it to the user.
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "Documents/", Typeflag: tar.TypeDir, Mode: 0o755})
	_ = tw.WriteHeader(&tar.Header{Name: "Documents/restored.txt", Typeflag: tar.TypeReg, Size: 2, Mode: 0o644})
	_, _ = tw.Write([]byte("ok"))
	_ = tw.WriteHeader(&tar.Header{Name: "NTUSER.DAT", Typeflag: tar.TypeReg, Size: 4, Mode: 0o644})
	_, _ = tw.Write([]byte("hive"))
	_ = tw.Close()
	before, _ := os.ReadFile(filepath.Join(target.Path, "NTUSER.DAT"))
	if err := extractMigrationTar(context.Background(), &buf, target.Path, target.SameSID, newMigProgress()); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(target.Path, "NTUSER.DAT")); !bytes.Equal(before, after) {
		t.Error("NTUSER.DAT replaced for a new SID")
	}
	if err := (winMigration{}).FinishRestore(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(filepath.Join(target.Path, "Documents", "restored.txt"), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner.String() != target.SID {
		t.Errorf("owner %v, want %s (%v)", owner, target.SID, err)
	}
}

// A junction that takes the place of a folder the restore already checked
// must not send its writes, deletes or attribute changes elsewhere.
func TestMigrationWindowsRestoreRefusesJunction(t *testing.T) {
	dst, outside := t.TempDir(), t.TempDir()
	realDst, err := migrationRealPath(dst)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(dst, "Documents"), outside).CombinedOutput(); err != nil {
		t.Skipf("mklink /J: %v %s", err, out)
	}
	keep := filepath.Join(outside, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := func(rel string) string { return realDst + `\` + filepath.FromSlash(rel) }
	err = withMigrationPrivileges(migrationRestorePrivileges, func() error {
		if f, err := migrationCreate(filepath.Join(dst, "Documents", "new.txt"), want("Documents/new.txt")); err == nil {
			f.Close()
			t.Error("created a file through a junction")
		}
		if f, err := migrationCreate(filepath.Join(dst, "Documents", "keep.txt"), want("Documents/keep.txt")); err == nil {
			f.Close()
			t.Error("opened a file through a junction")
		}
		if err := migrationRemove(filepath.Join(dst, "Documents", "keep.txt"), want("Documents/keep.txt")); err == nil {
			t.Error("removed a file through a junction")
		}
		if err := migrationSetInfo(filepath.Join(dst, "Documents", "keep.txt"), want("Documents/keep.txt"), time.Time{}, attrHidden); err == nil {
			t.Error("changed attributes through a junction")
		}
		// In place, the same calls work.
		f, err := migrationCreate(filepath.Join(dst, "a.txt"), want("a.txt"))
		if err != nil {
			return err
		}
		_, _ = f.Write([]byte("a"))
		f.Close()
		if err := migrationSetInfo(filepath.Join(dst, "a.txt"), want("a.txt"), time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC), attrReadOnly); err != nil {
			return err
		}
		return migrationRemove(filepath.Join(dst, "a.txt"), want("a.txt"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); err == nil {
		t.Error("a file made through the junction was left there")
	}
	if b, _ := os.ReadFile(keep); string(b) != "keep" {
		t.Errorf("the file outside changed: %q", b)
	}
	if fi, err := os.Stat(keep); err != nil || migrationAttrs(fi)&attrHidden != 0 {
		t.Errorf("the file outside: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "a.txt")); err == nil {
		t.Error("a.txt was not removed")
	}
}

// The account name comes from the source device: a built-in account of this
// machine (here Guest) is never made again, put in groups or restored to.
func TestMigrationWindowsRefusesBuiltinAccount(t *testing.T) {
	if setupInProgress() {
		t.Skip("Windows setup is in progress on this machine")
	}
	m := machineSID()
	guest := accountPart(sidName(m + "-501"))
	if m == "" || guest == "" {
		t.Skip("no Guest account here")
	}
	r := agentproto.MigrationRestore{ID: 1, UserSID: "S-1-5-21-1111111111-2222222222-3333333333-1001", UserName: `OLDPC\` + guest,
		AccountType: agentproto.AccountLocal, WasAdmin: true, Password: "Fw!unused-aA1",
		Options: agentproto.MigrationOptions{RecreateLocalAccount: true, RestoreAdmin: true}}
	if _, reason, err := (winMigration{}).PrepareRestore(context.Background(), r); err == nil {
		t.Fatalf("restore to %s allowed (reason %q)", guest, reason)
	}
	out, _ := runPowerShell(context.Background(), `(Get-LocalGroupMember -SID S-1-5-32-544 | Where-Object { $_.SID.Value -eq '`+m+`-501' }).Count`)
	if s := strings.TrimSpace(string(out)); s != "0" && s != "" {
		t.Errorf("Guest added to Administrators: %q", out)
	}
}

// The account name comes from the source device and goes into a PowerShell
// script: PowerShell also ends a single-quoted string at ‘ ’ ‚ ‛.
func TestMigrationWindowsQuoting(t *testing.T) {
	for _, s := range []string{"jan", "o'brien", "a’-f(1)-f’", "‘x‛‚'’"} {
		out, err := runPowerShell(context.Background(), `$s = `+psq(s)+`; $s.Length; [string]::Join(',', [int[]][char[]]$s)`)
		if err != nil {
			t.Fatalf("%q: %v", s, psError(err))
		}
		var codes []string
		for _, r := range s {
			codes = append(codes, strconv.Itoa(int(r)))
		}
		want := strconv.Itoa(len([]rune(s))) + "\n" + strings.Join(codes, ",")
		if got := strings.ReplaceAll(strings.TrimSpace(string(out)), "\r\n", "\n"); got != want {
			t.Errorf("%q: got %q, want %q", s, got, want)
		}
	}
	for _, name := range []string{"a’-f(1)-f’", "a\nb", "x‘"} {
		if localUserRE.MatchString(name) {
			t.Errorf("%q accepted as a local account name", name)
		}
	}
	if !localUserRE.MatchString("José") || !localUserRE.MatchString("o'brien") {
		t.Error("ordinary names refused")
	}
}

// FinishRestore must not go into a junction the user put in the profile.
func TestMigrationWindowsOwnerSkipsJunction(t *testing.T) {
	prof, outside := t.TempDir(), t.TempDir()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(prof, "AppData"), outside).CombinedOutput(); err != nil {
		t.Skipf("mklink /J: %v %s", err, out)
	}
	for _, p := range []string{filepath.Join(prof, "in.txt"), filepath.Join(outside, "out.txt")} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	owner := func(p string) string {
		sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		o, _, err := sd.Owner()
		if err != nil {
			t.Fatal(err)
		}
		return o.String()
	}
	before := owner(filepath.Join(outside, "out.txt"))
	const sid = "S-1-5-19" // LocalService: any account that is not the test's
	if err := (winMigration{}).FinishRestore(context.Background(), restoreTarget{Path: prof, SID: sid}); err != nil {
		t.Fatal(err)
	}
	if got := owner(filepath.Join(prof, "in.txt")); got != sid {
		t.Errorf("owner in the profile %s, want %s", got, sid)
	}
	if got := owner(filepath.Join(outside, "out.txt")); got != before {
		t.Errorf("owner behind the junction changed to %s", got)
	}
}
