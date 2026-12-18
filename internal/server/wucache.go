package server

// Windows Update server cache (part 2 of the takeover): agents report the
// download files of the updates they miss, the server fetches each file once
// from Microsoft, checks it and keeps it, distribution servers copy it, and
// patch jobs tell the agent to take the files from FleetWarden and hand them
// to Windows Update (CopyToCache) instead of downloading them again.

import (
	"context"
	"crypto/sha1" //nolint:gosec // Microsoft names files by their SHA-1
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/distproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
	"github.com/rhisijmuiden/fleetwarden/internal/version"
)

const (
	wuSourceMicrosoft = "microsoft"
	wuSourceCache     = "cache"
	// wuMaxFileSize caps one file (feature updates are several GB).
	wuMaxFileSize     = 12 << 30
	wuDownloadTime    = 3 * time.Hour
	wuDownloadTries   = 3
	wuRetryAfter      = 6 * time.Hour
	wuFreeSpace       = 2 << 30 // keep this much disk free
	wuForgetAfter     = 90 * 24 * time.Hour
	wuCleanupInterval = time.Hour
	maxWUFilesPerScan = 4000
)

// errWaitingForCache: with "cache only" the approved updates are not in
// the cache yet, so the job waits.
var errWaitingForCache = errors.New("waiting_for_cache")

type wuCacheState struct {
	mu          sync.Mutex
	running     bool
	lastCleanup time.Time
	// The offline scan catalog: a refresh is running, or was asked for.
	cabRunning, cabCheckNow bool
}

func (s *Server) wuCacheDir() string { return filepath.Join(s.cfg.DataDir, "wucache") }

// cacheOn reports whether patch jobs and scans use the server cache.
func (w wuSettings) cacheOn() bool { return w.Source == wuSourceCache }

// ---- scans ----

// wuFileSHA1RE finds the SHA-1 Microsoft puts in most file names
// (windows11.0-kb5060842-x64_0b1a....msu).
var wuFileSHA1RE = regexp.MustCompile(`_([0-9a-f]{40})\.[a-z0-9]+$`)

// cleanWUFile checks a reported download address: only Microsoft's update
// hosts, never userinfo, and a plain file name.
func (s *Server) cleanWUFile(raw string) (link, name, sha string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || len(raw) > 1000 {
		return "", "", "", false
	}
	if !s.driverAllowHost(agentproto.DriverSourceWindowsUpdate, u.Hostname()) {
		return "", "", "", false
	}
	name = path.Base(u.Path)
	if !wuFileNameRE.MatchString(name) {
		return "", "", "", false
	}
	if m := wuFileSHA1RE.FindStringSubmatch(strings.ToLower(name)); m != nil {
		sha = m[1]
	}
	return u.String(), name, sha, true
}

var wuFileNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._()+~-]{0,150}$`)

// saveWUFiles records the download files of a Windows scan.
func (s *Server) saveWUFiles(ctx context.Context, ups []agentproto.PatchUpdate) error {
	var out []store.WUUpdateFile
	for _, u := range ups {
		id := strings.ToLower(cleanText(u.ID, 128))
		if id == "" || u.Category == agentproto.CategoryDriver {
			continue
		}
		for _, f := range u.Files {
			if len(out) >= maxWUFilesPerScan {
				break
			}
			link, name, sha, ok := s.cleanWUFile(f.URL)
			if !ok {
				continue
			}
			leaf := strings.ToLower(cleanText(f.Leaf, 128))
			out = append(out, store.WUUpdateFile{UpdateID: id, Leaf: leaf, URL: link, Name: name, SHA1: sha})
		}
	}
	return s.st.SaveWUUpdateFiles(ctx, out)
}

// ---- which files are needed ----

// wuCacheTick queues the files of approved updates, starts the downloader
// and cleans up; it runs every minute while the cache is on.
func (s *Server) wuCacheTick(ctx context.Context) {
	set := s.loadWUSettings(ctx)
	if !set.cacheOn() {
		return
	}
	now := s.now()
	ids, err := s.wuNeededUpdates(ctx, now.Add(time.Duration(set.CacheAheadHours)*time.Hour))
	if err != nil {
		s.log.Warn("update cache", "err", err)
		return
	}
	if _, err := s.st.MarkWUNeeded(ctx, ids, wuRetryAfter); err != nil {
		s.log.Warn("update cache", "err", err)
		return
	}
	s.wuDownloader()
	s.wuc.mu.Lock()
	due := now.Sub(s.wuc.lastCleanup) >= wuCleanupInterval
	if due {
		s.wuc.lastCleanup = now
	}
	s.wuc.mu.Unlock()
	if due {
		s.wuCleanup(ctx, set)
	}
}

// wuNeededUpdates returns the Windows updates that are approved for at
// least one device with a patch policy by the time given (so they are in
// the cache before the window opens).
func (s *Server) wuNeededUpdates(ctx context.Context, by time.Time) ([]string, error) {
	policies, err := s.loadPolicies(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.st.WUNeedCandidates(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	gate := s.loadPilotGate(ctx)
	for _, r := range rows {
		pol, ok := policies[r.PolicyID]
		if !ok || !pol.Enabled || seen[r.Row.UpdateID] {
			continue
		}
		approved, from := approval(pol, r.Row, by)
		if gate.gates(pol, r.Row) {
			// The test devices install it right away.
			approved = true
		}
		if approved || (from != nil && !from.After(by)) {
			seen[r.Row.UpdateID] = true
			out = append(out, r.Row.UpdateID)
		}
	}
	return out, nil
}

// ---- downloads ----

// wuDownloader fetches queued files one at a time in the background.
func (s *Server) wuDownloader() {
	s.wuc.mu.Lock()
	if s.wuc.running || s.bgCtx == nil {
		s.wuc.mu.Unlock()
		return
	}
	s.wuc.running = true
	s.wuc.mu.Unlock()
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer func() {
			s.wuc.mu.Lock()
			s.wuc.running = false
			s.wuc.mu.Unlock()
		}()
		for s.bgCtx.Err() == nil {
			f, err := s.st.NextWUDownload(s.bgCtx)
			if errors.Is(err, store.ErrNotFound) {
				return
			}
			if err != nil {
				s.log.Warn("update cache", "err", err)
				return
			}
			s.downloadWUFile(s.bgCtx, f)
		}
	}()
}

func (s *Server) downloadWUFile(ctx context.Context, f store.WUFile) {
	ctx, cancel := context.WithTimeout(ctx, wuDownloadTime)
	defer cancel()
	set := s.loadWUSettings(ctx)
	sum, n, err := s.fetchWUFile(ctx, f, set)
	if ctx.Err() != nil && s.bgCtx.Err() != nil {
		_ = s.st.FinishWUDownload(context.Background(), f.URL, store.WUFileQueued, "", 0, "")
		return
	}
	if err != nil {
		state := store.WUFileQueued
		if f.Attempts >= wuDownloadTries {
			state = store.WUFileFailed
		}
		s.log.Warn("update cache: download failed", "file", f.Name, "attempt", f.Attempts, "err", err)
		_ = s.st.FinishWUDownload(context.Background(), f.URL, state, "", 0, cleanText(err.Error(), 1000))
		return
	}
	if err := s.st.FinishWUDownload(context.Background(), f.URL, store.WUFileReady, sum, n, ""); err != nil {
		s.log.Warn("update cache", "err", err)
		return
	}
	s.invalidateDistManifest()
	s.log.Info("update cache: stored", "file", f.Name, "bytes", n)
}

// fetchWUFile downloads one file into the cache and returns its SHA-256.
func (s *Server) fetchWUFile(ctx context.Context, f store.WUFile, set wuSettings) (string, int64, error) {
	link, _, _, ok := s.cleanWUFile(f.URL)
	if !ok {
		return "", 0, errors.New("not a Windows Update download address")
	}
	u, _ := url.Parse(link)
	// Windows Update still hands out http addresses; the hosts answer on https.
	if u.Scheme == "http" && s.drivers.allowHost == nil {
		u.Scheme = "https"
	}
	dir := s.wuCacheDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", 0, err
	}
	if free, ok := freeBytes(dir); ok && free < uint64(max(f.Size, 0))+wuFreeSpace {
		return "", 0, errors.New("not enough free disk space for the update cache")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "FleetWarden/"+version.Version)
	res, err := s.driverClient().Do(req)
	if err != nil {
		return "", 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("%s answered %s", req.URL.Host, res.Status)
	}
	if !s.driverAllowHost(agentproto.DriverSourceWindowsUpdate, res.Request.URL.Hostname()) {
		return "", 0, errors.New("redirected to an unknown host " + res.Request.URL.Hostname())
	}
	if res.ContentLength > wuMaxFileSize {
		return "", 0, errors.New("the file is too large")
	}
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(tmp.Name())
	h256, h1 := sha256.New(), sha1.New() //nolint:gosec
	var body io.Reader = io.LimitReader(res.Body, wuMaxFileSize+1)
	if set.CacheBandwidthKbps > 0 {
		body = &rateReader{ctx: ctx, r: body, bytesPerSec: int64(set.CacheBandwidthKbps) * 1000 / 8, start: time.Now()}
	}
	n, err := io.Copy(io.MultiWriter(tmp, h256, h1), body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return "", 0, err
	case n > wuMaxFileSize:
		return "", 0, errors.New("the file is too large")
	case res.ContentLength > 0 && n != res.ContentLength:
		return "", 0, fmt.Errorf("got %d of %d bytes", n, res.ContentLength)
	case f.SHA1 != "" && hex.EncodeToString(h1.Sum(nil)) != f.SHA1:
		return "", 0, errors.New("SHA-1 does not match the file name")
	}
	sum := hex.EncodeToString(h256.Sum(nil))
	if err := os.Rename(tmp.Name(), filepath.Join(dir, sum)); err != nil {
		return "", 0, err
	}
	return sum, n, nil
}

// rateReader keeps a download under a rate.
type rateReader struct {
	ctx         context.Context
	r           io.Reader
	bytesPerSec int64
	start       time.Time
	n           int64
}

func (l *rateReader) Read(p []byte) (int, error) {
	if len(p) > 64<<10 {
		p = p[:64<<10]
	}
	n, err := l.r.Read(p)
	l.n += int64(n)
	if want := time.Duration(float64(l.n) / float64(l.bytesPerSec) * float64(time.Second)); want > time.Since(l.start) {
		t := time.NewTimer(want - time.Since(l.start))
		select {
		case <-t.C:
		case <-l.ctx.Done():
			t.Stop()
			return n, l.ctx.Err()
		}
	}
	return n, err
}

// ---- cleanup ----

// wuCleanup removes files no approved update needed for CacheCleanupDays,
// and the least recently needed files while the cache is over its size.
func (s *Server) wuCleanup(ctx context.Context, set wuSettings) {
	now := s.now()
	drop := func(f store.WUFile) {
		if f.SHA256 != "" {
			_ = os.Remove(filepath.Join(s.wuCacheDir(), f.SHA256))
		}
		_ = s.st.DropWUFile(ctx, f.URL)
	}
	changed := false
	old, err := s.st.WUCleanupCandidates(ctx, now.Add(-time.Duration(set.CacheCleanupDays)*24*time.Hour))
	if err == nil {
		for _, f := range old {
			drop(f)
			changed = true
		}
	}
	if st, err := s.st.WUCacheStats(ctx); err == nil && st.Bytes > set.maxBytes() {
		over := st.Bytes - set.maxBytes()
		// Files needed in the last hour stay: a job may be using them.
		if cands, err := s.st.WUCleanupCandidates(ctx, now.Add(-time.Hour)); err == nil {
			for _, f := range cands {
				if over <= 0 {
					break
				}
				drop(f)
				over -= f.Size
				changed = true
			}
		}
	}
	_ = s.st.ForgetWUFiles(ctx, now.Add(-wuForgetAfter))
	if changed {
		s.invalidateDistManifest()
	}
}

func (w wuSettings) maxBytes() int64 { return int64(w.CacheMaxGB) << 30 }

// ---- patch jobs ----

// wuJobFiles adds the cached files to a Windows patch job. With CacheOnly,
// updates whose files are not all in the cache are left out of the job.
func (s *Server) wuJobFiles(ctx context.Context, set wuSettings, updateIDs []string) (ids []string, files []agentproto.CachedFile, err error) {
	ready, complete, err := s.st.WUReadyFiles(ctx, updateIDs)
	if err != nil {
		return nil, nil, err
	}
	for _, id := range updateIDs {
		if !complete[id] {
			if set.CacheOnly {
				continue
			}
			ids = append(ids, id) // Windows downloads it from Microsoft
			continue
		}
		ids = append(ids, id)
		for _, f := range ready[id] {
			files = append(files, agentproto.CachedFile{UpdateID: id, Leaf: f.Leaf, Name: f.Name, SHA256: f.SHA256, Size: f.Size})
		}
	}
	return ids, files, nil
}

// ---- agents fetch files ----

func (s *Server) handleWUCacheFile(w http.ResponseWriter, r *http.Request) {
	ip := limiterKey(r, ClientIP(r))
	if s.agentFails.Blocked(ip) {
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return
	}
	id, ts, sig, err := agentproto.ParseRequestAuth(r.Header.Get(agentproto.HeaderAuth))
	if err != nil {
		s.agentFails.Fail(ip)
		http.Error(w, "signature required", http.StatusUnauthorized)
		return
	}
	dev, err := s.st.DeviceByID(r.Context(), id)
	if err != nil || !agentproto.VerifyRequest(dev.PublicKey, dev.ID, r.Method, r.URL.Path, ts, sig, s.now(), 5*time.Minute) {
		s.agentFails.Fail(ip)
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	sum := strings.ToLower(r.PathValue("sha"))
	if !sha256Hex.MatchString(sum) || !s.patchModuleOn("windows") {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	if _, err := s.st.WUFileBySHA(r.Context(), sum); err != nil && !s.isScanCab(r.Context(), sum) {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	f, err := os.Open(filepath.Join(s.wuCacheDir(), sum))
	if err != nil {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, sum, st.ModTime(), f)
	if r.Header.Get("Range") == "" {
		_ = s.st.AddWUServed(context.WithoutCancel(r.Context()), sum, st.Size())
	}
}

// ---- API ----

type wuCacheDist struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	Online       bool       `json:"online"`
	Files        int        `json:"files"`
	PendingFiles int        `json:"pendingFiles"`
	PendingBytes int64      `json:"pendingBytes"`
	LastSyncAt   *time.Time `json:"lastSyncAt"`
	SyncError    string     `json:"syncError"`
	InSync       bool       `json:"inSync"`
}

type wuCacheView struct {
	Enabled  bool                  `json:"enabled"`
	Stats    store.WUCacheStats    `json:"stats"`
	MaxBytes int64                 `json:"maxBytes"`
	Updates  []store.WUCacheUpdate `json:"updates"`
	Dist     []wuCacheDist         `json:"distributionServers"`
	ScanCab  scanCabView           `json:"scanCab"`
}

func (s *Server) handleWUCache(w http.ResponseWriter, r *http.Request) {
	set := s.loadWUSettings(r.Context())
	st, err := s.st.WUCacheStats(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	ups, err := s.st.ListWUCacheUpdates(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := wuCacheView{Enabled: set.cacheOn(), Stats: st, MaxBytes: set.maxBytes(), Updates: ups, Dist: []wuCacheDist{}, ScanCab: s.scanCabView(r.Context(), set)}
	if m, _, err := s.distManifest(r.Context()); err == nil {
		if all, err := s.st.ListDistributionServers(r.Context()); err == nil {
			for _, d := range all {
				if !d.Enabled || !d.Enrolled {
					continue
				}
				v := wuCacheDist{ID: d.ID, Name: d.Name, Online: s.distOnline(d)}
				if ds, ok := parseDistStatus(d.Status); ok {
					v.Files, v.PendingFiles, v.PendingBytes, v.LastSyncAt, v.SyncError = ds.Files, ds.PendingFiles, ds.PendingBytes, ds.LastSyncAt, ds.SyncError
					v.InSync = ds.Manifest == m.Version && ds.PendingFiles == 0
				}
				out.Dist = append(out.Dist, v)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func parseDistStatus(raw []byte) (distproto.Status, bool) {
	var st distproto.Status
	if len(raw) == 0 || json.Unmarshal(raw, &st) != nil {
		return st, false
	}
	return st, true
}

func (s *Server) handleWUCacheRetry(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.RetryWUFailed(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "patch.cache.retry", "", true, map[string]any{"files": n})
	s.wuDownloader()
	writeJSON(w, http.StatusOK, map[string]int{"queued": n})
}

func (s *Server) wuCacheRoutes(mux *http.ServeMux) {
	view := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermDevicesView, 0, h) }
	manage := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermPatchesManage, 0, h) }
	mux.Handle("GET /api/v1/patches/windows/cache", view(s.handleWUCache))
	mux.Handle("POST /api/v1/patches/windows/cache/retry", manage(s.handleWUCacheRetry))
	mux.Handle("POST /api/v1/patches/windows/cache/scan-cab", manage(s.handleScanCabCheck))
	mux.HandleFunc("GET "+agentproto.PathWUCache+"{sha}", s.handleWUCacheFile)
}
