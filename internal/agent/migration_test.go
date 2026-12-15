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
	}
	markMainProfile(list)
	for _, p := range list {
		if p.Main != (p.SID == "S-1-12-1-1-2-3-4") {
			t.Errorf("%s main=%v", p.UserName, p.Main)
		}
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
		body, _ := io.ReadAll(io.LimitReader(r.Body, agentproto.TransferChunk+1))
		if len(body) > agentproto.TransferChunk {
			http.Error(w, "too large", http.StatusRequestEntityTooLarge)
			return
		}
		f.posts++
		if f.posts == 2 { // one failure: the agent tries again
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
	entries, err := scanProfile(context.Background(), profile, agentproto.MigrationOptions{}, prog)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = a.captureStream(context.Background(), 9, profile, entries, 1<<20, prog)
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
