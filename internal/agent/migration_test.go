package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

func TestMigrationClassify(t *testing.T) {
	opts := agentproto.DefaultMigrationOptions()
	opts.Excludes = []string{"Downloads", "AppData/Local/Spotify"}
	cases := []struct {
		rel  string
		dir  bool
		want string
	}{
		{"Documents", true, ""},
		{"Documents/report.docx", false, ""},
		{"NTUSER.DAT", false, ""},
		{"NTUSER.DAT.LOG1", false, ""},
		{"ntuser.dat{53b39e88-18c4-11ea-a811-000d3aa4692b}.TM.blf", false, agentproto.SkipExcluded},
		{"NTUSER.DAT{53b39e88-18c4-11ea-a811-000d3aa4692b}.TMContainer00000000000000000001.regtrans-ms", false, agentproto.SkipExcluded},
		{"AppData/Local/Microsoft/Windows/UsrClass.dat", false, ""},
		{"AppData/Local/Temp", true, agentproto.SkipExcluded},
		{"appdata/local/TEMP", true, agentproto.SkipExcluded},
		{"AppData/Local/Microsoft/Windows/INetCache", true, agentproto.SkipExcluded},
		{"AppData/Local/Microsoft/Windows/WebCache", true, agentproto.SkipExcluded},
		{"AppData/Local/Microsoft/Windows/Explorer/thumbcache_256.db", false, agentproto.SkipExcluded},
		{"AppData/Local/Microsoft/Windows/Explorer/iconcache_16.db", false, ""},
		{"AppData/Local/CrashDumps", true, agentproto.SkipExcluded},
		{"AppData/Local/Packages/Microsoft.Windows.Photos_8wekyb3d8bbwe/TempState", true, agentproto.SkipExcluded},
		{"AppData/Local/Packages/Microsoft.Windows.Photos_8wekyb3d8bbwe/AC/INetCache", true, agentproto.SkipExcluded},
		{"AppData/Local/Packages/Microsoft.Windows.Photos_8wekyb3d8bbwe/LocalState", true, ""},
		{"AppData/Local/Google/Chrome/User Data/Default/Cache", true, agentproto.SkipExcluded},
		{"AppData/Local/Google/Chrome/User Data/Default/Code Cache", true, agentproto.SkipExcluded},
		{"AppData/Local/Mozilla/Firefox/Profiles/x.default/cache2", true, agentproto.SkipExcluded},
		{"AppData/Roaming/Code/Cache", true, ""}, // only under AppData/Local
		{"AppData/Local/Google/Chrome/User Data/Default/Bookmarks", false, ""},
		{"OneDrive - Contoso", true, agentproto.SkipOneDrive},
		{"OneDrive", true, agentproto.SkipOneDrive},
		{"Documents/OneDrive notes.txt", false, ""},
		{"AppData/Local/Microsoft/Outlook/me@contoso.com.ost", false, agentproto.SkipOutlook},
		{"Documents/archive.pst", false, ""},
		{"Downloads", true, agentproto.SkipExcluded},
		{"AppData/Local/Spotify", true, agentproto.SkipExcluded},
		{"AppData/Local/Spotify2", true, ""},
	}
	for _, c := range cases {
		if got := classifyMigration(c.rel, c.dir, opts); got != c.want {
			t.Errorf("classify(%q, dir=%v) = %q, want %q", c.rel, c.dir, got, c.want)
		}
	}
	// With the options off, OneDrive and .ost files stay.
	off := agentproto.MigrationOptions{}
	if got := classifyMigration("OneDrive", true, off); got != "" {
		t.Errorf("OneDrive with SkipOneDrive off: %q", got)
	}
	if got := classifyMigration("x.ost", false, off); got != "" {
		t.Errorf(".ost with SkipOutlookCache off: %q", got)
	}
}

func TestMigrationValidRestoreName(t *testing.T) {
	good := []string{"Documents/", "Documents/a.txt", "AppData/Local/x y/z", "NTUSER.DAT", ".config/x"}
	bad := []string{"", "/", "/etc/passwd", "../x", "a/../../x", "a/./b", "a//b", `C:\Windows\x`, "C:/x", `a\..\b`,
		"file.txt:stream", "a/..", "a/...", "a/b.", "a/b ", "a\x00b"}
	for _, n := range good {
		if !validRestoreName(n) {
			t.Errorf("%q refused", n)
		}
	}
	for _, n := range bad {
		if validRestoreName(n) {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestMigrationHiveFiles(t *testing.T) {
	for n, want := range map[string]bool{
		"NTUSER.DAT": true, "ntuser.dat.LOG1": true, "NTUSER.DAT.LOG2": true, "ntuser.ini": false,
		"Documents/NTUSER.DAT": false, "AppData/Local/Microsoft/Windows/UsrClass.dat": true,
		"AppData/Local/Microsoft/Windows/UsrClass.dat.LOG1": true, "AppData/Local/Microsoft/Windows/x/UsrClass.dat": false,
	} {
		if got := isHiveFile(n); got != want {
			t.Errorf("isHiveFile(%q) = %v", n, got)
		}
	}
}

func TestMigrationMarkMain(t *testing.T) {
	at := func(h int) *time.Time { v := time.Date(2026, 1, 1, h, 0, 0, 0, time.UTC); return &v }
	list := []agentproto.MigrationProfile{
		{SID: "S-1-5-21-1-2-3-500", UserName: `PC\Administrator`, LastUsed: at(23)},
		{SID: "S-1-5-21-1-2-3-1001", UserName: `PC\fwadmin`, LastUsed: at(22)},
		{SID: "S-1-5-21-1-2-3-1002", Path: `C:\Users\defaultuser0`, LastUsed: at(21)},
		{SID: "S-1-5-21-1-2-3-1003", UserName: `PC\anna`, LastUsed: at(10)},
		{SID: "S-1-12-1-1-2-3-4", UserName: `AzureAD\bram`, LastUsed: at(12)},
		{SID: "S-1-5-21-9-9-9-1104", UserName: `CORP\old`},
		{SID: "S-1-5-21-1-2-3-1005", UserName: `PC\itbeheer`, AccountType: agentproto.AccountLocal, LastUsed: at(20)},
	}
	// itbeheer is the deployment's administrator (found by its comment).
	markMainProfile(list, map[string]bool{"S-1-5-21-1-2-3-1005": true})
	for _, p := range list {
		if p.Main != (p.SID == "S-1-12-1-1-2-3-4") {
			t.Errorf("%s main=%v", p.UserName, p.Main)
		}
	}
	// Without that, the most recent real user is itbeheer.
	markMainProfile(list, nil)
	if !list[len(list)-1].Main {
		t.Errorf("main %+v", list)
	}
}

func TestMigrationTarRejectsUnsafeNames(t *testing.T) {
	for _, name := range []string{"../evil.txt", "/abs.txt", "a/../../evil.txt", "x:ads"} {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		_ = tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: 1, Mode: 0o644})
		_, _ = tw.Write([]byte("x"))
		_ = tw.Close()
		dst := t.TempDir()
		err := extractMigrationTar(context.Background(), &buf, dst, true, newMigProgress())
		if err == nil || !strings.Contains(err.Error(), "unsafe path") {
			t.Errorf("%q: err = %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(dst), "evil.txt")); err == nil {
			t.Errorf("%q: file written outside the profile", name)
		}
	}
}

func TestMigrationRestoreDoesNotFollowLinks(t *testing.T) {
	dst, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dst, "Documents")); err != nil {
		t.Skip("cannot make a symbolic link here:", err)
	}
	if err := os.WriteFile(filepath.Join(outside, "target.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "target.txt"), filepath.Join(dst, "link.txt")); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range map[string]string{"Documents/a.txt": "through the link", "link.txt": "replaced"} {
		_ = tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0o644})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	prog := newMigProgress()
	if err := extractMigrationTar(context.Background(), &buf, dst, true, prog); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "a.txt")); err == nil {
		t.Error("wrote through a linked folder")
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "target.txt")); string(b) != "keep" {
		t.Errorf("wrote through a linked file: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "link.txt")); string(b) != "replaced" {
		t.Errorf("link.txt = %q", b)
	}
	if prog.skipped[agentproto.SkipLocked] != 1 {
		t.Errorf("skipped = %v", prog.skipped)
	}
}

// fakeMigrationServer implements the data endpoints of one migration.
type fakeMigrationServer struct {
	t     *testing.T
	pub   ed25519.PublicKey
	id    int64
	mu    sync.Mutex
	data  []byte
	posts int
	// noFail leaves out the one failed post (benchmarks).
	noFail bool
}

func (f *fakeMigrationServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := agentproto.PathMigration + strconv.FormatInt(f.id, 10) + "/data"
	if r.URL.Path != p {
		http.NotFound(w, r)
		return
	}
	dev, ts, sig, err := agentproto.ParseRequestAuth(r.Header.Get(agentproto.HeaderAuth))
	if err != nil || !agentproto.VerifyRequest(f.pub, dev, r.Method, r.URL.Path, ts, sig, time.Now(), time.Minute) {
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	off, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil {
		http.Error(w, "bad offset", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method {
	case http.MethodPost:
		if off != int64(len(f.data)) {
			http.Error(w, "offset does not match", http.StatusConflict)
			return
		}
		if r.ContentLength < 0 || r.ContentLength > agentproto.TransferChunk {
			http.Error(w, "too large", http.StatusRequestEntityTooLarge)
			return
		}
		body := make([]byte, r.ContentLength)
		if _, err := io.ReadFull(r.Body, body); err != nil {
			http.Error(w, "short body", http.StatusBadRequest)
			return
		}
		f.posts++
		if f.posts == 2 && !f.noFail { // one failure: the agent tries again
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		f.data = append(f.data, body...)
		w.WriteHeader(http.StatusNoContent)
	case http.MethodGet:
		if off%agentproto.TransferChunk != 0 || off > int64(len(f.data)) {
			http.Error(w, "bad offset", http.StatusBadRequest)
			return
		}
		end := min(off+agentproto.TransferChunk, int64(len(f.data)))
		_, _ = w.Write(f.data[off:end])
	}
}

// fakeMigrationOS is a platform with one profile in a folder.
type fakeMigrationOS struct {
	profile  string
	target   string
	sameSID  bool
	waits    []string // reasons PrepareRestore gives first
	finished bool
}

func (f *fakeMigrationOS) Profiles(context.Context) ([]agentproto.MigrationProfile, error) {
	now := time.Now()
	return []agentproto.MigrationProfile{
		{SID: "S-1-5-21-1-2-3-500", UserName: `PC\Administrator`, Path: "/nonexistent", LastUsed: &now},
		{SID: "S-1-5-21-1-2-3-1001", UserName: `PC\anna`, AccountType: agentproto.AccountLocal, Path: f.profile, Admin: true, Main: true},
	}, nil
}

func (f *fakeMigrationOS) Snapshot(context.Context, string) (string, func(), error) {
	return "", nil, errors.New("no shadow copies here")
}

func (f *fakeMigrationOS) PrepareRestore(_ context.Context, r agentproto.MigrationRestore) (restoreTarget, string, error) {
	if len(f.waits) > 0 {
		w := f.waits[0]
		f.waits = f.waits[1:]
		return restoreTarget{}, w, nil
	}
	return restoreTarget{Path: f.target, SID: r.UserSID, SameSID: f.sameSID}, "", nil
}

func (f *fakeMigrationOS) FinishRestore(context.Context, restoreTarget) error {
	f.finished = true
	return nil
}

func envelopeOf(t *testing.T, typ string, v any) *agentproto.Envelope {
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return &agentproto.Envelope{Type: typ, Data: raw}
}

// statusSink collects the status messages of the migration.
type statusSink struct {
	mu   sync.Mutex
	list []agentproto.MigrationStatus
	ch   chan agentproto.MigrationStatus
}

func (s *statusSink) send(typ string, v any) bool {
	st, ok := v.(agentproto.MigrationStatus)
	if typ != agentproto.TypeMigrationStatus || !ok {
		return true
	}
	s.mu.Lock()
	s.list = append(s.list, st)
	s.mu.Unlock()
	if isFinalMigration(st.State) || st.State == agentproto.MigrationWaiting {
		s.ch <- st
	}
	return true
}

func (s *statusSink) wait(t *testing.T) agentproto.MigrationStatus {
	t.Helper()
	select {
	case st := <-s.ch:
		return st
	case <-time.After(30 * time.Second):
		t.Fatal("no status from the migration")
	}
	return agentproto.MigrationStatus{}
}

func writeTestFile(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationRoundTrip(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	const id = 7
	srv := &fakeMigrationServer{t: t, pub: pub, id: id}
	hs := httptest.NewServer(srv)
	defer hs.Close()

	profile, target := t.TempDir(), t.TempDir()
	big := strings.Repeat("compressible data ", 1<<20)
	rnd := make([]byte, 12<<20) // incompressible, so the stream needs two chunks
	_, _ = rand.Read(rnd)
	files := map[string]string{
		"Documents/report.txt":                          "quarterly numbers",
		"Documents/sub/deep/note.md":                    "# note",
		"Desktop/big.txt":                               big,
		"NTUSER.DAT":                                    "hive",
		"NTUSER.DAT.LOG1":                               "hive log",
		"AppData/Roaming/App/settings.json":             `{"a":1}`,
		"AppData/Local/Microsoft/Windows/UsrClass.dat":  "classes hive",
		"AppData/Local/Temp/junk.tmp":                   "junk",
		"AppData/Local/Google/Chrome/User Data/Cache/x": "cache",
		"OneDrive - Contoso/doc.docx":                   "cloud",
		"AppData/Local/Microsoft/Outlook/me.ost":        "ost",
		"ntuser.dat{abc}.TM.blf":                        "blf",
		"Downloads/setup.exe":                           "excluded by option",
	}
	for rel, body := range files {
		writeTestFile(t, profile, rel, body)
	}
	writeTestFile(t, profile, "Music/random.bin", string(rnd))
	if err := os.MkdirAll(filepath.Join(profile, "Empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	_ = os.Chtimes(filepath.Join(profile, "Documents", "report.txt"), old, old)
	linked := os.Symlink(filepath.Join(profile, "AppData"), filepath.Join(profile, "Application Data")) == nil

	plat := &fakeMigrationOS{profile: profile, target: target, sameSID: false,
		waits: []string{agentproto.WaitSetupInProgress, agentproto.WaitSetupInProgress, agentproto.WaitAccountUnknown}}
	a := &Agent{StateDir: t.TempDir()}
	a.init()
	a.cfg = Config{Server: hs.URL, DeviceID: "dev-1", PrivateKey: key.Seed()}
	a.migration.platform = plat
	a.migration.wait = 10 * time.Millisecond
	sink := &statusSink{ch: make(chan agentproto.MigrationStatus, 16)}
	a.attachMigration(sink.send)

	opts := agentproto.DefaultMigrationOptions()
	opts.Excludes = []string{"Downloads"}
	a.handleMigrationCapture(envelopeOf(t, agentproto.TypeMigrationCapture, agentproto.MigrationCapture{ID: id, Options: opts}))
	capSt := sink.wait(t)
	if capSt.State != agentproto.MigrationCompleted {
		t.Fatalf("capture: %+v", capSt)
	}
	if capSt.UserSID != "S-1-5-21-1-2-3-1001" || capSt.UserName != `PC\anna` || !capSt.WasAdmin || capSt.AccountType != agentproto.AccountLocal {
		t.Errorf("user info: %+v", capSt)
	}
	if capSt.Size != int64(len(srv.data)) || capSt.Size <= agentproto.TransferChunk {
		t.Errorf("size %d, server has %d", capSt.Size, len(srv.data))
	}
	wantSkipped := map[string]int{agentproto.SkipExcluded: 4, agentproto.SkipOneDrive: 1, agentproto.SkipOutlook: 1}
	for k, v := range wantSkipped {
		if capSt.Skipped[k] != v {
			t.Errorf("skipped[%s] = %d, want %d (all: %v)", k, capSt.Skipped[k], v, capSt.Skipped)
		}
	}
	if capSt.Files != 8 || capSt.FilesDone != 8 {
		t.Errorf("files %d/%d", capSt.FilesDone, capSt.Files)
	}

	// The same capture again: completed jobs only repeat their status.
	a.handleMigrationCapture(envelopeOf(t, agentproto.TypeMigrationCapture, agentproto.MigrationCapture{ID: id, Options: opts}))
	if again := sink.wait(t); again.State != agentproto.MigrationCompleted || again.SHA256 != capSt.SHA256 {
		t.Errorf("repeat: %+v", again)
	}

	// The stream: names, folders before their contents, attributes record.
	zr, _ := zstd.NewReader(bytes.NewReader(srv.data))
	tr := tar.NewReader(zr)
	seen := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		if _, ok := hdr.PAXRecords[paxAttr]; !ok {
			t.Errorf("%s has no %s record", hdr.Name, paxAttr)
		}
		if i := strings.LastIndex(strings.TrimSuffix(hdr.Name, "/"), "/"); i >= 0 && !seen[hdr.Name[:i+1]] {
			t.Errorf("%s before its folder", hdr.Name)
		}
		if strings.Contains(hdr.Name, "Application Data") {
			t.Errorf("followed a link: %s", hdr.Name)
		}
		seen[hdr.Name] = true
	}
	zr.Close()
	if linked && seen["Application Data/"] {
		t.Error("link in the stream")
	}

	// Restore with a new SID: no hive files.
	restore := agentproto.MigrationRestore{ID: id, UserSID: capSt.UserSID, UserName: capSt.UserName, AccountType: agentproto.AccountLocal,
		Options: opts, Size: capSt.Size, SHA256: capSt.SHA256}
	a.handleMigrationRestore(envelopeOf(t, agentproto.TypeMigrationRestore, restore))
	var reasons []string
	var st agentproto.MigrationStatus
	for {
		st = sink.wait(t)
		if st.State != agentproto.MigrationWaiting {
			break
		}
		reasons = append(reasons, st.Reason)
	}
	if st.State != agentproto.MigrationCompleted {
		t.Fatalf("restore: %+v", st)
	}
	if strings.Join(reasons, ",") != agentproto.WaitSetupInProgress+","+agentproto.WaitAccountUnknown {
		t.Errorf("waiting reasons %v (each reason once)", reasons)
	}
	if !plat.finished {
		t.Error("FinishRestore not called")
	}
	leftOut := map[string]bool{"AppData/Local/Temp/junk.tmp": true, "AppData/Local/Google/Chrome/User Data/Cache/x": true,
		"OneDrive - Contoso/doc.docx": true, "AppData/Local/Microsoft/Outlook/me.ost": true, "ntuser.dat{abc}.TM.blf": true,
		"Downloads/setup.exe": true}
	for rel, body := range files {
		got, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(rel)))
		kept := !leftOut[rel]
		switch {
		case isHiveFile(rel):
			if err == nil {
				t.Errorf("%s restored for a new SID", rel)
			}
		case kept:
			if string(got) != body {
				t.Errorf("%s: %v (%d bytes)", rel, err, len(got))
			}
		default:
			if err == nil {
				t.Errorf("%s restored, but was left out", rel)
			}
		}
	}
	if got, _ := os.ReadFile(filepath.Join(target, "Music", "random.bin")); !bytes.Equal(got, rnd) {
		t.Error("random.bin differs")
	}
	if fi, err := os.Stat(filepath.Join(target, "Empty")); err != nil || !fi.IsDir() {
		t.Error("empty folder missing")
	}
	if fi, err := os.Stat(filepath.Join(target, "Documents", "report.txt")); err != nil || !fi.ModTime().Equal(old) {
		t.Errorf("mtime not kept: %v", fi)
	}

	// Same SID: hive files come back too. A wrong hash fails.
	target2 := t.TempDir()
	plat.target, plat.sameSID = target2, true
	tctx := context.Background()
	if err := a.restoreStream(tctx, restore, restoreTarget{Path: target2, SameSID: true}, newMigProgress()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(target2, "NTUSER.DAT")); string(b) != "hive" {
		t.Errorf("NTUSER.DAT = %q", b)
	}
	bad := restore
	bad.SHA256 = strings.Repeat("0", 64)
	if err := a.restoreStream(tctx, bad, restoreTarget{Path: t.TempDir()}, newMigProgress()); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Errorf("wrong hash: %v", err)
	}
}

func TestMigrationLimitAndCancel(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	srv := &fakeMigrationServer{t: t, pub: pub, id: 9}
	hs := httptest.NewServer(srv)
	defer hs.Close()
	profile := t.TempDir()
	rnd := make([]byte, 3<<20)
	_, _ = rand.Read(rnd)
	writeTestFile(t, profile, "Documents/a.bin", string(rnd))

	a := &Agent{StateDir: t.TempDir()}
	a.init()
	a.cfg = Config{Server: hs.URL, DeviceID: "dev-1", PrivateKey: key.Seed()}
	prog := newMigProgress()
	_, _, err := a.captureStream(context.Background(), 9, profile, agentproto.MigrationOptions{}, migrationOpener(profile, false), 1<<20, prog)
	if err == nil || !strings.Contains(err.Error(), "limit") {
		t.Errorf("limit: %v", err)
	}

	// A restore that waits stops on cancel.
	plat := &fakeMigrationOS{waits: []string{agentproto.WaitUserLoggedOn, agentproto.WaitUserLoggedOn, agentproto.WaitUserLoggedOn}}
	a.migration.platform = plat
	a.migration.wait = time.Hour
	sink := &statusSink{ch: make(chan agentproto.MigrationStatus, 16)}
	a.attachMigration(sink.send)
	a.handleMigrationRestore(envelopeOf(t, agentproto.TypeMigrationRestore, agentproto.MigrationRestore{ID: 9,
		UserSID: "S-1-5-21-1-2-3-1001", Size: 10, SHA256: strings.Repeat("a", 64)}))
	if st := sink.wait(t); st.State != agentproto.MigrationWaiting || st.Reason != agentproto.WaitUserLoggedOn {
		t.Fatalf("first status %+v", st)
	}
	a.handleMigrationCancel(envelopeOf(t, agentproto.TypeMigrationCancel, agentproto.MigrationCancel{ID: 9}))
	if st := sink.wait(t); st.State != agentproto.MigrationCanceled || st.Phase != agentproto.MigrationPhaseRestore {
		t.Fatalf("after cancel %+v", st)
	}
}

func TestMigrationFinalStatusSurvivesReconnect(t *testing.T) {
	a := &Agent{StateDir: t.TempDir()}
	a.init()
	// No session: the final status waits for the next one.
	a.migrationStatus(agentproto.MigrationStatus{ID: 3, Phase: agentproto.MigrationPhaseRestore, State: agentproto.MigrationCompleted})
	sink := &statusSink{ch: make(chan agentproto.MigrationStatus, 4)}
	a.attachMigration(sink.send)
	if st := sink.wait(t); st.ID != 3 || st.State != agentproto.MigrationCompleted {
		t.Fatalf("%+v", st)
	}
	// After an agent restart the finished restore is remembered.
	b := &Agent{StateDir: a.StateDir}
	b.init()
	sink2 := &statusSink{ch: make(chan agentproto.MigrationStatus, 4)}
	b.attachMigration(sink2.send)
	b.migration.platform = &fakeMigrationOS{}
	b.handleMigrationRestore(envelopeOf(t, agentproto.TypeMigrationRestore, agentproto.MigrationRestore{ID: 3,
		UserSID: "S-1-5-21-1-2-3-1001", Size: 10, SHA256: strings.Repeat("a", 64)}))
	if st := sink2.wait(t); st.ID != 3 || st.State != agentproto.MigrationCompleted {
		t.Fatalf("after restart %+v", st)
	}
}

// shrinkFile is a file that says it is larger than what it gives: a live
// file that got shorter after it was opened.
type shrinkFile struct {
	*os.File
	extra int64
}

func (f shrinkFile) Stat() (os.FileInfo, error) {
	fi, err := f.File.Stat()
	if err != nil {
		return nil, err
	}
	return sizedInfo{fi, fi.Size() + f.extra}, nil
}

type sizedInfo struct {
	os.FileInfo
	size int64
}

func (s sizedInfo) Size() int64 { return s.size }

func TestMigrationShrinkingFileIsTakenBack(t *testing.T) {
	profile, target := t.TempDir(), t.TempDir()
	writeTestFile(t, profile, "Documents/a.txt", "stays")
	writeTestFile(t, profile, "Documents/shrinks.txt", "half of it")
	writeTestFile(t, profile, "Documents/z.txt", "after it")
	// A file with that name on the target is not touched by the drop.
	writeTestFile(t, target, "Documents/keep.txt", "target's own")
	open := func(p string) (migFile, error) {
		f, err := os.Open(p)
		if err != nil || !strings.HasSuffix(p, "shrinks.txt") {
			return f, err
		}
		return shrinkFile{f, 1000}, nil
	}
	var buf bytes.Buffer
	prog := newMigProgress()
	var warned []string
	warn := func(msg string, args ...any) { warned = append(warned, msg) }
	if err := writeMigrationTar(context.Background(), profile, agentproto.MigrationOptions{}, open, &buf, prog, warn); err != nil {
		t.Fatal(err)
	}
	if prog.filesDone != 2 || prog.skipped[agentproto.SkipLocked] != 1 || len(warned) != 1 {
		t.Errorf("capture progress done=%d skipped=%v warned=%v", prog.filesDone, prog.skipped, warned)
	}
	// The archive stays valid: the padded entry and the drop entry.
	tr := tar.NewReader(bytes.NewReader(buf.Bytes()))
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(hdr.Name, "shrinks.txt") {
			names = append(names, hdr.Name+"="+strconv.FormatInt(hdr.Size, 10)+hdr.PAXRecords[paxDrop])
		}
	}
	if strings.Join(names, ",") != "Documents/shrinks.txt=1010,Documents/shrinks.txt=01" {
		t.Errorf("entries %v", names)
	}

	rprog := newMigProgress()
	if err := extractMigrationTar(context.Background(), bytes.NewReader(buf.Bytes()), target, true, rprog); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "Documents", "shrinks.txt")); err == nil {
		t.Error("the padded file was restored")
	}
	for rel, want := range map[string]string{"Documents/a.txt": "stays", "Documents/z.txt": "after it", "Documents/keep.txt": "target's own"} {
		if b, _ := os.ReadFile(filepath.Join(target, filepath.FromSlash(rel))); string(b) != want {
			t.Errorf("%s = %q", rel, b)
		}
	}
	if rprog.filesDone != 2 || rprog.skipped[agentproto.SkipLocked] != 1 {
		t.Errorf("restore progress done=%d skipped=%v", rprog.filesDone, rprog.skipped)
	}
}

func TestMigrationRestoreSkipsUnchangedFiles(t *testing.T) {
	mtime := time.Date(2025, 3, 4, 5, 6, 7, 800, time.UTC)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, name := range []string{"same.txt", "other-time.txt", "other-size.txt"} {
		_ = tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: 3, Mode: 0o644, ModTime: mtime, Format: tar.FormatPAX})
		_, _ = tw.Write([]byte("new"))
	}
	_ = tw.Close()
	dst := t.TempDir()
	// What an earlier, interrupted restore left (marked so a rewrite shows).
	for name, body := range map[string]string{"same.txt": "old", "other-time.txt": "old", "other-size.txt": "older"} {
		writeTestFile(t, dst, name, body)
		at := mtime
		if name == "other-time.txt" {
			at = mtime.Add(time.Second)
		}
		_ = os.Chtimes(filepath.Join(dst, name), at, at)
	}
	prog := newMigProgress()
	if err := extractMigrationTar(context.Background(), &buf, dst, true, prog); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"same.txt": "old", "other-time.txt": "new", "other-size.txt": "new"} {
		if b, _ := os.ReadFile(filepath.Join(dst, name)); string(b) != want {
			t.Errorf("%s = %q, want %q", name, b, want)
		}
	}
	if prog.filesDone != 3 {
		t.Errorf("files done %d", prog.filesDone)
	}
}

// failWriter fails after n bytes.
type failWriter struct{ n int }

func (w *failWriter) Write(p []byte) (int, error) {
	if w.n -= len(p); w.n < 0 {
		return 0, errors.New("upload broke")
	}
	return len(p), nil
}

func TestMigrationParallelZstd(t *testing.T) {
	// Odd write sizes across block borders; the frames come out in order.
	src := make([]byte, 3*migBlockSize+12345)
	for i := range src {
		src[i] = byte(i / 7 % 251)
	}
	_, _ = rand.Read(src[migBlockSize : migBlockSize+migBlockSize/2])
	var out bytes.Buffer
	z, err := newParallelZstd(&out, 3)
	if err != nil {
		t.Fatal(err)
	}
	for rest, step := src, 1; len(rest) > 0; step = step*3 + 1 {
		n := min(step%(1<<21)+1, len(rest))
		if _, err := z.Write(rest[:n]); err != nil {
			t.Fatal(err)
		}
		rest = rest[n:]
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	zr, _ := zstd.NewReader(bytes.NewReader(out.Bytes()), zstd.WithDecoderConcurrency(1))
	got, err := io.ReadAll(zr)
	zr.Close()
	if err != nil || !bytes.Equal(got, src) {
		t.Fatalf("round trip: %v, %d bytes", err, len(got))
	}

	// An error of the writer comes back to the producer.
	z, _ = newParallelZstd(&failWriter{n: 1000}, 2)
	var werr error
	for i := 0; i < 20 && werr == nil; i++ {
		_, werr = z.Write(src[:migBlockSize])
	}
	cerr := z.Close()
	if (werr == nil && cerr == nil) || (cerr != nil && cerr.Error() != "upload broke") {
		t.Errorf("write %v, close %v", werr, cerr)
	}
}

// A process of the user may swap a folder the restore already checked for a
// link to elsewhere while the restore runs. Every open, delete and time
// change checks where it really is.
func TestMigrationRestoreRefusesSwappedFolder(t *testing.T) {
	dst, outside := t.TempDir(), t.TempDir()
	realDst, err := migrationRealPath(dst)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dst, "Documents")); err != nil {
		t.Skip("cannot make a symbolic link here:", err)
	}
	keep := filepath.Join(outside, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	_ = os.Chtimes(keep, old, old)
	want := func(rel string) string { return filepath.Join(realDst, filepath.FromSlash(rel)) }

	if f, err := migrationCreate(filepath.Join(dst, "Documents", "new.txt"), want("Documents/new.txt")); err == nil {
		f.Close()
		if fdPathWorks() {
			t.Error("created a file through a swapped folder")
		}
	} else if _, err := os.Stat(filepath.Join(outside, "new.txt")); err == nil {
		t.Error("a file made through a swapped folder was left there")
	}
	if fdPathWorks() {
		if f, err := migrationCreate(filepath.Join(dst, "Documents", "keep.txt"), want("Documents/keep.txt")); err == nil {
			f.Close()
			t.Error("opened a file through a swapped folder")
		}
		if b, _ := os.ReadFile(keep); string(b) != "keep" {
			t.Errorf("emptied a file through a swapped folder: %q", b)
		}
	}
	if err := migrationRemove(filepath.Join(dst, "Documents", "keep.txt"), want("Documents/keep.txt")); err == nil {
		t.Error("removed a file through a swapped folder")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("the file outside is gone:", err)
	}
	if err := migrationSetInfo(filepath.Join(dst, "Documents", "keep.txt"), want("Documents/keep.txt"), time.Now(), 0); err == nil {
		t.Error("changed the time through a swapped folder")
	}
	if fi, _ := os.Stat(keep); !fi.ModTime().Equal(old) {
		t.Error("the time of the file outside changed")
	}
	if err := os.Mkdir(filepath.Join(dst, "Documents", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := migrationCheckDir(filepath.Join(dst, "Documents", "sub"), want("Documents/sub")); err == nil {
		t.Error("accepted a folder made through a swapped folder")
	}

	// In place, the same calls work.
	if err := os.Mkdir(filepath.Join(dst, "Music"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := migrationCheckDir(filepath.Join(dst, "Music"), want("Music")); err != nil {
		t.Error(err)
	}
	f, err := migrationCreate(filepath.Join(dst, "Music", "a.txt"), want("Music/a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte("a"))
	f.Close()
	if err := migrationSetInfo(filepath.Join(dst, "Music", "a.txt"), want("Music/a.txt"), old, 0); err != nil {
		t.Error(err)
	}
	if err := migrationRemove(filepath.Join(dst, "Music", "a.txt"), want("Music/a.txt")); err != nil {
		t.Error(err)
	}
}

func fdPathWorks() bool {
	_, err := os.Stat("/proc/self/fd")
	return err == nil
}
