package server

// Agent updates: the agent version belongs to the server version. After the
// server is updated, every agent updates itself to the same version, in its
// group's update window. The packages come with the server (bundled) or are
// downloaded from the GitHub release of that version. Too many failed devices
// pause the update; agents roll back on failure and are never downgraded.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
	"github.com/rhisijmuiden/fleetwarden/internal/updates"
	"github.com/rhisijmuiden/fleetwarden/internal/version"
)

const (
	keyAgentUpdates     = "agent_updates"
	maxAgentPackageSize = 300 << 20
	updatesPerTick      = 25               // update messages sent per minute
	updateRetryAfter    = 30 * time.Minute // before a failed device is tried again
	updateMaxAttempts   = 2
	updateTimeout       = 45 * time.Minute // no progress: the attempt failed
	agentReleaseCheck   = time.Hour
	approveCandidates   = 5 // versions offered for approval

	agentReleaseFirstCheck = 30 * time.Second
	// agentModeServer is the only mode: agents follow the server version.
	// Settings stored as "approve" or "rings" by older versions are read as it.
	agentModeServer = "server"
)

var agentVersionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[a-z]+\.[0-9]+)?$`)

func validAgentVersion(v string) bool { return agentVersionRE.MatchString(v) }

// comparableVersion reports whether a device's agent version takes part in
// updates (hand-made builds without a version are left alone).
func comparableVersion(v string) bool { return v != "0.0.0-dev" && semver.IsValid("v"+v) }

type agentUpdateSettings struct {
	Mode        string    `json:"mode"`        // always agentModeServer
	MaxFailures int       `json:"maxFailures"` // failed devices before the update pauses
	LastCheck   time.Time `json:"lastCheck"`
	LastError   string    `json:"lastError"`
}

func defaultAgentUpdateSettings() agentUpdateSettings {
	return agentUpdateSettings{Mode: agentModeServer, MaxFailures: 2}
}

func (s *Server) loadAgentUpdateSettings(ctx context.Context) agentUpdateSettings {
	v := defaultAgentUpdateSettings()
	_ = s.st.GetSetting(ctx, keyAgentUpdates, &v)
	v.Mode = agentModeServer
	return v
}

func (v *agentUpdateSettings) valid() bool { return v.MaxFailures >= 0 && v.MaxFailures <= 1000 }

func channelOfVersion(v string) string {
	if strings.Contains(v, "-") {
		return updates.ChannelTest
	}
	return updates.ChannelProduction
}

// serverAgentVersion is the agent version that belongs to this server; false
// for a hand-made build without a version.
func serverAgentVersion() (string, bool) {
	v := currentServerVersion()
	return v, comparableVersion(v)
}

// currentServerVersion is version.Version; tests replace it, since their
// agents run in the same process and report version.Version too.
var currentServerVersion = func() string { return version.Version }

// followRollout is the rollout of v that devices follow now.
func followRollout(rollouts []store.Rollout, v string) *store.Rollout {
	for i, r := range rollouts {
		if r.Version == v && (r.Status == store.RolloutActive || r.Status == store.RolloutPaused || r.Status == store.RolloutCompleted) {
			return &rollouts[i]
		}
	}
	return nil
}

// agentStats counts the devices for the rollout of version v.
type agentStats struct {
	Devices    int `json:"devices"`    // agents that take part (a version, not a hand-made build)
	Updated    int `json:"updated"`    // on the version (or newer)
	InProgress int `json:"inProgress"` // update sent, not finished
	Failed     int `json:"failed"`
	Pending    int `json:"pending"` // still to update (offline, outside the update window, queued)
}

func rolloutStats(r store.Rollout, devs []store.DeviceUpdate) agentStats {
	var st agentStats
	for _, d := range devs {
		if !comparableVersion(d.AgentVersion) {
			continue
		}
		st.Devices++
		mine := d.Rollout != nil && *d.Rollout == r.ID && d.Version == r.Version
		switch {
		case !needsVersion(d, r.Version):
			st.Updated++
		case mine && updateFailed(d.State):
			st.Failed++
		case mine && updateBusy(d.State):
			st.InProgress++
		default:
			st.Pending++
		}
	}
	return st
}

// advance pauses an active rollout when too many devices failed and
// completes it once no device is left to update. Devices that come online
// later still receive the version. It reports whether r changed.
func advance(r *store.Rollout, st agentStats) bool {
	if r.Status != store.RolloutActive {
		return false
	}
	switch {
	case st.Failed > r.MaxFailures:
		r.Status = store.RolloutPaused
		r.Message = fmt.Sprintf("paused: %d devices failed to update", st.Failed)
	case st.Pending+st.InProgress == 0:
		r.Status, r.Message = store.RolloutCompleted, ""
	default:
		return false
	}
	return true
}

// syncAgentsToServer makes sure the agent packages of the server version are
// here and that every agent is asked to update to it. Rollouts of other
// versions are superseded; older downloads are removed.
func (s *Server) syncAgentsToServer(ctx context.Context) error {
	v, ok := serverAgentVersion()
	if !ok {
		return nil
	}
	err := s.syncAgents(ctx, v)
	set := s.loadAgentUpdateSettings(ctx)
	set.LastCheck, set.LastError = s.now(), ""
	if err != nil {
		set.LastError = err.Error()
	}
	if perr := s.st.PutSetting(ctx, keyAgentUpdates, set); perr != nil && err == nil {
		err = perr
	}
	return err
}

func (s *Server) syncAgents(ctx context.Context, v string) error {
	if err := s.ensureAgentRelease(ctx, v); err != nil {
		return fmt.Errorf("agent %s: %w", v, err)
	}
	rs, err := s.st.ListRollouts(ctx, 50)
	if err != nil {
		return err
	}
	for _, r := range rs {
		if r.Version != v && r.Open() {
			r.Status, r.Message = store.RolloutSuperseded, "the server runs "+v
			if err := s.st.SaveRolloutState(ctx, r); err != nil {
				return err
			}
		}
	}
	if followRollout(rs, v) == nil {
		set := s.loadAgentUpdateSettings(ctx)
		r, err := s.st.CreateRollout(ctx, store.Rollout{Version: v, Channel: channelOfVersion(v), Ring: 3, MaxFailures: set.MaxFailures,
			AllGroups: true, Automatic: true, CreatedBy: "system"})
		if err != nil {
			return err
		}
		s.log.Info("agents follow the server", "rollout", r.ID, "version", v)
		_ = s.st.Audit(ctx, auditSystem("agent.rollout_start", v, true, map[string]any{"rollout": r.ID, "automatic": true}))
	}
	return s.pruneAgentReleases(ctx, v)
}

// ---- rollout planning (pure functions) ----

// needsVersion reports whether a device runs an older agent than v.
func needsVersion(d store.DeviceUpdate, v string) bool {
	return comparableVersion(d.AgentVersion) && updates.Compare(d.AgentVersion, v) < 0
}

func updateFailed(state string) bool {
	return state == agentproto.UpdateFailed || state == agentproto.UpdateRolledBack
}

func updateBusy(state string) bool {
	return state == "sent" || state == agentproto.UpdateDownloading || state == agentproto.UpdateInstalling
}

// inUpdateWindow reports whether the group allows updates at this hour.
func inUpdateWindow(g store.DeviceGroup, now time.Time) bool {
	if g.WindowStart == nil || g.WindowEnd == nil || *g.WindowStart == *g.WindowEnd {
		return true
	}
	h, a, b := now.Hour(), *g.WindowStart, *g.WindowEnd
	if a < b {
		return h >= a && h < b
	}
	return h >= a || h < b
}

// ---- worker ----

func (s *Server) groupMap(ctx context.Context) (map[int64]store.DeviceGroup, error) {
	gs, err := s.st.ListGroups(ctx, store.Scope{All: true})
	if err != nil {
		return nil, err
	}
	out := make(map[int64]store.DeviceGroup, len(gs))
	for _, g := range gs {
		out[g.ID] = g
	}
	return out, nil
}

// agentUpdateTick advances rollouts and sends update requests to online
// agents. It runs every minute.
func (s *Server) agentUpdateTick(ctx context.Context) {
	now := s.now()
	if _, err := s.st.TimeOutUpdates(ctx, now.Add(-updateTimeout)); err != nil {
		s.log.Warn("agent updates", "err", err)
		return
	}
	rollouts, err := s.st.ListRollouts(ctx, 50)
	if err != nil {
		s.log.Warn("agent updates", "err", err)
		return
	}
	groups, err := s.groupMap(ctx)
	if err != nil {
		s.log.Warn("agent updates", "err", err)
		return
	}
	devs, err := s.st.DeviceUpdates(ctx)
	if err != nil {
		s.log.Warn("agent updates", "err", err)
		return
	}
	v, ok := serverAgentVersion()
	if !ok {
		return
	}
	t := followRollout(rollouts, v)
	if t == nil {
		return
	}
	if r := t; advance(r, rolloutStats(*r, devs)) {
		if err := s.st.SaveRolloutState(ctx, *r); err != nil {
			s.log.Warn("agent rollout", "id", r.ID, "err", err)
		} else {
			s.log.Info("agent rollout", "id", r.ID, "version", r.Version, "status", r.Status, "message", r.Message)
			if r.Status == store.RolloutPaused {
				_ = s.st.Audit(ctx, auditSystem("agent.rollout_paused", r.Version, false, map[string]any{"rollout": r.ID, "message": r.Message}))
			}
		}
	}
	pkgs := s.agentPackages()
	sent := 0
	for _, d := range devs {
		if sent >= updatesPerTick {
			break
		}
		if !s.hub.online(d.DeviceID) {
			continue
		}
		g, ok := groups[d.GroupID]
		if !ok {
			continue
		}
		if t.Status == store.RolloutPaused || !needsVersion(d, t.Version) || !inUpdateWindow(g, now.Local()) {
			continue
		}
		if t.Status != store.RolloutActive && t.Status != store.RolloutCompleted {
			continue
		}
		if d.Version == t.Version && d.Rollout != nil && *d.Rollout == t.ID {
			if updateBusy(d.State) {
				continue
			}
			if d.At != nil && now.Sub(*d.At) < updateRetryAfter {
				continue
			}
			if updateFailed(d.State) && d.Attempts >= updateMaxAttempts {
				continue
			}
		}
		msg, ok := updateMessage(pkgs, d, t.Version)
		if !ok {
			continue
		}
		// Record the update before sending it: a fast agent reports its
		// progress right away, and that report only counts for the version
		// on record. Writing "sent" afterwards would overwrite it.
		if err := s.st.StartDeviceUpdate(ctx, d.DeviceID, t.ID, t.Version); err != nil {
			s.log.Warn("agent update", "device", d.DeviceID, "err", err)
			continue
		}
		if !s.hub.send(d.DeviceID, agentproto.TypeUpdate, msg) {
			// The agent went offline in between; the update times out and
			// is tried again.
			continue
		}
		sent++
		s.log.Info("agent update sent", "device", d.DeviceID, "host", d.Hostname, "from", d.AgentVersion, "to", t.Version)
	}
}

func deviceTarget(platform, arch string) string {
	if platform == "windows" {
		return "windows-x64.msi"
	}
	return "linux-" + arch + ".deb"
}

// updateMessage builds the update request for a device, with the package of
// its current version for a rollback when the server has it.
func updateMessage(pkgs agentPackages, d store.DeviceUpdate, v string) (agentproto.Update, bool) {
	target := deviceTarget(d.Platform, d.Arch)
	p, ok := pkgs.version(target, v)
	if !ok || p.SHA256 == "" {
		return agentproto.Update{}, false
	}
	u := agentproto.Update{Version: v, Package: p.Name, SHA256: p.SHA256, Size: p.Size}
	if prev, ok := pkgs.version(target, d.AgentVersion); ok && prev.SHA256 != "" {
		u.Previous, u.PreviousSHA256 = prev.Name, prev.SHA256
	}
	return u, true
}

// handleUpdateStatus stores progress an agent reports.
func (s *Server) handleUpdateStatusMsg(ctx context.Context, c *agentConn, e *agentproto.Envelope) error {
	var st agentproto.UpdateStatus
	if err := e.Decode(&st); err != nil {
		return err
	}
	switch st.State {
	case agentproto.UpdateDownloading, agentproto.UpdateInstalling, agentproto.UpdateCompleted, agentproto.UpdateFailed, agentproto.UpdateRolledBack:
	default:
		return fmt.Errorf("unknown update state %q", st.State)
	}
	msg := cleanText(st.Message, 500)
	if updateFailed(st.State) {
		s.log.Warn("agent update failed", "device", c.deviceID, "version", st.Version, "state", st.State, "message", msg)
	}
	return s.st.SetDeviceUpdateState(ctx, c.deviceID, cleanText(st.Version, 50), st.State, msg)
}

// ---- signed package download for agents ----

func (s *Server) handleAgentFile(w http.ResponseWriter, r *http.Request) {
	ip := ClientIP(r)
	if s.agentFails.Blocked(limiterKey(r, ip)) {
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return
	}
	id, ts, sig, err := agentproto.ParseRequestAuth(r.Header.Get(agentproto.HeaderAuth))
	if err != nil {
		s.agentFails.Fail(limiterKey(r, ip))
		http.Error(w, "signature required", http.StatusUnauthorized)
		return
	}
	dev, err := s.st.DeviceByID(r.Context(), id)
	if err != nil || !agentproto.VerifyRequest(dev.PublicKey, dev.ID, r.Method, r.URL.Path, ts, sig, s.now(), 5*time.Minute) {
		s.agentFails.Fail(limiterKey(r, ip))
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	name := r.PathValue("name")
	var pkg *agentPackage
	for _, p := range s.agentPackages() {
		if p.Name == name {
			pkg = &p
			break
		}
	}
	if pkg == nil {
		http.Error(w, "no such package", http.StatusNotFound)
		return
	}
	f, err := os.Open(pkg.path)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, pkg.Name, pkg.Added, f)
}

// ---- releases from GitHub ----

type releaseFetcher struct {
	mu sync.Mutex // one fetch at a time

	kmu   sync.Mutex
	known []updates.AgentRelease // from the last successful GitHub check, newest first
}

func (f *releaseFetcher) setKnown(rels []updates.AgentRelease) {
	f.kmu.Lock()
	f.known = rels
	f.kmu.Unlock()
}

func (f *releaseFetcher) knownReleases() []updates.AgentRelease {
	f.kmu.Lock()
	defer f.kmu.Unlock()
	return f.known
}

func (s *Server) releaseDir(v string) string { return filepath.Join(s.cfg.AgentReleasesDir(), v) }

func (s *Server) downloadAgentRelease(ctx context.Context, rel updates.AgentRelease) error {
	final := s.releaseDir(rel.Version)
	if _, err := os.Stat(filepath.Join(final, "release.json")); err == nil {
		return nil // already here
	}
	var sumsURL string
	for _, a := range rel.Assets {
		if a.Name == "SHA256SUMS" {
			sumsURL = a.URL
		}
	}
	if sumsURL == "" {
		return errors.New("the release has no SHA256SUMS")
	}
	if err := os.MkdirAll(s.cfg.AgentReleasesDir(), 0o750); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(s.cfg.AgentReleasesDir(), ".download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	sumsPath := filepath.Join(tmp, "SHA256SUMS.github")
	if _, err := s.fetchFile(ctx, sumsURL, sumsPath, 1<<20); err != nil {
		return fmt.Errorf("SHA256SUMS: %w", err)
	}
	sums := readSumsFile(sumsPath)
	var lines []string
	for _, a := range rel.Assets {
		if _, ok := parseAgentFile(a.Name); !ok {
			continue
		}
		want, ok := sums[a.Name]
		if !ok {
			return fmt.Errorf("%s is not in SHA256SUMS", a.Name)
		}
		got, err := s.fetchFile(ctx, a.URL, filepath.Join(tmp, a.Name), maxAgentPackageSize)
		if err != nil {
			return fmt.Errorf("%s: %w", a.Name, err)
		}
		if got != want {
			return fmt.Errorf("%s: SHA-256 does not match", a.Name)
		}
		lines = append(lines, want+"  "+a.Name)
	}
	if len(lines) == 0 {
		return errors.New("the release has no agent packages")
	}
	_ = os.Remove(sumsPath)
	if err := os.WriteFile(filepath.Join(tmp, "SHA256SUMS"), []byte(strings.Join(lines, "\n")+"\n"), 0o640); err != nil {
		return err
	}
	if err := writeReleaseMeta(tmp, releaseMeta{Source: "github", Added: s.now().UTC()}); err != nil {
		return err
	}
	_ = os.RemoveAll(final) // an incomplete earlier attempt or upload
	if err := os.Rename(tmp, final); err != nil {
		return err
	}
	s.log.Info("downloaded agent release", "version", rel.Version, "files", len(lines))
	_ = s.st.Audit(ctx, auditSystem("agent.release_download", rel.Version, true, map[string]any{"files": len(lines)}))
	return nil
}

func writeReleaseMeta(dir string, m releaseMeta) error {
	raw, _ := json.Marshal(m)
	return os.WriteFile(filepath.Join(dir, "release.json"), raw, 0o640)
}

// fetchFile downloads url to dst and returns its SHA-256.
func (s *Server) fetchFile(ctx context.Context, url, dst string, limit int64) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "fleetwarden-server")
	client := &http.Client{}
	if s.updates.HTTP != nil {
		client.Transport = s.updates.HTTP.Transport
	}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub answered %s", res.Status)
	}
	return writeHashed(dst, res.Body, limit)
}

func writeHashed(dst string, r io.Reader, limit int64) (string, error) {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = errors.New("file is too large")
	}
	if err != nil {
		_ = os.Remove(dst)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// pruneAgentReleases removes downloaded releases other than keep (the server
// version), except versions devices still run: their package is the rollback
// of an update.
func (s *Server) pruneAgentReleases(ctx context.Context, keep string) error {
	dirs, err := os.ReadDir(s.cfg.AgentReleasesDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	devs, err := s.st.DeviceUpdates(ctx)
	if err != nil {
		return err
	}
	inUse := map[string]bool{keep: true}
	for _, d := range devs {
		inUse[d.AgentVersion] = true
	}
	for _, d := range dirs {
		if !d.IsDir() || !validAgentVersion(d.Name()) || inUse[d.Name()] {
			continue
		}
		if err := os.RemoveAll(s.releaseDir(d.Name())); err != nil {
			return err
		}
		s.log.Info("removed old agent release", "version", d.Name())
	}
	return nil
}

// agentReleaseLoop keeps the agents on the server version: shortly after the
// start (a server update) and then every hour.
func (s *Server) agentReleaseLoop(ctx context.Context) {
	defer s.bgWG.Done()
	t := time.NewTimer(agentReleaseFirstCheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.syncAgentsToServer(ctx); err != nil {
			s.log.Warn("agent updates", "err", err)
		}
		t.Reset(agentReleaseCheck)
	}
}

// ---- admin API ----

func (s *Server) agentUpdateRoutes(mux *http.ServeMux) {
	adm := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermAgentsManage, 0, h) }
	mux.HandleFunc("GET "+agentproto.PathDownload+"{name}", s.handleAgentFile)
	mux.Handle("GET /api/v1/agent/updates", adm(s.handleGetAgentUpdates))
	mux.Handle("PUT /api/v1/agent/updates/settings", adm(s.handlePutAgentUpdateSettings))
	mux.Handle("POST /api/v1/agent/updates/check", adm(s.handleCheckAgentReleases))
	mux.Handle("POST /api/v1/agent/rollouts/{id}/{action}", adm(s.handleRolloutAction))
}

type releaseView struct {
	Version    string         `json:"version"`
	Prerelease bool           `json:"prerelease"`
	Source     string         `json:"source"`
	Added      time.Time      `json:"added"`
	Packages   []agentPackage `json:"packages"`
	Deletable  bool           `json:"deletable"`
	Devices    int            `json:"devices"` // devices running it
}

type deviceProblem struct {
	DeviceID string     `json:"deviceId"`
	Hostname string     `json:"hostname"`
	From     string     `json:"from"`
	Version  string     `json:"version"`
	State    string     `json:"state"`
	Message  string     `json:"message"`
	At       *time.Time `json:"at"`
}

type agentUpdatesView struct {
	Settings      agentUpdateSettings `json:"settings"`
	ServerVersion string              `json:"serverVersion"` // the version every agent follows
	Supported     bool                `json:"supported"`     // false for a hand-made server build
	Rollout       *store.Rollout      `json:"rollout"`       // the update to the server version
	Stats         agentStats          `json:"stats"`
	Release       *releaseView        `json:"release"` // packages of the server version
	Problems      []deviceProblem     `json:"problems"`
	Versions      map[string]int      `json:"versions"` // devices per agent version
}

func (s *Server) handleGetAgentUpdates(w http.ResponseWriter, r *http.Request) {
	v, err := s.agentUpdatesView(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) agentUpdatesView(ctx context.Context) (agentUpdatesView, error) {
	ver, ok := serverAgentVersion()
	v := agentUpdatesView{Settings: s.loadAgentUpdateSettings(ctx), ServerVersion: ver, Supported: ok, Problems: []deviceProblem{}, Versions: map[string]int{}}
	devs, err := s.st.DeviceUpdates(ctx)
	if err != nil {
		return v, err
	}
	rollouts, err := s.st.ListRollouts(ctx, 20)
	if err != nil {
		return v, err
	}
	for _, d := range devs {
		v.Versions[d.AgentVersion]++
	}
	if r := followRollout(rollouts, ver); r != nil {
		v.Rollout = r
		v.Stats = rolloutStats(*r, devs)
	} else {
		v.Stats = rolloutStats(store.Rollout{Version: ver}, devs)
	}
	for _, p := range s.agentPackages() {
		if p.Version != ver {
			continue
		}
		if v.Release == nil {
			v.Release = &releaseView{Version: p.Version, Prerelease: p.prerelease(), Source: p.Source, Added: p.Added, Devices: v.Versions[p.Version]}
		}
		if p.Source != "bundled" && v.Release.Source == "bundled" {
			v.Release.Source = p.Source
		}
		v.Release.Packages = append(v.Release.Packages, p)
	}
	for _, d := range devs {
		if v.Rollout != nil && d.Rollout != nil && *d.Rollout == v.Rollout.ID && updateFailed(d.State) && needsVersion(d, d.Version) {
			v.Problems = append(v.Problems, deviceProblem{DeviceID: d.DeviceID, Hostname: d.Hostname, From: d.AgentVersion,
				Version: d.Version, State: d.State, Message: d.Message, At: d.At})
		}
	}
	sort.Slice(v.Problems, func(i, j int) bool {
		return strings.ToLower(v.Problems[i].Hostname) < strings.ToLower(v.Problems[j].Hostname)
	})
	return v, nil
}

func (s *Server) handlePutAgentUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req agentUpdateSettings
	if !decode(w, r, &req) {
		return
	}
	cur := s.loadAgentUpdateSettings(r.Context())
	req.Mode = agentModeServer
	if !req.valid() {
		apiError(w, http.StatusBadRequest, "invalid_settings")
		return
	}
	req.LastCheck, req.LastError = cur.LastCheck, cur.LastError
	if err := s.st.PutSetting(r.Context(), keyAgentUpdates, req); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "agent.update_settings", "", true, map[string]any{"maxFailures": req.MaxFailures})
	s.handleGetAgentUpdates(w, r)
}

func (s *Server) handleCheckAgentReleases(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	err := s.syncAgentsToServer(ctx)
	s.audit(r, "agent.release_check", "", err == nil, nil)
	s.handleGetAgentUpdates(w, r)
}

func (s *Server) handleRolloutAction(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	ro, err := s.st.RolloutByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	action := r.PathValue("action")
	switch {
	case action == "pause" && ro.Status == store.RolloutActive:
		ro.Status, ro.Message = store.RolloutPaused, "paused by an administrator"
	case action == "resume" && ro.Status == store.RolloutPaused:
		// Failures that paused the rollout are retried once more.
		if _, err := s.st.ResetFailedUpdates(r.Context(), ro.ID); err != nil {
			s.internalError(w, r, err)
			return
		}
		ro.Status, ro.Message = store.RolloutActive, ""
	case action == "retry" && ro.Open():
		if _, err := s.st.ResetFailedUpdates(r.Context(), ro.ID); err != nil {
			s.internalError(w, r, err)
			return
		}
	default:
		apiError(w, http.StatusConflict, "invalid_action")
		return
	}
	if err := s.st.SaveRolloutState(r.Context(), ro); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "agent.rollout_"+action, ro.Version, true, map[string]any{"rollout": ro.ID})
	s.handleGetAgentUpdates(w, r)
}

var errUnknownVersion = errors.New("unknown agent version")

// ensureAgentRelease makes sure the packages of v are on the server.
func (s *Server) ensureAgentRelease(ctx context.Context, v string) error {
	for _, p := range s.agentPackages() {
		if p.Version == v && p.SHA256 != "" {
			return nil
		}
	}
	rels := s.fetcher.knownReleases()
	var rel *updates.AgentRelease
	for i := range rels {
		if rels[i].Version == v {
			rel = &rels[i]
		}
	}
	if rel == nil {
		fresh, err := s.updates.AgentReleases(ctx, false)
		if err != nil {
			return err
		}
		for i := range fresh {
			if fresh[i].Version == v {
				rel = &fresh[i]
			}
		}
	}
	if rel == nil {
		return errUnknownVersion
	}
	s.fetcher.mu.Lock() // not while the hourly check downloads
	defer s.fetcher.mu.Unlock()
	return s.downloadAgentRelease(ctx, *rel)
}
