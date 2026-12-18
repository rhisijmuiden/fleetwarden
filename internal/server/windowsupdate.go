package server

// Windows Update takeover (part 1): server-wide settings for how far
// FleetWarden takes over Windows Update, the emergency stop for every
// update install, and the per-device update status for the Devices tab.

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	keyWindowsUpdate = "windows-update"
	keyPatchPause    = "patch-pause"
	// Windows itself pauses updates for at most 35 days.
	maxPauseDays = 35
)

// errUpdatesPaused: the emergency stop is on, no update jobs start.
var errUpdatesPaused = errors.New("updates_paused")

// wuSettings apply to Windows devices in a group with a patch policy.
type wuSettings struct {
	// MicrosoftUpdate also installs updates for other Microsoft products.
	MicrosoftUpdate bool `json:"microsoftUpdate"`
	// HideCheckForUpdates takes Windows Update in Settings away from users.
	HideCheckForUpdates bool `json:"hideCheckForUpdates"`
	// PinProduct and PinVersion keep Windows on a feature version.
	PinProduct string `json:"pinProduct"`
	PinVersion string `json:"pinVersion"`
	// Conflicts is "report" (show WSUS/Intune/deferral policies) or
	// "override" (point Windows back at Microsoft and remove deferrals).
	Conflicts string `json:"conflicts"`

	// Source is where devices get the update files: "microsoft" (each
	// device downloads them) or "cache" (the FleetWarden server caches them).
	Source string `json:"source"`
	// CacheOnly: an update that is not (fully) in the cache waits instead of
	// being downloaded from Microsoft.
	CacheOnly bool `json:"cacheOnly"`
	// CacheAheadHours: files of updates that become approved within this
	// many hours are fetched already, so they are ready when the window opens.
	CacheAheadHours    int `json:"cacheAheadHours"`
	CacheMaxGB         int `json:"cacheMaxGb"`
	CacheCleanupDays   int `json:"cacheCleanupDays"`
	CacheBandwidthKbps int `json:"cacheBandwidthKbps"` // 0: no limit

	// OfflineScan: "off", "fallback" (scan with Microsoft's offline catalog
	// when Microsoft can't be reached) or "always".
	OfflineScan string `json:"offlineScan"`
	// OfflineGroups always scan offline (devices without internet).
	OfflineGroups []int64 `json:"offlineGroups"`
}

func (w wuSettings) withDefaults() wuSettings {
	if w.Conflicts != "override" {
		w.Conflicts = "report"
	}
	if w.Source != wuSourceCache {
		w.Source = wuSourceMicrosoft
	}
	if w.CacheAheadHours == 0 {
		w.CacheAheadHours = 24
	}
	if w.CacheMaxGB == 0 {
		w.CacheMaxGB = 200
	}
	if w.CacheCleanupDays == 0 {
		w.CacheCleanupDays = 30
	}
	if w.OfflineScan != agentproto.OfflineScanFallback && w.OfflineScan != agentproto.OfflineScanAlways {
		w.OfflineScan = offlineScanOff
	}
	if w.OfflineGroups == nil {
		w.OfflineGroups = []int64{}
	}
	if w.PinVersion == "" {
		w.PinProduct = ""
	} else if w.PinProduct == "" {
		w.PinProduct = "Windows 11"
	}
	return w
}

func (w wuSettings) apply(cfg *agentproto.PatchConfig, groupIDs []int64, cab *agentproto.ScanCab) {
	cfg.MicrosoftUpdate = w.MicrosoftUpdate
	cfg.HideCheckForUpdates = w.HideCheckForUpdates
	cfg.PinProduct, cfg.PinVersion = w.PinProduct, w.PinVersion
	cfg.OverrideConflicts = w.Conflicts == "override"
	cfg.CacheUpdates = w.cacheOn()
	if mode := w.offlineMode(groupIDs); mode != "" && cab != nil {
		cfg.OfflineScan, cfg.ScanCab = mode, cab
	}
}

var featureVersionRE = regexp.MustCompile(`^[0-9]{2}H[12]$`)

func validWUSettings(w wuSettings) string {
	if w.PinVersion != "" && !featureVersionRE.MatchString(w.PinVersion) {
		return "pin_version"
	}
	if w.PinProduct != "" && w.PinProduct != "Windows 11" && w.PinProduct != "Windows 10" {
		return "pin_product"
	}
	if w.Conflicts != "" && w.Conflicts != "report" && w.Conflicts != "override" {
		return "conflicts"
	}
	if w.Source != "" && w.Source != wuSourceMicrosoft && w.Source != wuSourceCache {
		return "source"
	}
	if w.CacheAheadHours < 0 || w.CacheAheadHours > 72 {
		return "cache_ahead"
	}
	if w.CacheMaxGB < 0 || w.CacheMaxGB > 100000 || (w.CacheMaxGB > 0 && w.CacheMaxGB < 10) {
		return "cache_size"
	}
	if w.CacheCleanupDays < 0 || w.CacheCleanupDays > 365 {
		return "cache_cleanup"
	}
	if w.CacheBandwidthKbps < 0 || w.CacheBandwidthKbps > 10_000_000 {
		return "cache_bandwidth"
	}
	if w.OfflineScan != "" && w.OfflineScan != offlineScanOff && w.OfflineScan != agentproto.OfflineScanFallback && w.OfflineScan != agentproto.OfflineScanAlways {
		return "offline_scan"
	}
	if len(w.OfflineGroups) > maxOfflineScanGroup {
		return "offline_scan"
	}
	// Devices that always scan offline can't download from Microsoft either.
	if (w.OfflineScan == agentproto.OfflineScanAlways || len(w.OfflineGroups) > 0) && w.Source != wuSourceCache {
		return "offline_needs_cache"
	}
	return ""
}

func (s *Server) loadWUSettings(ctx context.Context) wuSettings {
	var w wuSettings
	if s.st != nil {
		_ = s.st.GetSetting(ctx, keyWindowsUpdate, &w)
	}
	return w.withDefaults()
}

// patchPause is the emergency stop: no update installs anywhere until Until.
type patchPause struct {
	Until  *time.Time `json:"until"`
	At     *time.Time `json:"at"`
	By     string     `json:"by"`
	Reason string     `json:"reason"`
}

func (p patchPause) active(now time.Time) bool { return p.Until != nil && now.Before(*p.Until) }

func (s *Server) loadPatchPause(ctx context.Context) patchPause {
	var p patchPause
	if s.st != nil {
		_ = s.st.GetSetting(ctx, keyPatchPause, &p)
	}
	return p
}

// validConflicts keeps the conflict codes the server knows.
func validConflicts(in []string) []string {
	known := []string{agentproto.ConflictWSUS, agentproto.ConflictIntune, agentproto.ConflictDeferral, agentproto.ConflictNoAuto}
	out := []string{}
	for _, c := range in {
		if slices.Contains(known, c) && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

func (s *Server) windowsUpdateRoutes(mux *http.ServeMux) {
	view := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermDevicesView, 0, h) }
	manage := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermPatchesManage, 0, h) }
	mux.Handle("GET /api/v1/patches/windows/settings", view(s.handleGetWUSettings))
	mux.Handle("PUT /api/v1/patches/windows/settings", manage(s.handlePutWUSettings))
	mux.Handle("GET /api/v1/patches/pause", view(s.handleGetPatchPause))
	mux.Handle("PUT /api/v1/patches/pause", manage(s.handlePutPatchPause))
	mux.Handle("DELETE /api/v1/patches/pause", manage(s.handleDeletePatchPause))
	mux.Handle("GET /api/v1/patches/devices", view(s.handleListPatchDevices))
	s.wuCacheRoutes(mux)
}

func (s *Server) handleGetWUSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.loadWUSettings(r.Context()))
}

func (s *Server) handlePutWUSettings(w http.ResponseWriter, r *http.Request) {
	var req wuSettings
	if !decode(w, r, &req) {
		return
	}
	req.PinVersion = strings.ToUpper(strings.TrimSpace(req.PinVersion))
	slices.Sort(req.OfflineGroups)
	req.OfflineGroups = slices.Compact(req.OfflineGroups)
	for _, id := range req.OfflineGroups {
		if _, err := s.st.GroupByID(r.Context(), id); err != nil {
			apiError(w, http.StatusBadRequest, "invalid_offline_scan")
			return
		}
	}
	if f := validWUSettings(req); f != "" {
		apiError(w, http.StatusBadRequest, "invalid_"+f)
		return
	}
	req = req.withDefaults()
	if err := s.st.PutSetting(r.Context(), keyWindowsUpdate, req); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "settings.windows-update", "", true, map[string]any{"microsoftUpdate": req.MicrosoftUpdate,
		"hideCheckForUpdates": req.HideCheckForUpdates, "pin": strings.TrimSpace(req.PinProduct + " " + req.PinVersion), "conflicts": req.Conflicts,
		"source": req.Source, "cacheOnly": req.CacheOnly, "offlineScan": req.OfflineScan, "offlineGroups": req.OfflineGroups})
	s.pushAllPatchConfigs(context.WithoutCancel(r.Context()))
	writeJSON(w, http.StatusOK, req)
}

type pauseView struct {
	patchPause
	Active bool `json:"active"`
}

func (s *Server) handleGetPatchPause(w http.ResponseWriter, r *http.Request) {
	p := s.loadPatchPause(r.Context())
	writeJSON(w, http.StatusOK, pauseView{p, p.active(s.now())})
}

type pauseReq struct {
	Days   int    `json:"days"`
	Reason string `json:"reason"`
}

func (s *Server) handlePutPatchPause(w http.ResponseWriter, r *http.Request) {
	var req pauseReq
	if !decode(w, r, &req) {
		return
	}
	if req.Days == 0 {
		req.Days = 7
	}
	if req.Days < 1 || req.Days > maxPauseDays {
		apiError(w, http.StatusBadRequest, "invalid_days")
		return
	}
	u, _ := currentUser(r)
	now := s.now().UTC()
	until := now.Add(time.Duration(req.Days) * 24 * time.Hour)
	p := patchPause{Until: &until, At: &now, By: u.Username, Reason: cleanText(req.Reason, 300)}
	if err := s.st.PutSetting(r.Context(), keyPatchPause, p); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "patch.pause", "", true, map[string]any{"days": req.Days, "reason": p.Reason})
	s.pushAllPatchConfigs(context.WithoutCancel(r.Context()))
	writeJSON(w, http.StatusOK, pauseView{p, true})
}

func (s *Server) handleDeletePatchPause(w http.ResponseWriter, r *http.Request) {
	if err := s.st.PutSetting(r.Context(), keyPatchPause, patchPause{}); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "patch.resume", "", true, nil)
	s.pushAllPatchConfigs(context.WithoutCancel(r.Context()))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListPatchDevices(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	group, ok := patchGroupFilter(w, r)
	if !ok {
		return
	}
	var plats []string
	if p := q.Get("platform"); validPlatform(p) {
		plats = []string{p}
	}
	// A platform whose patch module is off is left out.
	if len(plats) == 0 {
		for _, p := range []string{"windows", "linux"} {
			if s.patchModuleOn(p) {
				plats = append(plats, p)
			}
		}
	} else if !s.patchModuleOn(plats[0]) {
		writeJSON(w, http.StatusOK, []store.PatchDeviceRow{})
		return
	}
	list, err := s.st.ListPatchDevices(r.Context(), store.PatchDeviceQuery{Scope: s.scope(r), Platforms: plats,
		Search: cleanText(q.Get("search"), 100), GroupID: group})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i := range list {
		list[i].Online = s.hub.online(list[i].ID)
	}
	writeJSON(w, http.StatusOK, list)
}
