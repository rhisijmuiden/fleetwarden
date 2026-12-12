//go:build windows

package agent

// Windows Update backend: the Windows Update Agent API (WUA) through COM. It
// uses the update source Windows is configured for (Microsoft Update, or a
// WSUS server set by policy).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows/registry"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

type wuaBackend struct{}

func newPlatformPatchBackend() PatchBackend { return wuaBackend{} }

// withCOM runs fn on a locked thread with COM initialised. WUA calls block,
// so they run in their own goroutine; ctx only stops the wait.
func withCOM(ctx context.Context, fn func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
			var oe *ole.OleError
			// S_FALSE: already initialised on this thread.
			if !errors.As(err, &oe) || oe.Code() != 1 {
				done <- fmt.Errorf("COM: %w", err)
				return
			}
		}
		defer ole.CoUninitialize()
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Errorf("windows update: %v", r)
			}
		}()
		done <- fn()
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func createDispatch(progID string) (*ole.IDispatch, error) {
	unk, err := oleutil.CreateObject(progID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", progID, err)
	}
	defer unk.Release()
	return unk.QueryInterface(ole.IID_IDispatch)
}

func dispProp(d *ole.IDispatch, name string, args ...any) (*ole.IDispatch, error) {
	v, err := oleutil.GetProperty(d, name, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if v.VT != ole.VT_DISPATCH || v.ToIDispatch() == nil {
		return nil, fmt.Errorf("%s: no object", name)
	}
	return v.ToIDispatch(), nil
}

func valProp(d *ole.IDispatch, name string) any {
	v, err := oleutil.GetProperty(d, name)
	if err != nil {
		return nil
	}
	defer v.Clear() //nolint:errcheck
	return v.Value()
}

func strProp(d *ole.IDispatch, name string) string {
	if s, ok := valProp(d, name).(string); ok {
		return s
	}
	return ""
}

func intProp(d *ole.IDispatch, name string) int64 {
	switch v := valProp(d, name).(type) {
	case int64:
		return v
	case int32:
		return int64(v)
	case int16:
		return int64(v)
	case uint32:
		return int64(v)
	case int:
		return int64(v)
	case uint8:
		return int64(v)
	case float64:
		return int64(v)
	case bool:
		if v {
			return 1
		}
	}
	return 0
}

func boolProp(d *ole.IDispatch, name string) bool {
	b, _ := valProp(d, name).(bool)
	return b
}

func count(d *ole.IDispatch) int { return int(intProp(d, "Count")) }

func newWUASession() (*ole.IDispatch, error) {
	s, err := createDispatch("Microsoft.Update.Session")
	if err != nil {
		return nil, err
	}
	_, _ = oleutil.PutProperty(s, "ClientApplicationID", wuaClientID)
	return s, nil
}

// softwareCriteria finds the missing software updates. Drivers are left
// out: they only come through the repository.
const softwareCriteria = "IsInstalled=0 and IsHidden=0 and Type='Software'"

// search returns the IUpdateCollection of missing software updates, from
// Microsoft or from the offline catalog as the offline scan mode says.
func search(session *ole.IDispatch) (*ole.IDispatch, error) {
	ups, _, err := searchScan(session)
	return ups, err
}

// searchScan is search that also reports whether the offline catalog was used.
func searchScan(session *ole.IDispatch) (*ole.IDispatch, bool, error) {
	mode, cab := offlineSettings()
	if mode == "" {
		dropOfflineService()
	}
	if mode == agentproto.OfflineScanAlways {
		if cab == "" {
			return nil, true, errors.New("offline scan: " + errNoScanCab.Error())
		}
		ups, err := searchOffline(session, softwareCriteria, cab)
		return ups, true, err
	}
	ups, err := searchFor(session, softwareCriteria)
	if err != nil && mode == agentproto.OfflineScanFallback && cab != "" {
		off, oerr := searchOffline(session, softwareCriteria, cab)
		if oerr == nil {
			return off, true, nil
		}
		err = fmt.Errorf("%w; offline scan: %w", err, oerr)
	}
	return ups, false, err
}

// ---- offline scan catalog (wsusscn2.cab) ----

// wuaClientID is FleetWarden's client application ID at Windows Update.
const wuaClientID = "FleetWarden"

// offlineServiceName names the scan package service FleetWarden registers.
const offlineServiceName = "FleetWarden offline scan"

// ssOthers: search the service named by ServiceID.
const ssOthers = 3

// usoNonVolatileService keeps a scan package registration in Windows
// Update's data store until it is removed.
const usoNonVolatileService = 1

var offline struct {
	sync.Mutex
	mode, cab  string
	registered bool // a registration may be left behind
	swept      bool // registrations of earlier runs were looked for
}

// SetOfflineScan sets the offline scan mode and catalog (OfflineScanner).
func (wuaBackend) SetOfflineScan(mode, cabPath string) {
	offline.Lock()
	offline.mode, offline.cab = mode, cabPath
	offline.Unlock()
}

func offlineSettings() (string, string) {
	offline.Lock()
	defer offline.Unlock()
	return offline.mode, offline.cab
}

// searchOffline searches the offline catalog. Windows keeps a scan package
// registration only while the service manager that made it exists, so the
// catalog is registered for each search (Windows checks Microsoft's
// signature here) and removed afterwards.
func searchOffline(session *ole.IDispatch, criteria, cab string) (*ole.IDispatch, error) {
	if _, err := os.Stat(cab); err != nil {
		return nil, err
	}
	offline.Lock()
	defer offline.Unlock()
	sm, err := createDispatch("Microsoft.Update.ServiceManager")
	if err != nil {
		return nil, err
	}
	defer sm.Release()
	// Scan package registrations belong to the client application that made
	// them; the searcher's session uses the same ID.
	_, _ = oleutil.PutProperty(sm, "ClientApplicationID", wuaClientID)
	removeOfflineServices(sm)
	// usoNonVolatileService: a volatile registration (0) is unknown to the
	// searcher on current Windows versions (0x80248014); it is removed below.
	svc, err := dispCall(sm, "AddScanPackageService", offlineServiceName, cab, int32(usoNonVolatileService))
	if err != nil {
		return nil, fmt.Errorf("register the offline scan catalog: %w", err)
	}
	id := strProp(svc, "ServiceID")
	svc.Release()
	offline.registered = true
	defer func() {
		_, _ = oleutil.CallMethod(sm, "RemoveService", id)
		offline.registered = false
	}()
	if id == "" {
		return nil, errors.New("register the offline scan catalog: no service ID")
	}
	ups, err := searchService(session, criteria, id)
	if err != nil && strings.Contains(err.Error(), "0x80248014") {
		// The session may not see a service added after it started: retry
		// with a new one (WU_E_DS_UNKNOWNSERVICE).
		if fresh, ferr := newWUASession(); ferr == nil {
			defer fresh.Release()
			var err2 error
			if ups, err2 = searchService(fresh, criteria, id); err2 == nil {
				return ups, nil
			}
			err = fmt.Errorf("%w; new session: %w", err, err2)
		}
	}
	return ups, err
}

// searchService searches one update service (ssOthers).
func searchService(session *ole.IDispatch, criteria, id string) (*ole.IDispatch, error) {
	searcher, err := dispCall(session, "CreateUpdateSearcher")
	if err != nil {
		return nil, err
	}
	defer searcher.Release()
	if _, err := oleutil.PutProperty(searcher, "ServerSelection", int32(ssOthers)); err != nil {
		return nil, err
	}
	if _, err := oleutil.PutProperty(searcher, "ServiceID", id); err != nil {
		return nil, err
	}
	res, err := dispCall(searcher, "Search", criteria)
	if err != nil {
		return nil, err
	}
	defer res.Release()
	return dispProp(res, "Updates")
}

// removeOfflineServices removes every scan package service FleetWarden
// registered (also by an earlier agent run).
func removeOfflineServices(sm *ole.IDispatch) {
	services, err := dispProp(sm, "Services")
	if err != nil {
		return
	}
	defer services.Release()
	var ids []string
	for i := 0; i < count(services); i++ {
		svc, err := dispProp(services, "Item", i)
		if err != nil {
			continue
		}
		if strProp(svc, "Name") == offlineServiceName {
			ids = append(ids, strProp(svc, "ServiceID"))
		}
		svc.Release()
	}
	for _, id := range ids {
		_, _ = oleutil.CallMethod(sm, "RemoveService", id)
	}
}

// dropOfflineService removes a registration an earlier run may have left
// when offline scanning is off.
func dropOfflineService() {
	offline.Lock()
	defer offline.Unlock()
	if offline.swept && !offline.registered {
		return
	}
	if sm, err := createDispatch("Microsoft.Update.ServiceManager"); err == nil {
		removeOfflineServices(sm)
		sm.Release()
	}
	offline.registered, offline.swept = false, true
}

func searchFor(session *ole.IDispatch, criteria string) (*ole.IDispatch, error) {
	searcher, err := dispCall(session, "CreateUpdateSearcher")
	if err != nil {
		return nil, err
	}
	defer searcher.Release()
	_, _ = oleutil.PutProperty(searcher, "Online", true)
	res, err := dispCall(searcher, "Search", criteria)
	if err != nil {
		return nil, err
	}
	defer res.Release()
	return dispProp(res, "Updates")
}

func dispCall(d *ole.IDispatch, name string, args ...any) (*ole.IDispatch, error) {
	v, err := oleutil.CallMethod(d, name, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w%s", name, err, comCode(err))
	}
	if v.VT != ole.VT_DISPATCH || v.ToIDispatch() == nil {
		return nil, fmt.Errorf("%s: no object", name)
	}
	return v.ToIDispatch(), nil
}

// comCode names the HRESULT behind a COM exception, such as
// " (0x8024402c)", which Windows Update's error descriptions often leave out.
func comCode(err error) string {
	var oe *ole.OleError
	if !errors.As(err, &oe) {
		return ""
	}
	if ex, ok := oe.SubError().(ole.EXCEPINFO); ok && ex.SCODE() != 0 {
		return fmt.Sprintf(" (%#x)", ex.SCODE())
	}
	if oe.Code() != 0 {
		return fmt.Sprintf(" (%#x)", uint32(oe.Code()))
	}
	return ""
}

func describeUpdate(u *ole.IDispatch) agentproto.PatchUpdate {
	var out agentproto.PatchUpdate
	if ident, err := dispProp(u, "Identity"); err == nil {
		out.ID = strings.ToLower(strProp(ident, "UpdateID"))
		ident.Release()
	}
	out.Title = strProp(u, "Title")
	out.Severity = strProp(u, "MsrcSeverity")
	if kbs, err := dispProp(u, "KBArticleIDs"); err == nil {
		if count(kbs) > 0 {
			if v, err := oleutil.GetProperty(kbs, "Item", 0); err == nil {
				out.KB = "KB" + v.ToString()
				v.Clear() //nolint:errcheck
			}
		}
		kbs.Release()
	}
	if t, ok := valProp(u, "LastDeploymentChangeTime").(time.Time); ok && t.Year() > 2000 {
		out.ReleasedAt = t.UTC()
	}
	switch v := valProp(u, "MaxDownloadSize").(type) {
	case int64:
		out.SizeBytes = v
	case float64:
		out.SizeBytes = int64(v)
	}
	if ib, err := dispProp(u, "InstallationBehavior"); err == nil {
		out.RebootRequired = intProp(ib, "RebootBehavior") != 0
		ib.Release()
	}
	var classes []string
	if cats, err := dispProp(u, "Categories"); err == nil {
		for i := 0; i < count(cats); i++ {
			c, err := dispProp(cats, "Item", i)
			if err != nil {
				continue
			}
			if strProp(c, "Type") == "UpdateClassification" {
				classes = append(classes, strProp(c, "CategoryID"))
			}
			c.Release()
		}
		cats.Release()
	}
	out.Category = wuaCategory(classes, out.Title, intProp(u, "Type") == 2)
	if wuListFiles.Load() {
		out.Files = updateFiles(u)
	}
	return out
}

// wuListFiles is set while the server caches updates (PatchConfig.CacheUpdates).
var wuListFiles atomic.Bool

// maxUpdateFiles caps the files reported for one update.
const maxUpdateFiles = 64

// updateFiles lists the download files of an update and, for a bundle such
// as a cumulative update, of each bundled update.
func updateFiles(u *ole.IDispatch) []agentproto.UpdateFile {
	var out []agentproto.UpdateFile
	add := func(d *ole.IDispatch, leaf string) {
		dc, err := dispProp(d, "DownloadContents")
		if err != nil {
			return
		}
		defer dc.Release()
		for i := 0; i < count(dc) && len(out) < maxUpdateFiles; i++ {
			c, err := dispProp(dc, "Item", i)
			if err != nil {
				continue
			}
			if url := strProp(c, "DownloadUrl"); url != "" {
				out = append(out, agentproto.UpdateFile{URL: url, Leaf: leaf})
			}
			c.Release()
		}
	}
	add(u, "")
	if bundled, err := dispProp(u, "BundledUpdates"); err == nil {
		for i := 0; i < count(bundled); i++ {
			b, err := dispProp(bundled, "Item", i)
			if err != nil {
				continue
			}
			leaf := ""
			if ident, err := dispProp(b, "Identity"); err == nil {
				leaf = strings.ToLower(strProp(ident, "UpdateID"))
				ident.Release()
			}
			if leaf != "" {
				add(b, leaf)
			}
			b.Release()
		}
		bundled.Release()
	}
	return out
}

// Stage hands cached files to Windows Update (IUpdate2::CopyToCache), so the
// install that follows does not download them. files maps update IDs to
// leaf IDs (empty: the update itself) to the file paths.
func (wuaBackend) Stage(ctx context.Context, files map[string]map[string][]string) map[string]error {
	out := map[string]error{}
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
			id := ""
			if ident, err := dispProp(u, "Identity"); err == nil {
				id = strings.ToLower(strProp(ident, "UpdateID"))
				ident.Release()
			}
			if leaves, ok := files[id]; ok {
				if err := copyToCache(u, leaves); err != nil {
					offered := map[string]bool{}
					for _, f := range updateFiles(u) {
						offered[OfferedKey(f.Leaf, path.Base(f.URL))] = true
					}
					out[id] = &UnstagedError{Err: err, Offered: offered}
				} else {
					out[id] = nil
				}
			}
			u.Release()
		}
		return nil
	})
	for id := range files {
		if _, ok := out[id]; !ok {
			if err != nil {
				out[id] = err
			} else {
				out[id] = errors.New("no longer offered by Windows Update")
			}
		}
	}
	return out
}

func copyToCache(u *ole.IDispatch, leaves map[string][]string) error {
	put := func(d *ole.IDispatch, paths []string) error {
		coll, err := createDispatch("Microsoft.Update.StringColl")
		if err != nil {
			return err
		}
		defer coll.Release()
		for _, p := range paths {
			if _, err := oleutil.CallMethod(coll, "Add", p); err != nil {
				return err
			}
		}
		if _, err := oleutil.CallMethod(d, "CopyToCache", coll); err != nil {
			return fmt.Errorf("CopyToCache: %w%s", err, comCode(err))
		}
		return nil
	}
	var errs []error
	if paths := leaves[""]; len(paths) > 0 {
		errs = append(errs, put(u, paths))
	}
	if bundled, err := dispProp(u, "BundledUpdates"); err == nil {
		defer bundled.Release()
		for i := 0; i < count(bundled); i++ {
			b, err := dispProp(bundled, "Item", i)
			if err != nil {
				continue
			}
			if ident, err := dispProp(b, "Identity"); err == nil {
				if paths := leaves[strings.ToLower(strProp(ident, "UpdateID"))]; len(paths) > 0 {
					errs = append(errs, put(b, paths))
				}
				ident.Release()
			}
			b.Release()
		}
	}
	return errors.Join(errs...)
}

func (wuaBackend) Scan(ctx context.Context) (agentproto.PatchScanResult, error) {
	res := agentproto.PatchScanResult{Source: wuaSource(false), Updates: []agentproto.PatchUpdate{}}
	err := withCOM(ctx, func() error {
		session, err := newWUASession()
		if err != nil {
			return err
		}
		defer session.Release()
		if sm, err := createDispatch("Microsoft.Update.ServiceManager"); err == nil {
			res.Source = wuaSource(microsoftUpdateRegistered(sm))
			sm.Release()
		}
		ups, usedOffline, err := searchScan(session)
		if usedOffline {
			res.Source = agentproto.SourceOfflineScan
		}
		if err != nil {
			return err
		}
		defer ups.Release()
		for i := 0; i < count(ups); i++ {
			u, err := dispProp(ups, "Item", i)
			if err != nil {
				continue
			}
			if d := describeUpdate(u); d.ID != "" {
				res.Updates = append(res.Updates, d)
			}
			u.Release()
		}
		return nil
	})
	res.RebootPending = wuaRebootPending(ctx)
	res.ScannedAt = time.Now().UTC()
	res.OSBuild, res.OSVersion = windowsBuild()
	res.Conflicts = wuConflicts(winReg{}, mdmUpdatePolicies())
	if err != nil {
		return res, fmt.Errorf("windows update scan: %w", err)
	}
	return res, nil
}

func (wuaBackend) Install(ctx context.Context, ids []string, progress func(string)) ([]agentproto.PatchResult, bool, error) {
	return wuaInstall(ctx, ids, progress, nil)
}

// InstallSteps installs like Install and reports the download and install
// progress of Windows Update (asynchronous WUA calls that are polled).
func (wuaBackend) InstallSteps(ctx context.Context, ids []string, step func(PatchStep)) ([]agentproto.PatchResult, bool, error) {
	return wuaInstall(ctx, ids, func(string) {}, step)
}

// wuaItem is an update in the install collection.
type wuaItem struct {
	id           string
	title        string
	size         int64
	downloaded   bool
	rebootLikely bool
}

// Rough speeds for the time estimate of the progress screen.
const (
	wuaDownloadRate = 20 << 20 // bytes per second
	wuaInstallRate  = 2 << 20  // bytes per second of the download size
	wuaInstallBase  = 45 * time.Second
)

func (it wuaItem) downloadTime() time.Duration {
	if it.downloaded {
		return 0
	}
	return 5*time.Second + time.Duration(it.size/wuaDownloadRate)*time.Second
}

func (it wuaItem) installTime() time.Duration {
	return wuaInstallBase + time.Duration(it.size/wuaInstallRate)*time.Second
}

func wuaInstall(ctx context.Context, ids []string, progress func(string), step func(PatchStep)) ([]agentproto.PatchResult, bool, error) {
	want := map[string]bool{}
	for _, id := range ids {
		want[strings.ToLower(id)] = true
	}
	var results []agentproto.PatchResult
	reboot := false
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
		coll, err := createDispatch("Microsoft.Update.UpdateColl")
		if err != nil {
			return err
		}
		defer coll.Release()
		var order []wuaItem
		for i := 0; i < count(ups); i++ {
			u, err := dispProp(ups, "Item", i)
			if err != nil {
				continue
			}
			id := ""
			if ident, err := dispProp(u, "Identity"); err == nil {
				id = strings.ToLower(strProp(ident, "UpdateID"))
				ident.Release()
			}
			if want[id] {
				if !boolProp(u, "EulaAccepted") {
					_, _ = oleutil.CallMethod(u, "AcceptEula")
				}
				if _, err := oleutil.CallMethod(coll, "Add", u); err == nil {
					d := describeUpdate(u)
					order = append(order, wuaItem{id: id, title: d.Title, size: d.SizeBytes, downloaded: boolProp(u, "IsDownloaded"), rebootLikely: d.RebootRequired})
					delete(want, id)
				}
			}
			u.Release()
		}
		for id := range want {
			results = append(results, agentproto.PatchResult{ID: id, OK: false, Error: "no longer offered by Windows Update"})
		}
		if len(order) == 0 {
			return nil
		}
		// The share of the download in the whole job, by expected time.
		var dlTime, inTime time.Duration
		rebootLikely := false
		for _, it := range order {
			dlTime += it.downloadTime()
			inTime += it.installTime()
			rebootLikely = rebootLikely || it.rebootLikely
		}
		dlShare := 0.0
		if dlTime+inTime > 0 {
			dlShare = float64(dlTime) / float64(dlTime+inTime)
		}
		n := len(order)
		report := func(phase string, from, to float64, pct int64, idx int64, expect func(wuaItem) time.Duration) {
			if step == nil {
				return
			}
			i := int(min(max(idx, 0), int64(n-1)))
			frac := float64(pct) / 100
			step(PatchStep{Phase: phase, Index: i + 1, Total: n, Title: order[i].title, From: from, To: to,
				Fraction: frac, Ceiling: min(1, max(frac, float64(i+1)/float64(n))), Expect: max(expect(order[i]), 5*time.Second), RebootLikely: rebootLikely})
		}

		progress(fmt.Sprintf("downloading %d update(s)", n))
		report(PhaseDownloading, 0, dlShare, 0, 0, wuaItem.downloadTime)
		dl, err := dispCall(session, "CreateUpdateDownloader")
		if err != nil {
			return err
		}
		defer dl.Release()
		if _, err := oleutil.PutProperty(dl, "Updates", coll); err != nil {
			return err
		}
		dres, err := wuaRun(ctx, dl, "Download", step != nil, func(p *ole.IDispatch) {
			report(PhaseDownloading, 0, dlShare, intProp(p, "PercentComplete"), intProp(p, "CurrentUpdateIndex"), wuaItem.downloadTime)
		})
		if err != nil {
			return fmt.Errorf("download: %w", err)
		}
		dres.Release()

		progress(fmt.Sprintf("installing %d update(s)", n))
		report(PhaseInstalling, dlShare, 1, 0, 0, wuaItem.installTime)
		inst, err := dispCall(session, "CreateUpdateInstaller")
		if err != nil {
			return err
		}
		defer inst.Release()
		_, _ = oleutil.PutProperty(inst, "ForceQuiet", true)
		if _, err := oleutil.PutProperty(inst, "Updates", coll); err != nil {
			return err
		}
		ires, err := wuaRun(ctx, inst, "Install", step != nil, func(p *ole.IDispatch) {
			report(PhaseInstalling, dlShare, 1, intProp(p, "PercentComplete"), intProp(p, "CurrentUpdateIndex"), wuaItem.installTime)
		})
		if err != nil {
			return fmt.Errorf("install: %w", err)
		}
		defer ires.Release()
		reboot = boolProp(ires, "RebootRequired")
		for i, it := range order {
			r, err := dispCall(ires, "GetUpdateResult", i)
			if err != nil {
				results = append(results, agentproto.PatchResult{ID: it.id, Error: err.Error()})
				continue
			}
			code := int(intProp(r, "ResultCode"))
			hr := int32(intProp(r, "HResult"))
			if boolProp(r, "RebootRequired") {
				reboot = true
			}
			r.Release()
			res := agentproto.PatchResult{ID: it.id, OK: wuaResultOK(code)}
			if !res.OK {
				res.Error = wuaResultText(code, hr)
			}
			results = append(results, res)
		}
		return nil
	})
	if err != nil {
		return results, reboot || wuaRebootPending(ctx), fmt.Errorf("windows update: %w", err)
	}
	return results, reboot || wuaRebootPending(ctx), nil
}

func (wuaBackend) RebootPending(ctx context.Context) bool { return wuaRebootPending(ctx) }

func wuaRebootPending(ctx context.Context) bool {
	for _, k := range []string{
		`SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired`,
		`SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending`,
	} {
		if key, err := registry.OpenKey(registry.LOCAL_MACHINE, k, registry.QUERY_VALUE); err == nil {
			key.Close()
			return true
		}
	}
	pending := false
	_ = withCOM(ctx, func() error {
		si, err := createDispatch("Microsoft.Update.SystemInfo")
		if err != nil {
			return err
		}
		defer si.Release()
		pending = boolProp(si, "RebootRequired")
		return nil
	})
	return pending
}

// Reboot restarts in one minute; logged-on users see the message.
func (wuaBackend) Reboot(ctx context.Context, message string) error {
	out, err := exec.CommandContext(ctx, "shutdown.exe", "/r", "/t", "60", "/d", "p:2:17", "/c", message).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

const (
	auPolicyKey  = `SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate\AU`
	auMarker     = "FleetWardenManaged"
	auNoAutoUpd  = "NoAutoUpdate"
	wuPolicyKey  = `SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate`
	wuServerName = "WUServer"
)

// Configure applies the takeover: Windows' own automatic updates, the
// Windows Update settings and the Microsoft Update service.
func (wuaBackend) Configure(cfg agentproto.PatchConfig) error {
	wuListFiles.Store(cfg.Managed && cfg.CacheUpdates)
	errs := []error{configureAutoUpdate(cfg), configureWUSettings(cfg, time.Now())}
	errs = append(errs, configureMicrosoftUpdate(cfg.Managed && cfg.MicrosoftUpdate))
	return errors.Join(errs...)
}

// configureAutoUpdate turns Windows' own automatic updates off while FleetWarden takes
// over, and restores them (only what it set itself) when it no longer does.
func configureAutoUpdate(cfg agentproto.PatchConfig) error {
	take := cfg.Managed && cfg.TakeOverWindowsUpdate
	if take {
		k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, auPolicyKey, registry.SET_VALUE|registry.QUERY_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		if v, _, err := k.GetIntegerValue(auNoAutoUpd); err == nil && v == 1 {
			if _, _, err := k.GetIntegerValue(auMarker); err != nil {
				return nil // set by someone else (GPO); leave it alone
			}
		}
		if err := k.SetDWordValue(auNoAutoUpd, 1); err != nil {
			return err
		}
		return k.SetDWordValue(auMarker, 1)
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, auPolicyKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	if _, _, err := k.GetIntegerValue(auMarker); err != nil {
		return nil
	}
	_ = k.DeleteValue(auNoAutoUpd)
	return k.DeleteValue(auMarker)
}

// ---- Windows Update settings ----

const (
	fwStateKey     = `SOFTWARE\FleetWarden`
	fwOwnedValue   = "WindowsUpdateSettings" // JSON: the values FleetWarden replaced
	fwMUAddedValue = "MicrosoftUpdateAdded"  // 1 when FleetWarden registered Microsoft Update
	// microsoftUpdateID is the Microsoft Update service.
	microsoftUpdateID = "7971f918-a847-4430-9279-4a52d1efe18d"
)

var wuSettingsMu sync.Mutex

type winReg struct{}

func (winReg) Get(key, name string) wuSaved {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE)
	if err != nil {
		return wuSaved{}
	}
	defer k.Close()
	_, typ, err := k.GetValue(name, nil)
	if err != nil {
		return wuSaved{}
	}
	switch typ {
	case registry.SZ, registry.EXPAND_SZ:
		v, _, _ := k.GetStringValue(name)
		return wuSaved{Exists: true, IsStr: true, Str: v}
	case registry.DWORD, registry.QWORD:
		v, _, _ := k.GetIntegerValue(name)
		return wuSaved{Exists: true, DWord: uint32(v)}
	}
	return wuSaved{Exists: true}
}

func (winReg) Set(v wuRegValue) error {
	if v.Delete {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, v.Key, registry.SET_VALUE)
		if err != nil {
			return nil // no key, so no value
		}
		defer k.Close()
		if err := k.DeleteValue(v.Name); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, v.Key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if v.IsStr {
		return k.SetStringValue(v.Name, v.Str)
	}
	return k.SetDWordValue(v.Name, v.DWord)
}

func (r winReg) Restore(key, name string, old wuSaved) error {
	if !old.Exists {
		return r.Set(wuRegValue{Key: key, Name: name, Delete: true})
	}
	return r.Set(wuRegValue{Key: key, Name: name, IsStr: old.IsStr, Str: old.Str, DWord: old.DWord})
}

func configureWUSettings(cfg agentproto.PatchConfig, now time.Time) error {
	wuSettingsMu.Lock()
	defer wuSettingsMu.Unlock()
	owned := map[string]wuOwned{}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, fwStateKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if raw, _, err := k.GetStringValue(fwOwnedValue); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &owned)
	}
	applyErr := applyWUSettings(winReg{}, owned, wuSettingValues(cfg, now))
	if len(owned) == 0 {
		_ = k.DeleteValue(fwOwnedValue)
		return applyErr
	}
	raw, err := json.Marshal(owned)
	if err != nil {
		return err
	}
	return errors.Join(applyErr, k.SetStringValue(fwOwnedValue, string(raw)))
}

// configureMicrosoftUpdate registers the Microsoft Update service, or
// removes it again when FleetWarden registered it.
func configureMicrosoftUpdate(on bool) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, fwStateKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	added, _, _ := k.GetIntegerValue(fwMUAddedValue)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return withCOM(ctx, func() error {
		sm, err := createDispatch("Microsoft.Update.ServiceManager")
		if err != nil {
			return err
		}
		defer sm.Release()
		_, _ = oleutil.PutProperty(sm, "ClientApplicationID", "FleetWarden")
		registered := microsoftUpdateRegistered(sm)
		switch {
		case on && !registered:
			// 7 = allow pending + online registration, and make it the AU service.
			if _, err := oleutil.CallMethod(sm, "AddService2", microsoftUpdateID, 7, ""); err != nil {
				return fmt.Errorf("register Microsoft Update: %w", err)
			}
			return k.SetDWordValue(fwMUAddedValue, 1)
		case !on && registered && added == 1:
			if _, err := oleutil.CallMethod(sm, "RemoveService", microsoftUpdateID); err != nil {
				return fmt.Errorf("remove Microsoft Update: %w", err)
			}
			return k.DeleteValue(fwMUAddedValue)
		case !on && !registered && added == 1:
			return k.DeleteValue(fwMUAddedValue)
		}
		return nil
	})
}

func microsoftUpdateRegistered(sm *ole.IDispatch) bool {
	svcs, err := dispProp(sm, "Services")
	if err != nil {
		return false
	}
	defer svcs.Release()
	for i := 0; i < count(svcs); i++ {
		svc, err := dispProp(svcs, "Item", i)
		if err != nil {
			continue
		}
		id := strings.ToLower(strProp(svc, "ServiceID"))
		svc.Release()
		if id == microsoftUpdateID {
			return true
		}
	}
	return false
}

// windowsBuild returns the build (10.0.26100.2605) and feature version (24H2).
func windowsBuild() (string, string) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err != nil {
		return "", ""
	}
	defer k.Close()
	build, _, _ := k.GetStringValue("CurrentBuild")
	major, _, err1 := k.GetIntegerValue("CurrentMajorVersionNumber")
	minor, _, _ := k.GetIntegerValue("CurrentMinorVersionNumber")
	ubr, _, err2 := k.GetIntegerValue("UBR")
	display, _, _ := k.GetStringValue("DisplayVersion")
	if build == "" {
		return "", display
	}
	if err1 != nil {
		major = 10
	}
	out := fmt.Sprintf("%d.%d.%s", major, minor, build)
	if err2 == nil {
		out += "." + strconv.FormatUint(ubr, 10)
	}
	return out, display
}

// mdmUpdatePolicies reports whether Intune (MDM) sets update policies.
func mdmUpdatePolicies() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, wuMDMPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return false
	}
	for _, n := range names {
		// Intune writes *_ProviderSet / *_WinningProvider next to each policy.
		if !strings.HasSuffix(n, "_ProviderSet") && !strings.HasSuffix(n, "_WinningProvider") && !strings.HasSuffix(n, "_LastWrite") {
			return true
		}
	}
	return false
}

// wuaSource reports where Windows gets updates: a WSUS server, Microsoft
// Update (Windows and other Microsoft products, registered by FleetWarden or
// anyone else) or Windows Update.
func wuaSource(microsoftUpdate bool) string {
	if src := wsusSource(); src != "" {
		return src
	}
	if microsoftUpdate {
		return "microsoft-update"
	}
	return "windows-update"
}

func wsusSource() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, auPolicyKey, registry.QUERY_VALUE)
	if err == nil {
		defer k.Close()
		if v, _, err := k.GetIntegerValue("UseWUServer"); err == nil && v == 1 {
			if w, err := registry.OpenKey(registry.LOCAL_MACHINE, wuPolicyKey, registry.QUERY_VALUE); err == nil {
				defer w.Close()
				if s, _, err := w.GetStringValue(wuServerName); err == nil && s != "" {
					return "wsus"
				}
			}
		}
	}
	return ""
}
