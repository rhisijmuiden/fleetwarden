//go:build windows

package agent

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-ole/go-ole"
)

// TestWUACopyToCache proves the server cache path on a real Windows machine:
// a scan lists the download files of a missing update, the files are fetched
// outside Windows Update (as the FleetWarden server would) and handed to
// Windows with CopyToCache, after which Windows reports the update as
// downloaded. It picks the missing update with the smallest download.
func TestWUACopyToCache(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	wuListFiles.Store(true)
	defer wuListFiles.Store(false)

	res, err := (wuaBackend{}).Scan(ctx)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	const maxTotal = 400 << 20
	client := &http.Client{Timeout: 20 * time.Minute}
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
	bestID, bestSize, bestDef := "", int64(-1), false
	withFiles := 0
	for _, u := range res.Updates {
		if len(u.Files) == 0 || already[strings.ToLower(u.ID)] {
			continue
		}
		withFiles++
		var total int64
		for _, f := range u.Files {
			n := size(f.URL)
			if n <= 0 {
				total = -1
				break
			}
			total += n
		}
		t.Logf("%s %q: %d files, %d bytes", u.ID, u.Title, len(u.Files), total)
		// Defender definition updates are replaced several times a day, so
		// one can be superseded while the test runs: take them only when
		// nothing else fits.
		def := definitionUpdate(u.Title)
		better := bestSize < 0 || (bestDef && !def) || (def == bestDef && total < bestSize)
		if total > 0 && total <= maxTotal && better {
			bestID, bestSize, bestDef = u.ID, total, def
		}
	}
	if withFiles == 0 {
		t.Skipf("no missing update with download files on this machine (%d missing)", len(res.Updates))
	}
	if bestID == "" {
		t.Skip("every missing update is larger than the test limit")
	}

	sha1Name := regexp.MustCompile(`_([0-9a-f]{40})\.[a-z0-9]+$`)
	dir := t.TempDir()
	leaves := map[string][]string{}
	for _, u := range res.Updates {
		if u.ID != bestID {
			continue
		}
		for _, f := range u.Files {
			name := path.Base(f.URL)
			p := filepath.Join(dir, name)
			sum := download(t, ctx, client, f.URL, p)
			if m := sha1Name.FindStringSubmatch(strings.ToLower(name)); m != nil && m[1] != sum {
				t.Fatalf("%s: SHA-1 %s, want %s", name, sum, m[1])
			}
			leaves[f.Leaf] = append(leaves[f.Leaf], p)
		}
		t.Logf("staging %q (%d bytes)", u.Title, bestSize)
	}
	errs := (wuaBackend{}).Stage(ctx, map[string]map[string][]string{bestID: leaves})
	if err := errs[bestID]; err != nil {
		t.Fatalf("CopyToCache: %v", err)
	}
	for try := 0; ; try++ {
		if downloadedIDs(t, ctx)[strings.ToLower(bestID)] {
			return
		}
		if try == 3 {
			break
		}
		time.Sleep(10 * time.Second) // the search can lag behind the cache
	}
	if bestDef {
		t.Skipf("definition update %s was not reported as downloaded; Microsoft replaces these several times a day", bestID)
	}
	t.Fatalf("update %s is not downloaded after CopyToCache", bestID)
}

// definitionUpdate reports whether a title is a Defender definition update.
func definitionUpdate(title string) bool {
	t := strings.ToLower(title)
	return strings.Contains(t, "security intelligence") || strings.Contains(t, "definition update") || strings.Contains(t, "kb2267602")
}

func download(t *testing.T, ctx context.Context, client *http.Client, url, p string) string {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("download %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download %s: %s", url, resp.Status)
	}
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(io.MultiWriter(f, h), resp.Body); err != nil {
		t.Fatalf("download %s: %v", url, err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// downloadedIDs returns the missing updates Windows already has the files of.
func downloadedIDs(t *testing.T, ctx context.Context) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	err := withCOM(ctx, func() error {
		session, err := newWUASession()
		if err != nil {
			return err
		}
		defer session.Release()
		ups, err := search(session)
		if err != nil {
			return err
		}
		defer ups.Release()
		for i := 0; i < count(ups); i++ {
			u, err := dispProp(ups, "Item", i)
			if err != nil {
				continue
			}
			func(u *ole.IDispatch) {
				defer u.Release()
				ident, err := dispProp(u, "Identity")
				if err != nil {
					return
				}
				defer ident.Release()
				if boolProp(u, "IsDownloaded") {
					out[strings.ToLower(strProp(ident, "UpdateID"))] = true
				}
			}(u)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	return out
}
