package server

// Admin > Appliance: updates and known CVEs of the Debian system the server
// itself runs on. The privileged work happens in fleetwarden-os-update
// (root), started by a systemd path unit when the server writes a request
// file. See docs/appliance-contract.md.

import (
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/appliance"
	"github.com/rhisijmuiden/fleetwarden/internal/vulndb"
)

const (
	applianceMaxCVEs = 1000
	applianceLogMax  = 2 << 20 // tail of a run log that is served
)

// Reasons the appliance page is not supported.
const (
	applianceNotDebian     = "not_debian"
	applianceHelperMissing = "helper_missing"
	applianceSystemUser    = "system"
)

// kernelRelease and bootTime describe the running system; tests replace them.
var (
	kernelRelease = func() string {
		raw, err := os.ReadFile("/proc/sys/kernel/osrelease")
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(raw))
	}
	bootTime = func(now time.Time) time.Time {
		raw, err := os.ReadFile("/proc/uptime")
		if err != nil {
			return time.Time{}
		}
		f := strings.Fields(string(raw))
		if len(f) == 0 {
			return time.Time{}
		}
		up, err := strconv.ParseFloat(f[0], 64)
		if err != nil {
			return time.Time{}
		}
		return now.Add(-time.Duration(up * float64(time.Second)))
	}
)

// applianceStored is the "appliance" setting: the user's settings plus
// what the server keeps track of itself.
type applianceStored struct {
	appliance.Settings
	LastReported string `json:"lastReported,omitempty"` // id of the last run whose outcome was reported
	AutoRunID    string `json:"autoRunId,omitempty"`    // id of the last automatic security run
}

func (s *Server) loadAppliance(ctx context.Context) applianceStored {
	var a applianceStored
	_ = s.st.GetSetting(ctx, keyAppliance, &a)
	if !appliance.ValidTime(a.AutoTime) {
		a.AutoTime = appliance.DefaultAutoTime
	}
	return a
}

// dueAutoRun reports whether the daily automatic security run should start.
func dueAutoRun(now time.Time, set appliance.Settings, lastRun *time.Time, running bool) bool {
	return appliance.DueAutoRun(now, set, lastRun, running)
}

type applianceOS struct {
	Name           string `json:"name"`
	Release        string `json:"release"`
	Kernel         string `json:"kernel"`
	Virtualization string `json:"virtualization"`
	Container      bool   `json:"container"`
}

type applianceSummary struct {
	Upgradable  int `json:"upgradable"`
	Security    int `json:"security"`
	CVEs        int `json:"cves"`
	CVEsFixable int `json:"cvesFixable"`
	Critical    int `json:"critical"`
	High        int `json:"high"`
	KEV         int `json:"kev"`
}

type applianceView struct {
	Supported         bool                `json:"supported"`
	UnsupportedReason string              `json:"unsupportedReason"`
	OS                applianceOS         `json:"os"`
	Packages          int                 `json:"packages"`
	State             *appliance.State    `json:"state"`
	Status            appliance.Status    `json:"status"`
	Running           bool                `json:"running"`
	Pending           bool                `json:"pending"`
	Settings          appliance.Settings  `json:"settings"`
	Summary           applianceSummary    `json:"summary"`
	CVESourceSyncedAt *time.Time          `json:"cveSourceSyncedAt"`
	History           []appliance.Status  `json:"history"`
	cves              []appliance.CVE     // for /appliance/cves
	osr               appliance.OSRelease // for the request checks
}

func (s *Server) readOSRelease() appliance.OSRelease {
	f, err := os.Open(s.cfg.OSReleasePath)
	if err != nil {
		return appliance.OSRelease{}
	}
	defer f.Close()
	o, _ := appliance.ParseOSRelease(io.LimitReader(f, 64<<10))
	return o
}

// applianceSupport answers "" when the appliance page works on this server.
func (s *Server) applianceSupport(osr appliance.OSRelease) string {
	if osr.ID != "debian" {
		return applianceNotDebian
	}
	if fi, err := os.Stat(s.cfg.OSUpdateHelper); s.cfg.OSUpdateHelper == "" || err != nil || fi.IsDir() {
		return applianceHelperMissing
	}
	return ""
}

func (s *Server) applianceStatus(now time.Time) appliance.Status {
	st, err := appliance.ReadStatus(s.cfg.OSUpdateStatusDir)
	if err != nil {
		s.log.Warn("appliance status", "err", err)
	}
	return st.Settle(bootTime(now))
}

func (s *Server) installedPackages() []appliance.Package {
	f, err := os.Open(s.cfg.DpkgStatusPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	pkgs, err := appliance.ParseDpkgStatus(f)
	if err != nil {
		s.log.Warn("dpkg status", "err", err)
	}
	return pkgs
}

// applianceCVEs matches the installed packages against the Debian tracker
// data and fills in CVSS, KEV and summary from the CVE table.
func (s *Server) applianceCVEs(ctx context.Context, release string, pkgs []appliance.Package, state *appliance.State) ([]appliance.CVE, error) {
	if release == "" || len(pkgs) == 0 {
		return []appliance.CVE{}, nil
	}
	rows, err := s.st.DebianVulns(ctx, release, appliance.SourcePackages(pkgs))
	if err != nil {
		return nil, err
	}
	adv := make([]appliance.Advisory, 0, len(rows))
	for _, r := range rows {
		adv = append(adv, appliance.Advisory{Package: r.Package, CVE: r.CVE, Status: r.Status, FixedVersion: r.FixedVersion, Urgency: r.Urgency})
	}
	var up []appliance.Upgradable
	if state != nil {
		up = state.Upgradable
	}
	list := appliance.MatchCVEs(pkgs, adv, up)
	ids := make([]string, 0, len(list))
	for _, c := range list {
		ids = append(ids, c.CVE)
	}
	info, err := s.st.CVEInfos(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, c := range list {
		i, ok := info[c.CVE]
		if ok && i.Rejected {
			continue
		}
		if ok {
			c.Summary, c.CVSS, c.KEV = i.Summary, math.Round(i.Score*10)/10, i.KEV // scores are stored as real
			if i.Severity != "" && i.Severity != vulndb.SeverityNone {
				c.Severity = i.Severity
			}
		}
		out = append(out, c)
	}
	appliance.SortCVEs(out)
	return out, nil
}

// applianceRunView reads what deciding on a request needs: support, the
// last check result, the helper's status and whether a request is pending.
// It reads no dpkg database and runs no queries.
func (s *Server) applianceRunView(now time.Time) applianceView {
	osr := s.readOSRelease()
	v := applianceView{osr: osr, History: []appliance.Status{}}
	v.UnsupportedReason = s.applianceSupport(osr)
	v.Supported = v.UnsupportedReason == ""
	v.OS = applianceOS{Name: osr.PrettyName, Release: osr.Release(), Kernel: kernelRelease()}
	var err error
	if v.State, err = appliance.ReadState(s.cfg.OSUpdateStatusDir); err != nil {
		s.log.Warn("appliance state", "err", err)
	}
	if v.State != nil {
		v.OS.Virtualization, v.OS.Container = v.State.Virtualization, v.State.Container
	}
	v.Status = s.applianceStatus(now)
	v.Running = v.Status.RunningAt(now)
	v.Pending = appliance.Pending(s.cfg.OSUpdateRequestDir())
	return v
}

func (s *Server) applianceView(ctx context.Context) (applianceView, error) {
	v := s.applianceRunView(s.now())
	var err error
	if v.History, err = appliance.ReadHistory(s.cfg.OSUpdateStatusDir); err != nil {
		s.log.Warn("appliance history", "err", err)
	}
	v.Settings = s.loadAppliance(ctx).Settings

	m, err := s.applianceMatches(ctx, v.OS.Release, v.State)
	if err != nil {
		return v, err
	}
	v.Packages, v.cves, v.CVESourceSyncedAt = m.packages, m.cves, m.syncedAt
	v.Summary = m.summary
	if v.State != nil {
		v.Summary.Upgradable = len(v.State.Upgradable)
		for _, u := range v.State.Upgradable {
			if u.Security {
				v.Summary.Security++
			}
		}
	}
	return v, nil
}

// applianceCacheTTL bounds how long CVE matches are reused when none of
// the cache keys changed (a vuln source that is still syncing writes rows
// before it records its sync time).
const applianceCacheTTL = 5 * time.Minute

// applianceMatch is the expensive part of the appliance view: the parsed
// dpkg database matched against the tracker data and the CVE table.
type applianceMatch struct {
	packages int
	cves     []appliance.CVE // shared: read only
	summary  applianceSummary
	syncedAt *time.Time // Debian tracker data
}

// fileStamp identifies a version of a file that is replaced or rewritten
// as a whole (dpkg writes its status file anew and renames it).
type fileStamp struct {
	size  int64
	mtime int64
}

func stampOf(path string) fileStamp {
	fi, err := os.Stat(path)
	if err != nil {
		return fileStamp{size: -1}
	}
	return fileStamp{size: fi.Size(), mtime: fi.ModTime().UnixNano()}
}

// applianceCacheKey is everything the matches depend on.
type applianceCacheKey struct {
	release    string
	dpkgPath   string
	dpkg       fileStamp // taken before the file is parsed
	candidates string    // upgrade candidates of state.json: they decide whether a fix is available
	synced     string    // sync times of all vuln sources (tracker, NVD, KEV, ...)
}

// applianceCache keeps the last matches. The mutex is held while matching,
// so the page's parallel requests and the 3 s polls during a run do the
// work at most once.
type applianceCache struct {
	mu  sync.Mutex
	key applianceCacheKey
	at  time.Time
	val *applianceMatch
}

// applianceMatches returns the CVE matches of the installed packages,
// computed again only when the dpkg database, the upgrade candidates, the
// release or a vuln source changed, or after applianceCacheTTL.
func (s *Server) applianceMatches(ctx context.Context, release string, state *appliance.State) (*applianceMatch, error) {
	// Without the sync times (database trouble) nothing is cached.
	synced, err := s.st.VulnSyncedAt(ctx)
	cacheable := err == nil
	if err != nil {
		s.log.Warn("appliance: vuln sources", "err", err)
	}
	var sk, ck strings.Builder
	for _, src := range slices.Sorted(maps.Keys(synced)) {
		sk.WriteString(src)
		if at := synced[src]; at != nil {
			sk.WriteString(strconv.FormatInt(at.UnixNano(), 10))
		}
		sk.WriteByte(';')
	}
	if state != nil {
		for _, u := range state.Upgradable {
			ck.WriteString(u.Package)
			ck.WriteByte(0)
			ck.WriteString(u.Candidate)
			ck.WriteByte('\n')
		}
	}
	key := applianceCacheKey{release: release, dpkgPath: s.cfg.DpkgStatusPath, dpkg: stampOf(s.cfg.DpkgStatusPath), candidates: ck.String(), synced: sk.String()}
	c := &s.applianceCache
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if cacheable && c.val != nil && c.key == key && now.Sub(c.at) < applianceCacheTTL {
		return c.val, nil
	}
	pkgs := s.installedPackages()
	cves, err := s.applianceCVEs(ctx, release, pkgs, state)
	if err != nil {
		return nil, err
	}
	m := &applianceMatch{packages: len(pkgs), cves: cves, syncedAt: synced[vulnSourceDebian]}
	m.summary.CVEs = len(cves)
	for _, cv := range cves {
		if cv.FixAvailable {
			m.summary.CVEsFixable++
		}
		if cv.KEV {
			m.summary.KEV++
		}
		switch cv.Severity {
		case vulndb.SeverityCritical:
			m.summary.Critical++
		case vulndb.SeverityHigh:
			m.summary.High++
		}
	}
	if cacheable {
		c.key, c.at, c.val = key, now, m
	}
	return m, nil
}

func (s *Server) writeApplianceView(w http.ResponseWriter, r *http.Request, code int) {
	v, err := s.applianceView(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, code, v)
}

func (s *Server) handleGetAppliance(w http.ResponseWriter, r *http.Request) {
	s.writeApplianceView(w, r, http.StatusOK)
}

func (s *Server) handleApplianceCVEs(w http.ResponseWriter, r *http.Request) {
	v, err := s.applianceView(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	fixable := r.URL.Query().Get("fixable") == "1"
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	items := []appliance.CVE{}
	for _, c := range v.cves {
		if fixable && !c.FixAvailable {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(c.CVE), q) && !strings.Contains(c.Package, q) && !strings.Contains(c.SourcePackage, q) {
			continue
		}
		items = append(items, c)
	}
	total := len(items)
	if len(items) > applianceMaxCVEs {
		items = items[:applianceMaxCVEs]
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *Server) handleApplianceLog(w http.ResponseWriter, r *http.Request) {
	path := appliance.LogPath(s.cfg.OSUpdateStatusDir, r.PathValue("id"))
	if path == "" {
		apiError(w, http.StatusBadRequest, "invalid_id")
		return
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	defer f.Close()
	if size := fi.Size(); size > applianceLogMax {
		if _, err := f.Seek(size-applianceLogMax, io.SeekStart); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, io.LimitReader(f, applianceLogMax))
}

// requestAppliance hands a check, upgrade or reboot to the helper.
func (s *Server) requestAppliance(w http.ResponseWriter, r *http.Request, action, mode string) {
	now := s.now()
	v := s.applianceRunView(now)
	if !v.Supported {
		apiError(w, http.StatusConflict, "not_supported")
		return
	}
	if action == appliance.ActionReboot && v.State != nil && v.State.Container {
		apiError(w, http.StatusConflict, "container")
		return
	}
	if v.Pending {
		apiError(w, http.StatusConflict, "appliance_busy")
		return
	}
	u, _ := currentUser(r)
	req := appliance.Request{ID: appliance.NewID(now), Action: action, Mode: mode, RequestedBy: u.Username, RequestedAt: now}
	err := appliance.RequestRun(s.cfg.OSUpdateRequestDir(), req, v.Status, now)
	if errors.Is(err, appliance.ErrBusy) {
		apiError(w, http.StatusConflict, "appliance_busy")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	details := map[string]any{"id": req.ID}
	if action == appliance.ActionUpgrade {
		details["mode"] = mode
	}
	s.audit(r, "appliance."+action, req.ID, true, details)
	s.writeApplianceView(w, r, http.StatusAccepted)
}

func (s *Server) handleApplianceCheck(w http.ResponseWriter, r *http.Request) {
	s.requestAppliance(w, r, appliance.ActionCheck, "")
}

func (s *Server) handleApplianceUpgrade(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !appliance.ValidMode(req.Mode) {
		apiError(w, http.StatusBadRequest, "invalid_mode")
		return
	}
	s.requestAppliance(w, r, appliance.ActionUpgrade, req.Mode)
}

func (s *Server) handleApplianceReboot(w http.ResponseWriter, r *http.Request) {
	s.requestAppliance(w, r, appliance.ActionReboot, "")
}

func (s *Server) handlePutApplianceSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AutoSecurity bool   `json:"autoSecurity"`
		AutoTime     string `json:"autoTime"`
		AutoReboot   bool   `json:"autoReboot"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !appliance.ValidTime(req.AutoTime) {
		apiError(w, http.StatusBadRequest, "invalid_time")
		return
	}
	s.applianceMu.Lock()
	a := s.loadAppliance(r.Context())
	a.AutoSecurity, a.AutoTime, a.AutoReboot = req.AutoSecurity, req.AutoTime, req.AutoReboot
	err := s.st.PutSetting(r.Context(), keyAppliance, a)
	s.applianceMu.Unlock()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "appliance.settings", "", true, map[string]any{"autoSecurity": req.AutoSecurity, "autoTime": req.AutoTime, "autoReboot": req.AutoReboot})
	s.writeApplianceView(w, r, http.StatusOK)
}

// applianceTick runs every minute: it reports finished runs and starts the
// daily automatic security run.
func (s *Server) applianceTick(ctx context.Context) {
	if s.applianceSupport(s.readOSRelease()) != "" {
		return
	}
	s.applianceMu.Lock()
	defer s.applianceMu.Unlock()
	now := s.now()
	status := s.applianceStatus(now)
	a := s.reportApplianceOutcome(ctx, now, status, s.loadAppliance(ctx))
	dir := s.cfg.OSUpdateRequestDir()
	if !dueAutoRun(now, a.Settings, a.LastAutoRun, status.RunningAt(now) || appliance.Pending(dir)) {
		return
	}
	req := appliance.Request{ID: appliance.NewID(now), Action: appliance.ActionUpgrade, Mode: appliance.ModeSecurity,
		RequestedBy: applianceSystemUser, RequestedAt: now}
	err := appliance.RequestRun(dir, req, status, now)
	if errors.Is(err, appliance.ErrBusy) {
		return // try again next minute, within the window
	}
	// Remember the attempt also after an error, so a broken request
	// directory does not cause a new attempt every minute.
	a.LastAutoRun = &now
	if err == nil {
		a.AutoRunID = req.ID
	}
	if perr := s.st.PutSetting(ctx, keyAppliance, a); perr != nil {
		s.log.Warn("appliance settings", "err", perr)
	}
	if err != nil {
		s.log.Warn("automatic appliance security update", "err", err)
	}
	_ = s.st.Audit(ctx, auditSystem("appliance.upgrade", req.ID, err == nil, map[string]any{"mode": appliance.ModeSecurity, "automatic": true}))
}

// reportApplianceOutcome audits a finished run once, mails the
// administrators when an upgrade failed and requests the automatic reboot
// after a successful automatic run. It returns the stored setting as it is
// afterwards.
func (s *Server) reportApplianceOutcome(ctx context.Context, now time.Time, st appliance.Status, a applianceStored) applianceStored {
	if st.ID == "" || st.State == "" || st.RunningAt(now) || a.LastReported == st.ID {
		return a
	}
	prev := a.LastReported
	a.LastReported = st.ID
	if err := s.st.PutSetting(ctx, keyAppliance, a); err != nil {
		a.LastReported = prev
		return a
	}
	ok := st.State == appliance.StateCompleted
	if st.Action != appliance.ActionCheck || !ok {
		_ = s.st.Audit(ctx, auditSystem("appliance.result", st.ID, ok, map[string]any{
			"action": st.Action, "mode": st.Mode, "state": st.State, "message": st.Message, "upgraded": st.Upgraded}))
	}
	if !ok && st.Action == appliance.ActionUpgrade {
		s.notifyAdmins(ctx, "appliance_failed", map[string]string{"detail": st.Message})
	}
	if ok && st.Action == appliance.ActionUpgrade && st.ID == a.AutoRunID && a.AutoReboot {
		s.applianceAutoReboot(ctx, st)
	}
	return a
}

func (s *Server) applianceAutoReboot(ctx context.Context, done appliance.Status) {
	state, err := appliance.ReadState(s.cfg.OSUpdateStatusDir)
	if err != nil || state == nil || !state.RebootRequired || state.Container {
		return
	}
	now := s.now()
	req := appliance.Request{ID: appliance.NewID(now), Action: appliance.ActionReboot, RequestedBy: applianceSystemUser, RequestedAt: now}
	err = appliance.RequestRun(s.cfg.OSUpdateRequestDir(), req, done, now)
	_ = s.st.Audit(ctx, auditSystem("appliance.reboot", req.ID, err == nil, map[string]any{"automatic": true, "after": done.ID}))
}
