//go:build windows

package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	size, sum, err := a.captureStream(context.Background(), 11, root, entries, 1<<30, prog)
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
