//go:build windows

package agent

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

// TestWUAAsyncDownloadProgress downloads the smallest missing update with
// BeginDownload and the do-nothing callback object, and checks that the
// progress can be polled and the download finishes. It proves the progress
// screen's data path on a real Windows Update Agent.
func TestWUAAsyncDownloadProgress(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if nopDispatch() == nil {
		t.Fatal("no callback object")
	}
	// t.Skip and t.Fatal stop only the calling goroutine, so the COM
	// goroutine reports through its error instead.
	var skip string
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
		best, bestSize := -1, int64(-1)
		for i := 0; i < count(ups); i++ {
			u, err := dispProp(ups, "Item", i)
			if err != nil {
				continue
			}
			d := describeUpdate(u)
			if !boolProp(u, "IsDownloaded") && d.SizeBytes > 0 && d.SizeBytes < 600<<20 && (bestSize < 0 || d.SizeBytes < bestSize) {
				best, bestSize = i, d.SizeBytes
			}
			u.Release()
		}
		if best < 0 {
			skip = fmt.Sprintf("no missing update to download (%d missing)", count(ups))
			return nil
		}
		u, _ := dispProp(ups, "Item", best)
		defer u.Release()
		t.Logf("downloading %q (%d bytes)", describeUpdate(u).Title, bestSize)
		coll, err := createDispatch("Microsoft.Update.UpdateColl")
		if err != nil {
			return err
		}
		defer coll.Release()
		if _, err := oleutil.CallMethod(coll, "Add", u); err != nil {
			return err
		}
		dl, err := dispCall(session, "CreateUpdateDownloader")
		if err != nil {
			return err
		}
		defer dl.Release()
		if _, err := oleutil.PutProperty(dl, "Updates", coll); err != nil {
			return err
		}
		// Begin itself must work (no silent fallback in this test).
		job, err := dispCall(dl, "BeginDownload", nopDispatch(), nopDispatch(), "")
		if err != nil {
			return fmt.Errorf("BeginDownload: %w", err)
		}
		_, _ = oleutil.CallMethod(job, "RequestAbort")
		for !boolProp(job, "IsCompleted") {
			time.Sleep(200 * time.Millisecond)
		}
		if r, err := dispCall(dl, "EndDownload", job); err == nil {
			r.Release()
		}
		job.Release()

		polls, last := 0, int64(-1)
		res, err := wuaRun(ctx, dl, "Download", true, func(p *ole.IDispatch) {
			polls++
			last = intProp(p, "PercentComplete")
		})
		if err != nil {
			return fmt.Errorf("download: %w", err)
		}
		defer res.Release()
		code := intProp(res, "ResultCode")
		t.Logf("result code %d after %d progress polls, last %d%%", code, polls, last)
		if polls == 0 {
			return errors.New("no progress polled")
		}
		if code != 2 && code != 3 { // succeeded, succeeded with errors
			return fmt.Errorf("download result code %d", code)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if skip != "" {
		t.Skip(skip)
	}
}
