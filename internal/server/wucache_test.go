package server

import (
	"context"
	"crypto/sha1" //nolint:gosec
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agent"
	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// wuCacheFake lists update files with its scans and records what it was
// handed from the server cache.
type wuCacheFake struct {
	*fakePatches
	files  map[string][]agentproto.UpdateFile
	smu    sync.Mutex
	staged map[string]map[string][]string // update -> leaf -> file contents
}

func (f *wuCacheFake) Scan(ctx context.Context) (agentproto.PatchScanResult, error) {
	r, err := f.fakePatches.Scan(ctx)
	if f.config().CacheUpdates {
		for i := range r.Updates {
			r.Updates[i].Files = f.files[r.Updates[i].ID]
		}
	}
	return r, err
}

func (f *wuCacheFake) config() agentproto.PatchConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

func (f *wuCacheFake) Stage(_ context.Context, files map[string]map[string][]string) map[string]error {
	f.smu.Lock()
	defer f.smu.Unlock()
	out := map[string]error{}
	for id, leaves := range files {
		for leaf, paths := range leaves {
			for _, p := range paths {
				b, err := os.ReadFile(p)
				if err != nil {
					out[id] = err
					continue
				}
				if f.staged[id] == nil {
					f.staged[id] = map[string][]string{}
				}
				f.staged[id][leaf] = append(f.staged[id][leaf], string(b))
			}
		}
		if _, ok := out[id]; !ok {
			out[id] = nil
		}
	}
	return out
}

func TestWindowsUpdateCache(t *testing.T) {
	e := newEnv(t)
	// The download worker writes into the data folder: stop it and wait
	// before the temporary folder is removed.
	t.Cleanup(func() { e.srv.bgCancel(); e.srv.bgWG.Wait() })
	admin, _ := e.signedInAdmin()
	const lcu, ssu = "cumulative update payload", "servicing stack payload"
	h := sha1.Sum([]byte(lcu)) //nolint:gosec
	lcuName := "windows11.0-kb5060842-x64_" + hex.EncodeToString(h[:]) + ".msu"
	var hitsMu sync.Mutex
	hits := map[string]int{}
	ms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsMu.Lock()
		hits[r.URL.Path]++
		hitsMu.Unlock()
		switch r.URL.Path {
		case "/c/msdownload/update/software/secu/2026/12/" + lcuName:
			w.Write([]byte(lcu)) //nolint:errcheck
		case "/d/ssu.cab":
			w.Write([]byte(ssu)) //nolint:errcheck
		case "/d/tool.cab":
			w.Write([]byte("tool")) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ms.Close)
	e.srv.drivers.allowHost = func(_, host string) bool { return host == "127.0.0.1" }

	var pv policyView
	if code := admin.do("POST", "/api/v1/patches/policies", allDayPolicy("Workstations"), &pv); code != 201 {
		t.Fatalf("create policy: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/groups/1", map[string]any{"name": "Default", "updateRing": 1, "patchPolicyId": pv.ID}, nil); code != 200 {
		t.Fatalf("assign policy: %d", code)
	}
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-CACHE", false)
	fp := &wuCacheFake{fakePatches: &fakePatches{missing: []agentproto.PatchUpdate{
		{ID: "aaaa-1", Title: "2026-12 Cumulative Update (KB5060842)", KB: "KB5060842", Category: "security"},
		{ID: "bbbb-2", Title: "Some tool", Category: "other"},          // needs manual approval: not cached
		{ID: "cccc-3", Title: "Broken download", Category: "security"}, // its file is missing at Microsoft
		{ID: "dddd-4", Title: "Express only", Category: "security"},    // reports no files
	}}, files: map[string][]agentproto.UpdateFile{
		"aaaa-1": {{URL: ms.URL + "/c/msdownload/update/software/secu/2026/12/" + lcuName, Leaf: "LEAF-1"}, {URL: ms.URL + "/d/ssu.cab"}},
		"bbbb-2": {{URL: ms.URL + "/d/tool.cab"}},
		"cccc-3": {{URL: ms.URL + "/d/gone.cab"}, {URL: "https://evil.example.com/x.cab"}},
	}, staged: map[string]map[string][]string{}}
	a.Patches, a.Notify, a.Minute = fp, &fakeNotifier{}, 10*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "PC-CACHE")
	setPlatform(t, d.ID, "windows")

	if code := admin.do("PUT", "/api/v1/patches/windows/settings", map[string]any{"source": "nearby"}, nil); code != 400 {
		t.Errorf("bad source: %d", code)
	}
	var ws wuSettings
	if code := admin.do("PUT", "/api/v1/patches/windows/settings", map[string]any{"source": "cache", "cacheOnly": true}, &ws); code != 200 ||
		ws.CacheMaxGB != 200 || ws.CacheAheadHours != 24 {
		t.Fatalf("settings: %d %+v", code, ws)
	}
	waitFor(t, "cache setting on the agent", func() bool { return fp.config().CacheUpdates })

	// The scan reports the files; the cache fetches those of approved updates.
	admin.do("POST", "/api/v1/devices/"+d.ID+"/patches/scan", nil, nil) // a scan with the new settings
	waitFor(t, "scan with files", func() bool {
		ready, complete, _ := e.st.WUReadyFiles(ctx, []string{"aaaa-1"})
		_ = ready
		_, known := complete["aaaa-1"]
		return known
	})
	e.srv.wuCacheTick(ctx)
	var view wuCacheView
	waitFor(t, "cache downloads", func() bool {
		admin.do("GET", "/api/v1/patches/windows/cache", nil, &view)
		return view.Stats.Ready == 2 && view.Stats.Failed == 1 && view.Stats.Queued == 0 && view.Stats.Downloading == 0
	})
	hitsMu.Lock()
	if hits["/d/tool.cab"] != 0 {
		t.Errorf("fetched a file of an update that is not approved")
	}
	if hits["/d/gone.cab"] != wuDownloadTries {
		t.Errorf("tries of a missing file: %d", hits["/d/gone.cab"])
	}
	hitsMu.Unlock()
	if !view.Enabled || view.Stats.Bytes != int64(len(lcu)+len(ssu)) {
		t.Errorf("cache view: %+v", view)
	}

	// Distribution servers get the files too.
	m, _, err := e.srv.distManifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wu := 0
	for _, f := range m.Files {
		if f.Kind == "wu" {
			wu++
		}
	}
	if wu != 2 {
		t.Errorf("manifest has %d update files", wu)
	}

	// The window opens: only the fully cached update goes to the device
	// ("cache only" holds the others), and the agent takes its files from
	// the server.
	e.srv.patchTick(ctx)
	var runs []store.PatchRun
	waitFor(t, "patch job", func() bool {
		admin.do("GET", "/api/v1/patches/runs?device="+d.ID, nil, &runs)
		return len(runs) == 1 && agentproto.PatchFinished(runs[0].State)
	})
	if !slices.Equal(runs[0].Updates, []string{"aaaa-1"}) || runs[0].Installed != 1 {
		t.Errorf("run: %+v", runs[0])
	}
	fp.smu.Lock()
	if got := fp.staged["aaaa-1"]; len(got) != 2 || got["leaf-1"][0] != lcu || got[""][0] != ssu {
		t.Errorf("staged: %+v", fp.staged)
	}
	fp.smu.Unlock()
	admin.do("GET", "/api/v1/patches/windows/cache", nil, &view)
	if view.Stats.BytesServed != int64(len(lcu)+len(ssu)) {
		t.Errorf("served: %d", view.Stats.BytesServed)
	}

	// Files need a signed agent request; failed ones can be retried.
	res, err := http.Get(e.ts.URL + agentproto.PathWUCache + view.Updates[0].UpdateID)
	if err == nil {
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("unsigned fetch: %d", res.StatusCode)
		}
	}
	var retry map[string]int
	if code := admin.do("POST", "/api/v1/patches/windows/cache/retry", nil, &retry); code != 200 || retry["queued"] != 1 {
		t.Errorf("retry: %d %v", code, retry)
	}
}

// packageFake refuses CopyToCache (as Windows does for bundled updates found
// with the offline catalog) and adds the packages itself.
type packageFake struct {
	*wuCacheFake
	pmu      sync.Mutex
	packages []string // contents of the files it was asked to add
}

func (f *packageFake) Stage(_ context.Context, files map[string]map[string][]string) map[string]error {
	out := map[string]error{}
	for id := range files {
		out[id] = &agent.UnstagedError{
			Err:     errors.New("CopyToCache: Exception occurred. (0x80248007)"),
			Offered: map[string]bool{agent.OfferedKey("leaf-1", "ndp481.cab"): true},
		}
	}
	return out
}

func (f *packageFake) InstallPackages(_ context.Context, files []string) (bool, error) {
	f.pmu.Lock()
	defer f.pmu.Unlock()
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			return false, err
		}
		f.packages = append(f.packages, string(b))
	}
	f.mu.Lock()
	f.missing = f.missing[:0]
	f.mu.Unlock()
	return true, nil
}

// TestCachedUpdateFromPackages: a cached update Windows won't take is added
// as packages by the agent when the device can't download from Microsoft.
func TestCachedUpdateFromPackages(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	const pkg = "ndp481 package"
	ms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/d/ndp481.cab" {
			w.Write([]byte(pkg)) //nolint:errcheck
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(ms.Close)
	e.srv.drivers.allowHost = func(_, host string) bool { return host == "127.0.0.1" }
	var pv policyView
	if code := admin.do("POST", "/api/v1/patches/policies", allDayPolicy("Offline"), &pv); code != 201 {
		t.Fatalf("create policy: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/groups/1", map[string]any{"name": "Default", "updateRing": 1, "patchPolicyId": pv.ID}, nil); code != 200 {
		t.Fatalf("assign policy: %d", code)
	}
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-PKG", false)
	fp := &packageFake{wuCacheFake: &wuCacheFake{fakePatches: &fakePatches{missing: []agentproto.PatchUpdate{
		{ID: "net-1", Title: "2026-12 Cumulative Update for .NET Framework (KB5137282)", KB: "KB5137282", Category: "security"},
	}}, files: map[string][]agentproto.UpdateFile{"net-1": {{URL: ms.URL + "/d/ndp481.cab", Leaf: "leaf-1"}}}, staged: map[string]map[string][]string{}}}
	a.Patches, a.Notify, a.Minute = fp, &fakeNotifier{}, 10*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "PC-PKG")
	setPlatform(t, d.ID, "windows")
	if code := admin.do("PUT", "/api/v1/patches/windows/settings", map[string]any{"source": "cache", "cacheOnly": true}, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	waitFor(t, "cache setting on the agent", func() bool { return fp.config().CacheUpdates })
	admin.do("POST", "/api/v1/devices/"+d.ID+"/patches/scan", nil, nil) // a scan with the new settings
	waitFor(t, "scan with files", func() bool {
		_, complete, _ := e.st.WUReadyFiles(ctx, []string{"net-1"})
		_, known := complete["net-1"]
		return known
	})
	e.srv.wuCacheTick(ctx)
	waitFor(t, "cached", func() bool {
		_, complete, _ := e.st.WUReadyFiles(ctx, []string{"net-1"})
		return complete["net-1"]
	})
	e.srv.patchTick(ctx)
	var runs []store.PatchRun
	// DISM reports 3010, so the job ends waiting for the restart.
	waitFor(t, "patch job", func() bool {
		admin.do("GET", "/api/v1/patches/runs?device="+d.ID, nil, &runs)
		return len(runs) == 1 && (runs[0].State == agentproto.PatchRebooting || agentproto.PatchFinished(runs[0].State))
	})
	if !runs[0].RebootRequired {
		t.Errorf("reboot not reported: %+v", runs[0])
	}
	if runs[0].Installed != 1 || runs[0].Failed != 0 {
		t.Errorf("run: %+v", runs[0])
	}
	fp.pmu.Lock()
	if len(fp.packages) != 1 || fp.packages[0] != pkg {
		t.Errorf("packages: %q", fp.packages)
	}
	fp.pmu.Unlock()
	fp.mu.Lock()
	for _, ids := range fp.installed {
		if slices.Contains(ids, "net-1") {
			t.Errorf("Windows Update was asked to install it too")
		}
	}
	fp.mu.Unlock()
}
