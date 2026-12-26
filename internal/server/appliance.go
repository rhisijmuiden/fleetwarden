package server

// Admin > Appliance: updates and known CVEs of the Debian system the server
// itself runs on. The privileged work happens in fleetwarden-os-update
// (root), started by a systemd path unit when the server writes a request
// file. See docs/appliance-contract.md.

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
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
	rejected, err := s.st.RejectedCVEs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, c := range list {
		if rejected[c.CVE] {
			continue
		}
		if i, ok := info[c.CVE]; ok {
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

func (s *Server) applianceView(ctx context.Context) (applianceView, error) {
	now := s.now()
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
	if v.History, err = appliance.ReadHistory(s.cfg.OSUpdateStatusDir); err != nil {
		s.log.Warn("appliance history", "err", err)
	}
	v.Settings = s.loadAppliance(ctx).Settings

	pkgs := s.installedPackages()
	v.Packages = len(pkgs)
	if v.cves, err = s.applianceCVEs(ctx, v.OS.Release, pkgs, v.State); err != nil {
		return v, err
	}
	if src, err := s.st.VulnSources(ctx); err == nil {
		if d, ok := src[vulnSourceDebian]; ok {
			v.CVESourceSyncedAt = d.SyncedAt
		}
	}
	if v.State != nil {
		v.Summary.Upgradable = len(v.State.Upgradable)
		for _, u := range v.State.Upgradable {
			if u.Security {
				v.Summary.Security++
			}
		}
	}
	v.Summary.CVEs = len(v.cves)
	for _, c := range v.cves {
		if c.FixAvailable {
			v.Summary.CVEsFixable++
		}
		if c.KEV {
			v.Summary.KEV++
		}
		switch c.Severity {
		case vulndb.SeverityCritical:
			v.Summary.Critical++
		case vulndb.SeverityHigh:
			v.Summary.High++
		}
	}
	return v, nil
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
	v, err := s.applianceView(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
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
	now := s.now()
	req := appliance.Request{ID: appliance.NewID(now), Action: action, Mode: mode, RequestedBy: u.Username, RequestedAt: now}
	err = appliance.RequestRun(s.cfg.OSUpdateRequestDir(), req, v.Status, now)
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
	a := s.loadAppliance(r.Context())
	a.AutoSecurity, a.AutoTime, a.AutoReboot = req.AutoSecurity, req.AutoTime, req.AutoReboot
	if err := s.st.PutSetting(r.Context(), keyAppliance, a); err != nil {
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
	s.reportApplianceOutcome(ctx)
	now := s.now()
	status := s.applianceStatus(now)
	dir := s.cfg.OSUpdateRequestDir()
	a := s.loadAppliance(ctx)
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
// after a successful automatic run.
func (s *Server) reportApplianceOutcome(ctx context.Context) {
	now := s.now()
	st := s.applianceStatus(now)
	if st.ID == "" || st.State == "" || st.RunningAt(now) {
		return
	}
	a := s.loadAppliance(ctx)
	if a.LastReported == st.ID {
		return
	}
	a.LastReported = st.ID
	if err := s.st.PutSetting(ctx, keyAppliance, a); err != nil {
		return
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
