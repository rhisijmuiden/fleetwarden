//go:build windows

package agent

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// TestWUACopyToCacheMulti stages a missing update with several download
// files (such as a .NET cumulative update, a bundle of one update per .NET
// version) leaf by leaf, and logs how Windows answers each CopyToCache, so
// cached multi-file updates can be checked online and with the offline
// catalog.
func TestWUACopyToCacheMulti(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	wuListFiles.Store(true)
	defer wuListFiles.Store(false)
	stageMultiFile(t, ctx, wuaBackend{})
}

// stageMultiFile is the body of TestWUACopyToCacheMulti, also run with the
// offline catalog by TestWUAOfflineScan.
func stageMultiFile(t *testing.T, ctx context.Context, be wuaBackend) {
	res, err := be.Scan(ctx)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	client := &http.Client{Timeout: 20 * time.Minute}
	const maxTotal = 400 << 20
	var pick *agentproto.PatchUpdate
	for i, u := range res.Updates {
		if len(u.Files) < 2 {
			continue
		}
		var total int64
		for _, f := range u.Files {
			req, _ := http.NewRequestWithContext(ctx, http.MethodHead, f.URL, nil)
			resp, err := client.Do(req)
			if err != nil || resp.StatusCode != http.StatusOK {
				total = -1
				break
			}
			resp.Body.Close()
			total += resp.ContentLength
		}
		t.Logf("candidate %s %q: %d files, %d bytes", u.ID, u.Title, len(u.Files), total)
		if total > 0 && total <= maxTotal && pick == nil {
			pick = &res.Updates[i]
		}
	}
	if pick == nil {
		t.Skipf("no missing update with several files under the limit (%d missing, source %s)", len(res.Updates), res.Source)
	}
	dir := t.TempDir()
	leaves := map[string][]string{}
	for i, f := range pick.Files {
		// Windows matches staged files by their original name.
		sub := filepath.Join(dir, fmt.Sprint(i))
		if err := os.Mkdir(sub, 0o700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(sub, path.Base(f.URL))
		download(t, ctx, client, f.URL, p)
		leaves[f.Leaf] = append(leaves[f.Leaf], p)
		t.Logf("file %s leaf %q", path.Base(f.URL), f.Leaf)
	}

	// Walk the update as Windows offers it and stage leaf by leaf.
	err = withCOM(ctx, func() error {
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
			ident, _ := dispProp(u, "Identity")
			id := strings.ToLower(strProp(ident, "UpdateID"))
			ident.Release()
			if id != strings.ToLower(pick.ID) {
				u.Release()
				continue
			}
			describeTree(t, u, "", 0)
			tryCopy(t, "update", u, leaves[""])
			if bundled, err := dispProp(u, "BundledUpdates"); err == nil {
				for j := 0; j < count(bundled); j++ {
					b, err := dispProp(bundled, "Item", j)
					if err != nil {
						continue
					}
					bi, _ := dispProp(b, "Identity")
					leaf := strings.ToLower(strProp(bi, "UpdateID"))
					bi.Release()
					tryCopy(t, "leaf "+leaf, b, leaves[leaf])
					b.Release()
				}
				bundled.Release()
			}
			t.Logf("after staging: IsDownloaded=%v", boolProp(u, "IsDownloaded"))
			u.Release()
		}
		return nil
	})
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if !downloadedIDs(t, ctx)[strings.ToLower(pick.ID)] {
		t.Errorf("update %s is not downloaded after staging", pick.ID)
	}
}

func tryCopy(t *testing.T, what string, d *ole.IDispatch, paths []string) {
	t.Helper()
	if len(paths) == 0 {
		t.Logf("%s: no files", what)
		return
	}
	coll, err := createDispatch("Microsoft.Update.StringColl")
	if err != nil {
		t.Fatal(err)
	}
	defer coll.Release()
	for _, p := range paths {
		_, _ = oleutil.CallMethod(coll, "Add", p)
	}
	if _, err := oleutil.CallMethod(d, "CopyToCache", coll); err != nil {
		t.Logf("%s: CopyToCache %v%s (files %v)", what, err, comCode(err), paths)
	} else {
		t.Logf("%s: CopyToCache ok (%d files)", what, len(paths))
		return
	}
	if len(paths) < 2 {
		return
	}
	// Variants: all files in one folder, and each file on its own.
	one := t.TempDir()
	var moved []string
	for _, p := range paths {
		dst := filepath.Join(one, filepath.Base(p))
		if b, err := os.ReadFile(p); err == nil && os.WriteFile(dst, b, 0o600) == nil {
			moved = append(moved, dst)
		}
	}
	try := func(label string, ps []string) {
		c, err := createDispatch("Microsoft.Update.StringColl")
		if err != nil {
			return
		}
		defer c.Release()
		for _, p := range ps {
			_, _ = oleutil.CallMethod(c, "Add", p)
		}
		if _, err := oleutil.CallMethod(d, "CopyToCache", c); err != nil {
			t.Logf("%s %s: %v%s", what, label, err, comCode(err))
			return
		}
		t.Logf("%s %s: ok", what, label)
	}
	try("one folder", moved)
	for _, p := range moved {
		try("only "+filepath.Base(p), []string{p})
	}
	t.Logf("%s after variants: IsDownloaded=%v", what, boolProp(d, "IsDownloaded"))
	// Experiment: add the packages with DISM, as the agent would for a
	// device without internet.
	for _, p := range moved {
		start := time.Now()
		reboot, out, err := dismAddPackage(context.Background(), p)
		t.Logf("%s dism %s: reboot=%v err=%v in %s; %s", what, filepath.Base(p), reboot, err, time.Since(start).Round(time.Second), lastLine(out))
	}
	t.Logf("%s after dism: IsInstalled=%v", what, boolProp(d, "IsInstalled"))
}

// describeTree logs an update and its bundle with their download files.
func describeTree(t *testing.T, u *ole.IDispatch, indent string, depth int) {
	ident, _ := dispProp(u, "Identity")
	id := strProp(ident, "UpdateID")
	ident.Release()
	t.Logf("%s%s %q downloaded=%v installed=%v", indent, id, strProp(u, "Title"), boolProp(u, "IsDownloaded"), boolProp(u, "IsInstalled"))
	if dc, err := dispProp(u, "DownloadContents"); err == nil {
		for i := 0; i < count(dc); i++ {
			if c, err := dispProp(dc, "Item", i); err == nil {
				t.Logf("%s  file %s delta=%v", indent, path.Base(strProp(c, "DownloadUrl")), boolProp(c, "IsDeltaCompressedContent"))
				c.Release()
			}
		}
		dc.Release()
	}
	if depth > 2 {
		return
	}
	if bundled, err := dispProp(u, "BundledUpdates"); err == nil {
		for i := 0; i < count(bundled); i++ {
			if b, err := dispProp(bundled, "Item", i); err == nil {
				describeTree(t, b, indent+"  ", depth+1)
				b.Release()
			}
		}
		bundled.Release()
	}
}
