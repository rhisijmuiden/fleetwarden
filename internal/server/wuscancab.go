package server

// Offline scanning with Microsoft's scan catalog (wsusscn2.cab): the server
// keeps the newest catalog in the update cache (also on distribution
// servers), and agents that can't reach Microsoft scan with it. Windows
// Update checks Microsoft's signature on the file before it scans.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/version"
)

const (
	keyWUScanCab = "wu-scan-cab"
	// wuScanCabCheck: Microsoft publishes a new catalog a few times a month.
	wuScanCabCheck      = 12 * time.Hour
	wuScanCabRetry      = time.Hour
	wuScanCabMaxSize    = 4 << 30
	wuScanCabTime       = 3 * time.Hour
	maxOfflineScanGroup = 100
)

// wuScanCabURL is Microsoft's download address; tests replace it.
var wuScanCabURL = "https://catalog.s.download.windowsupdate.com/microsoftupdate/v6/wsusscan/wsusscn2.cab"

// Offline scan modes in the settings.
const (
	offlineScanOff = "off"
)

// scanCab is the state of the catalog in the cache.
type scanCab struct {
	SHA256       string     `json:"sha256"`
	Size         int64      `json:"size"`
	LastModified string     `json:"lastModified"` // Microsoft's header, for If-Modified-Since
	ETag         string     `json:"etag"`
	Date         *time.Time `json:"date"` // the catalog's Last-Modified
	DownloadedAt *time.Time `json:"downloadedAt"`
	CheckedAt    *time.Time `json:"checkedAt"`
	Error        string     `json:"error"`
	// Previous is the catalog before this one, kept until the next new one
	// so agents that are still fetching it can finish.
	Previous string `json:"previous"`
}

func (s *Server) loadScanCab(ctx context.Context) scanCab {
	var c scanCab
	if s.st != nil {
		_ = s.st.GetSetting(ctx, keyWUScanCab, &c)
	}
	return c
}

// offlineScanOn reports whether any device may scan offline.
func (w wuSettings) offlineScanOn() bool {
	return w.OfflineScan == agentproto.OfflineScanFallback || w.OfflineScan == agentproto.OfflineScanAlways || len(w.OfflineGroups) > 0
}

// offlineMode is the offline scan mode for a device in these groups (static
// group plus dynamic groups).
func (w wuSettings) offlineMode(groupIDs []int64) string {
	if groupsOverlap(w.OfflineGroups, groupIDs) {
		return agentproto.OfflineScanAlways
	}
	if w.OfflineScan == agentproto.OfflineScanFallback || w.OfflineScan == agentproto.OfflineScanAlways {
		return w.OfflineScan
	}
	return ""
}

// agentCab is the catalog as agents get it, or nil while there is none.
func (c scanCab) agentCab() *agentproto.ScanCab {
	if !sha256Hex.MatchString(c.SHA256) || c.Size <= 0 {
		return nil
	}
	out := &agentproto.ScanCab{SHA256: c.SHA256, Size: c.Size}
	if c.Date != nil {
		out.Date = c.Date.UTC()
	}
	return out
}

// hashes are the catalog files the server serves.
func (c scanCab) hashes() []string {
	var out []string
	for _, h := range []string{c.SHA256, c.Previous} {
		if sha256Hex.MatchString(h) && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// wuScanCabTick fetches a new catalog when offline scanning is on, and
// removes the files when it is off. It runs every minute.
func (s *Server) wuScanCabTick(ctx context.Context) {
	set := s.loadWUSettings(ctx)
	cab := s.loadScanCab(ctx)
	if !set.offlineScanOn() {
		if len(cab.hashes()) > 0 {
			s.dropScanCab(ctx, cab)
		}
		return
	}
	now := s.now()
	every := wuScanCabCheck
	if cab.Error != "" {
		every = wuScanCabRetry
	}
	s.wuc.mu.Lock()
	force := s.wuc.cabCheckNow
	due := !s.wuc.cabRunning && (force || cab.CheckedAt == nil || now.Sub(*cab.CheckedAt) >= every)
	if due {
		s.wuc.cabRunning, s.wuc.cabCheckNow = true, false
	}
	s.wuc.mu.Unlock()
	if !due || s.bgCtx == nil {
		if due {
			s.wuc.mu.Lock()
			s.wuc.cabRunning = false
			s.wuc.mu.Unlock()
		}
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer func() {
			s.wuc.mu.Lock()
			s.wuc.cabRunning = false
			s.wuc.mu.Unlock()
		}()
		s.refreshScanCab(s.bgCtx)
	}()
}

// refreshScanCab downloads the catalog when Microsoft has a newer one.
func (s *Server) refreshScanCab(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, wuScanCabTime)
	defer cancel()
	cab := s.loadScanCab(ctx)
	now := s.now()
	next, changed, err := s.fetchScanCab(ctx, cab, s.loadWUSettings(ctx))
	if ctx.Err() != nil && s.bgCtx.Err() != nil {
		return // the server stops; try again after the restart
	}
	next.CheckedAt = &now
	if err != nil {
		next = cab
		next.CheckedAt, next.Error = &now, cleanText(err.Error(), 500)
		s.log.Warn("offline scan catalog", "err", err)
	} else {
		next.Error = ""
	}
	if err := s.st.PutSetting(context.WithoutCancel(ctx), keyWUScanCab, next); err != nil {
		s.log.Warn("offline scan catalog", "err", err)
		return
	}
	if !changed {
		return
	}
	// The catalog before the previous one is not served any more.
	if cab.Previous != "" && cab.Previous != next.SHA256 && cab.Previous != next.Previous {
		_ = os.Remove(filepath.Join(s.wuCacheDir(), cab.Previous))
	}
	s.log.Info("offline scan catalog: stored", "sha256", next.SHA256, "bytes", next.Size)
	s.invalidateDistManifest()
	s.pushAllPatchConfigs(context.WithoutCancel(ctx))
}

// fetchScanCab asks Microsoft for the catalog (conditionally, when one is
// held) and stores a new one in the cache.
func (s *Server) fetchScanCab(ctx context.Context, cab scanCab, set wuSettings) (scanCab, bool, error) {
	u, err := url.Parse(wuScanCabURL)
	if err != nil || !s.driverAllowHost(agentproto.DriverSourceWindowsUpdate, u.Hostname()) {
		return cab, false, errors.New("not a Windows Update download address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return cab, false, err
	}
	req.Header.Set("User-Agent", "FleetWarden/"+version.Version)
	held := cab.SHA256 != ""
	if held {
		if _, err := os.Stat(filepath.Join(s.wuCacheDir(), cab.SHA256)); err != nil {
			held = false // the file is gone: fetch it again
		}
	}
	if held {
		if cab.ETag != "" {
			req.Header.Set("If-None-Match", cab.ETag)
		}
		if cab.LastModified != "" {
			req.Header.Set("If-Modified-Since", cab.LastModified)
		}
	}
	res, err := s.driverClient().Do(req)
	if err != nil {
		return cab, false, err
	}
	defer res.Body.Close()
	if !s.driverAllowHost(agentproto.DriverSourceWindowsUpdate, res.Request.URL.Hostname()) {
		return cab, false, errors.New("redirected to an unknown host " + res.Request.URL.Hostname())
	}
	if res.StatusCode == http.StatusNotModified && held {
		return cab, false, nil
	}
	if res.StatusCode != http.StatusOK {
		return cab, false, fmt.Errorf("%s answered %s", req.URL.Host, res.Status)
	}
	if res.ContentLength > wuScanCabMaxSize {
		return cab, false, errors.New("the file is too large")
	}
	dir := s.wuCacheDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return cab, false, err
	}
	if free, ok := freeBytes(dir); ok && free < uint64(max(res.ContentLength, 0))+wuFreeSpace {
		return cab, false, errors.New("not enough free disk space for the offline scan catalog")
	}
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return cab, false, err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	var body io.Reader = io.LimitReader(res.Body, wuScanCabMaxSize+1)
	if set.CacheBandwidthKbps > 0 {
		body = &rateReader{ctx: ctx, r: body, bytesPerSec: int64(set.CacheBandwidthKbps) * 1000 / 8, start: time.Now()}
	}
	n, err := io.Copy(io.MultiWriter(tmp, h), body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return cab, false, err
	case n > wuScanCabMaxSize:
		return cab, false, errors.New("the file is too large")
	case n < 1024:
		return cab, false, errors.New("the file is too small to be a scan catalog")
	case res.ContentLength > 0 && n != res.ContentLength:
		return cab, false, fmt.Errorf("got %d of %d bytes", n, res.ContentLength)
	}
	if err := checkCabHeader(tmp.Name()); err != nil {
		return cab, false, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if err := os.Rename(tmp.Name(), filepath.Join(dir, sum)); err != nil {
		return cab, false, err
	}
	now := s.now()
	next := scanCab{SHA256: sum, Size: n, LastModified: res.Header.Get("Last-Modified"), ETag: res.Header.Get("ETag"), DownloadedAt: &now}
	if t, err := http.ParseTime(next.LastModified); err == nil {
		next.Date = &t
	}
	if cab.SHA256 != sum {
		next.Previous = cab.SHA256
	} else {
		next.Previous = cab.Previous
	}
	return next, cab.SHA256 != sum || !held, nil
}

// checkCabHeader checks the cabinet signature ("MSCF"); Windows Update
// checks Microsoft's code signature itself.
func checkCabHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var b [4]byte
	if _, err := io.ReadFull(f, b[:]); err != nil || string(b[:]) != "MSCF" {
		return errors.New("the download is not a cabinet file")
	}
	return nil
}

// dropScanCab removes the catalog when offline scanning is off.
func (s *Server) dropScanCab(ctx context.Context, cab scanCab) {
	for _, h := range cab.hashes() {
		_ = os.Remove(filepath.Join(s.wuCacheDir(), h))
	}
	if err := s.st.PutSetting(ctx, keyWUScanCab, scanCab{}); err != nil {
		return
	}
	s.invalidateDistManifest()
}

// isScanCab reports whether sum is a catalog the server serves.
func (s *Server) isScanCab(ctx context.Context, sum string) bool {
	return slices.Contains(s.loadScanCab(ctx).hashes(), strings.ToLower(sum))
}

// scanCabView is the catalog state on the Server cache tab.
type scanCabView struct {
	On           bool       `json:"on"`
	Size         int64      `json:"size"`
	Date         *time.Time `json:"date"`
	DownloadedAt *time.Time `json:"downloadedAt"`
	CheckedAt    *time.Time `json:"checkedAt"`
	Error        string     `json:"error"`
	Checking     bool       `json:"checking"`
}

func (s *Server) scanCabView(ctx context.Context, set wuSettings) scanCabView {
	c := s.loadScanCab(ctx)
	s.wuc.mu.Lock()
	checking := s.wuc.cabRunning || s.wuc.cabCheckNow
	s.wuc.mu.Unlock()
	v := scanCabView{On: set.offlineScanOn(), Date: c.Date, DownloadedAt: c.DownloadedAt, CheckedAt: c.CheckedAt, Error: c.Error, Checking: checking && set.offlineScanOn()}
	if c.SHA256 != "" {
		v.Size = c.Size
	}
	return v
}

func (s *Server) handleScanCabCheck(w http.ResponseWriter, r *http.Request) {
	if !s.loadWUSettings(r.Context()).offlineScanOn() {
		apiError(w, http.StatusConflict, "offline_scan_off")
		return
	}
	s.wuc.mu.Lock()
	s.wuc.cabCheckNow = true
	s.wuc.mu.Unlock()
	s.audit(r, "patch.cache.scan_cab_check", "", true, nil)
	s.wuScanCabTick(context.WithoutCancel(r.Context()))
	writeJSON(w, http.StatusAccepted, map[string]bool{"checking": true})
}
