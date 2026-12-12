//go:build windows

package agent

import (
	"context"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// TestWUAOfflineScan proves offline scanning on a real Windows machine:
// Microsoft's catalog (wsusscn2.cab) is registered with Windows Update, the
// scan finds the missing security updates with their download files, and
// such a file handed over with CopyToCache makes the update downloaded,
// just as on a device without internet that gets its files from the
// FleetWarden server cache.
func TestWUAOfflineScan(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	client := &http.Client{Timeout: 20 * time.Minute}
	cab := filepath.Join(t.TempDir(), scanCabFile)
	start := time.Now()
	download(t, ctx, client, "https://catalog.s.download.windowsupdate.com/microsoftupdate/v6/wsusscan/wsusscn2.cab", cab)
	st, err := os.Stat(cab)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("catalog: %d bytes in %s", st.Size(), time.Since(start).Round(time.Second))

	be := wuaBackend{}
	wuListFiles.Store(true)
	be.SetOfflineScan(agentproto.OfflineScanAlways, cab)
	defer func() {
		wuListFiles.Store(false)
		be.SetOfflineScan("", "")
		_ = withCOM(context.Background(), func() error { dropOfflineService(); return nil })
		if n := offlineServices(t); n != 0 {
			t.Errorf("%d offline scan registrations left behind", n)
		}
	}()

	start = time.Now()
	res, err := be.Scan(ctx)
	if err != nil {
		logServices(t)
		t.Fatalf("offline scan: %v", err)
	}
	if res.Source != agentproto.SourceOfflineScan {
		t.Fatalf("source %q, want %q", res.Source, agentproto.SourceOfflineScan)
	}
	t.Logf("offline scan: %d missing update(s) in %s", len(res.Updates), time.Since(start).Round(time.Second))
	// Each search registers the catalog and removes it again.
	if n := offlineServices(t); n != 0 {
		t.Errorf("%d offline scan registrations after the scan, want 0", n)
	}

	const maxTotal = 400 << 20
	size := func(url string) int64 {
		req, _ := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
		resp, err := client.Do(req)
		if err != nil {
			return -1
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return -1
		}
		return resp.ContentLength
	}
	already := downloadedIDs(t, ctx)
	bestID, bestSize, bestFiles, withFiles := "", int64(-1), 0, 0
	for _, u := range res.Updates {
		var total int64
		for _, f := range u.Files {
			n := size(f.URL)
			if n <= 0 {
				total = -1
				break
			}
			total += n
		}
		t.Logf("%s %q (%s): %d files, %d bytes", u.ID, u.Title, u.Category, len(u.Files), total)
		if len(u.Files) == 0 || already[strings.ToLower(u.ID)] {
			continue
		}
		withFiles++
		// Fewest files first (one file is the plain case), then the smallest.
		better := bestSize < 0 || len(u.Files) < bestFiles || (len(u.Files) == bestFiles && total < bestSize)
		if total > 0 && total <= maxTotal && better {
			bestID, bestSize, bestFiles = u.ID, total, len(u.Files)
		}
	}
	if withFiles == 0 {
		t.Skipf("no missing security update with download files on this machine (%d missing)", len(res.Updates))
	}
	if bestID == "" {
		t.Skip("every missing security update is larger than the test limit")
	}
	dir := t.TempDir()
	leaves := map[string][]string{}
	for _, u := range res.Updates {
		if u.ID != bestID {
			continue
		}
		for _, f := range u.Files {
			p := filepath.Join(dir, path.Base(f.URL))
			download(t, ctx, client, f.URL, p)
			leaves[f.Leaf] = append(leaves[f.Leaf], p)
		}
		t.Logf("staging %q (%d bytes) from the offline scan", u.Title, bestSize)
	}
	errs := be.Stage(ctx, map[string]map[string][]string{bestID: leaves})
	if err := errs[bestID]; err != nil {
		t.Fatalf("CopyToCache: %v", err)
	}
	staged := false
	for try := 0; try < 4 && !staged; try++ {
		if staged = downloadedIDs(t, ctx)[strings.ToLower(bestID)]; !staged {
			time.Sleep(10 * time.Second)
		}
	}
	if !staged {
		t.Fatalf("update %s is not downloaded after CopyToCache", bestID)
	}
	t.Run("MultiFile", func(t *testing.T) { stageMultiFile(t, ctx, be) })
}

// offlineServices counts FleetWarden's scan package registrations.
func offlineServices(t *testing.T) int {
	t.Helper()
	n := 0
	err := withCOM(context.Background(), func() error {
		sm, err := createDispatch("Microsoft.Update.ServiceManager")
		if err != nil {
			return err
		}
		defer sm.Release()
		services, err := dispProp(sm, "Services")
		if err != nil {
			return err
		}
		defer services.Release()
		for i := 0; i < count(services); i++ {
			svc, err := dispProp(services, "Item", i)
			if err != nil {
				continue
			}
			if strProp(svc, "Name") == offlineServiceName {
				n++
			}
			svc.Release()
		}
		return nil
	})
	if err != nil {
		t.Fatalf("services: %v", err)
	}
	return n
}

// logServices lists the update services Windows knows, for a failed test.
func logServices(t *testing.T) {
	_ = withCOM(context.Background(), func() error {
		sm, err := createDispatch("Microsoft.Update.ServiceManager")
		if err != nil {
			return err
		}
		defer sm.Release()
		services, err := dispProp(sm, "Services")
		if err != nil {
			return err
		}
		defer services.Release()
		for i := 0; i < count(services); i++ {
			if svc, err := dispProp(services, "Item", i); err == nil {
				t.Logf("service %q %s scanPackage=%v registered=%v", strProp(svc, "Name"), strProp(svc, "ServiceID"), boolProp(svc, "IsScanPackageService"), boolProp(svc, "IsRegisteredWithAU"))
				svc.Release()
			}
		}
		return nil
	})
}
