package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// offlineFake records the offline scan mode and catalog it is handed.
type offlineFake struct {
	*fakePatches
	omu  sync.Mutex
	mode string
	cab  []byte
}

func (f *offlineFake) SetOfflineScan(mode, cabPath string) {
	f.omu.Lock()
	defer f.omu.Unlock()
	f.mode, f.cab = mode, nil
	if cabPath != "" {
		f.cab, _ = os.ReadFile(cabPath)
	}
}

func (f *offlineFake) Scan(ctx context.Context) (agentproto.PatchScanResult, error) {
	r, err := f.fakePatches.Scan(ctx)
	f.omu.Lock()
	if f.mode == agentproto.OfflineScanAlways && len(f.cab) > 0 {
		r.Source = agentproto.SourceOfflineScan
	}
	f.omu.Unlock()
	return r, err
}

func (f *offlineFake) seen() (string, []byte) {
	f.omu.Lock()
	defer f.omu.Unlock()
	return f.mode, f.cab
}

func fakeCab(fill byte) []byte {
	return append([]byte("MSCF"), bytes.Repeat([]byte{fill}, 4096)...)
}

func TestOfflineScanCatalog(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	var mu sync.Mutex
	cab, etag, gets := fakeCab('a'), `"v1"`, 0
	ms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path != "/microsoftupdate/v6/wsusscan/wsusscn2.cab" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		gets++
		w.Header().Set("ETag", etag)
		w.Header().Set("Last-Modified", "Wed, 09 Dec 2026 01:38:54 GMT")
		w.Write(cab) //nolint:errcheck
	}))
	t.Cleanup(ms.Close)
	old := wuScanCabURL
	wuScanCabURL = ms.URL + "/microsoftupdate/v6/wsusscan/wsusscn2.cab"
	t.Cleanup(func() { wuScanCabURL = old })
	e.srv.drivers.allowHost = func(_, host string) bool { return host == "127.0.0.1" }

	var pv policyView
	if code := admin.do("POST", "/api/v1/patches/policies", allDayPolicy("Offline"), &pv); code != 201 {
		t.Fatalf("create policy: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/groups/1", map[string]any{"name": "Default", "updateRing": 1, "patchPolicyId": pv.ID}, nil); code != 200 {
		t.Fatalf("assign policy: %d", code)
	}
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-OFFLINE", false)
	fp := &offlineFake{fakePatches: &fakePatches{missing: []agentproto.PatchUpdate{{ID: "aaaa-1", Title: "Security update", Category: "security"}}}}
	a.Patches, a.Notify, a.Minute = fp, &fakeNotifier{}, 10*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "PC-OFFLINE")
	setPlatform(t, d.ID, "windows")

	// Devices that always scan offline need the server cache for downloads.
	if code := admin.do("PUT", "/api/v1/patches/windows/settings", map[string]any{"offlineGroups": []int64{1}}, nil); code != 400 {
		t.Errorf("offline without cache: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/patches/windows/settings", map[string]any{"offlineScan": "sometimes"}, nil); code != 400 {
		t.Errorf("bad mode: %d", code)
	}
	if code := admin.do("PUT", "/api/v1/patches/windows/settings", map[string]any{"source": "cache", "offlineGroups": []int64{999}}, nil); code != 400 {
		t.Errorf("unknown group: %d", code)
	}
	if code := admin.do("POST", "/api/v1/patches/windows/cache/scan-cab", nil, nil); code != 409 {
		t.Errorf("check while off: %d", code)
	}
	var ws wuSettings
	if code := admin.do("PUT", "/api/v1/patches/windows/settings", map[string]any{"source": "cache", "offlineScan": "fallback", "offlineGroups": []int64{1, 1}}, &ws); code != 200 ||
		ws.OfflineScan != "fallback" || len(ws.OfflineGroups) != 1 {
		t.Fatalf("settings: %d %+v", code, ws)
	}

	// The server fetches the catalog and the agent gets it from the cache.
	e.srv.refreshScanCab(ctx)
	sum := sha256.Sum256(cab)
	first := hex.EncodeToString(sum[:])
	c := e.srv.loadScanCab(ctx)
	if c.SHA256 != first || c.Size != int64(len(cab)) || c.Error != "" || c.Date == nil || c.Date.Day() != 9 {
		t.Fatalf("catalog: %+v", c)
	}
	admin.do("POST", "/api/v1/devices/"+d.ID+"/patches/scan", nil, nil) // a scan with the new settings
	waitFor(t, "offline catalog on the agent", func() bool {
		mode, got := fp.seen()
		return mode == agentproto.OfflineScanAlways && bytes.Equal(got, cab)
	})
	var devs []struct {
		ID     string `json:"id"`
		Source string `json:"source"`
	}
	waitFor(t, "offline scan source", func() bool {
		admin.do("GET", "/api/v1/patches/devices", nil, &devs)
		return len(devs) == 1 && devs[0].Source == agentproto.SourceOfflineScan
	})
	var view wuCacheView
	admin.do("GET", "/api/v1/patches/windows/cache", nil, &view)
	if !view.ScanCab.On || view.ScanCab.Size != int64(len(cab)) || view.ScanCab.Date == nil {
		t.Errorf("view: %+v", view.ScanCab)
	}
	m, _, err := e.srv.distManifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	inManifest := false
	for _, f := range m.Files {
		inManifest = inManifest || f.SHA256 == first
	}
	if !inManifest {
		t.Errorf("catalog not on distribution servers")
	}

	// Unchanged at Microsoft: no new download.
	e.srv.refreshScanCab(ctx)
	mu.Lock()
	if gets != 1 {
		t.Errorf("downloads: %d", gets)
	}
	// A new catalog replaces it; the old one stays for one round.
	cab, etag = fakeCab('b'), `"v2"`
	mu.Unlock()
	e.srv.refreshScanCab(ctx)
	c = e.srv.loadScanCab(ctx)
	if c.SHA256 == first || c.Previous != first {
		t.Fatalf("new catalog: %+v", c)
	}
	waitFor(t, "new catalog on the agent", func() bool {
		_, got := fp.seen()
		e.srv.patchTick(ctx)
		return bytes.Equal(got, fakeCab('b'))
	})

	second := c.SHA256

	// Off: the files go and the agent scans online again.
	if code := admin.do("PUT", "/api/v1/patches/windows/settings", map[string]any{"source": "cache"}, nil); code != 200 {
		t.Fatalf("off: %d", code)
	}
	e.srv.wuScanCabTick(ctx)
	if c := e.srv.loadScanCab(ctx); c.SHA256 != "" {
		t.Errorf("catalog kept: %+v", c)
	}
	for _, h := range []string{first, second} {
		if _, err := os.Stat(filepath.Join(e.srv.wuCacheDir(), h)); err == nil {
			t.Errorf("file %s kept", h)
		}
	}
	waitFor(t, "online again", func() bool {
		admin.do("POST", "/api/v1/devices/"+d.ID+"/patches/scan", nil, nil)
		mode, got := fp.seen()
		return mode == "" && got == nil
	})
}
