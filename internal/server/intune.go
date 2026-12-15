package server

// Microsoft Intune integration (part 1): an optional module, off by default.
// With an Entra app registration (client secret or certificate) the server
// reads the Windows devices managed by Intune and the Windows Autopilot
// identities every few minutes, stores one row per serial number and matches
// each row to a FleetWarden device. The API contract is in
// docs/intune-contract.md.

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/intune"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	keyIntune       = "intune"
	keyIntuneStatus = "intune_status"

	intuneAuthSecret      = "secret"
	intuneAuthCertificate = "certificate"

	intuneDefaultInterval = 15
	intuneSyncTimeout     = 15 * time.Minute
	// The workers tick every minute; they reuse the settings this long.
	// Saving them through the API refreshes the copy at once.
	intuneSettingsTTL = 10 * time.Minute
	// Most rows one page of GET /api/v1/intune/devices may ask for.
	intuneMaxPage = 1000
)

// The Microsoft endpoints; tests point them at a fake. Empty: the defaults
// of the intune package.
var (
	intuneLoginURL = ""
	intuneGraphURL = ""
)

// intuneSettings is stored with the client secret and the private key sealed.
type intuneSettings struct {
	Enabled             bool   `json:"enabled"`
	TenantID            string `json:"tenantId"`
	ClientID            string `json:"clientId"`
	AuthMethod          string `json:"authMethod"`
	ClientSecret        string `json:"clientSecret"`   // sealed
	CertificatePEM      string `json:"certificatePem"` // public, not secret
	PrivateKey          string `json:"privateKey"`     // sealed PEM
	SyncIntervalMinutes int    `json:"syncIntervalMinutes"`
	// AutopilotRegistration switches the Autopilot write routes and
	// auto-registration on (part 2).
	AutopilotRegistration bool `json:"autopilotRegistration"`
	// Part 3: the feature switches of enrollment and remote actions, and
	// who enforces each policy area (see intune_enroll.go).
	Enrollment bool              `json:"enrollment"`
	Actions    bool              `json:"actions"`
	Ownership  map[string]string `json:"ownership"`
}

// intuneStatus is the outcome of the last sync, kept apart from the
// settings so saving them does not race with a sync.
type intuneStatus struct {
	LastSync      *time.Time `json:"lastSync"`
	LastSyncError string     `json:"lastSyncError"`
}

type intuneState struct {
	mu      sync.Mutex
	running bool
	// again asks the running sync for another sync when it is done (see
	// queueIntuneSync).
	again     bool
	tried     time.Time
	client    *intune.Client
	clientKey string // the settings the client was made with
	// settings is the copy the workers read, loaded at settingsAt.
	settings   *intuneSettings
	settingsAt time.Time
	// autopilotBusy is set while the Autopilot imports are sent or polled.
	autopilotBusy atomic.Bool
	// hashAsked holds when each device was last asked for its hardware
	// hash (autopilotMayAsk), guarded by mu.
	hashAsked map[string]time.Time
	// Part 3: the devices that report an MDM enrollment and that Intune
	// lists as managed devices (loaded on first use, see
	// intuneManagedDevice) and when timed-out enrollment jobs were last
	// looked for; guarded by mu.
	mdmLoaded     bool
	mdmManaged    map[string]bool
	enrollChecked time.Time
}

func (s *Server) intuneRoutes(mux *http.ServeMux) {
	view := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermIntuneView, 0, h) }
	manage := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermIntuneManage, 0, h) }
	mux.Handle("GET /api/v1/intune/settings", view(s.handleGetIntuneSettings))
	mux.Handle("PUT /api/v1/intune/settings", manage(s.handlePutIntuneSettings))
	mux.Handle("POST /api/v1/intune/settings/generate-certificate", manage(s.handleIntuneGenerateCert))
	mux.Handle("POST /api/v1/intune/test", manage(s.handleIntuneTest))
	mux.Handle("POST /api/v1/intune/sync", manage(s.handleIntuneSync))
	mux.Handle("GET /api/v1/intune/devices", view(s.handleIntuneDevices))
	mux.Handle("GET /api/v1/devices/{id}/intune", view(s.handleDeviceIntune))
	s.intuneAutopilotRoutes(mux)
	s.intuneEnrollRoutes(mux)
}

func (s *Server) loadIntune(ctx context.Context) (intuneSettings, error) {
	c := intuneSettings{AuthMethod: intuneAuthSecret, SyncIntervalMinutes: intuneDefaultInterval}
	err := s.st.GetSetting(ctx, keyIntune, &c)
	if errors.Is(err, store.ErrNotFound) {
		err = nil
	}
	return c, err
}

// saveIntune stores the settings and refreshes the workers' copy.
func (s *Server) saveIntune(ctx context.Context, c intuneSettings) error {
	if err := s.st.PutSetting(ctx, keyIntune, c); err != nil {
		return err
	}
	s.intune.mu.Lock()
	s.intune.settings, s.intune.settingsAt = &c, s.now()
	s.intune.mu.Unlock()
	return nil
}

// cachedIntune returns the settings for the workers without a database read
// while the copy is younger than intuneSettingsTTL.
func (s *Server) cachedIntune(ctx context.Context) (intuneSettings, error) {
	s.intune.mu.Lock()
	if c := s.intune.settings; c != nil && s.now().Sub(s.intune.settingsAt) < intuneSettingsTTL {
		s.intune.mu.Unlock()
		return *c, nil
	}
	s.intune.mu.Unlock()
	c, err := s.loadIntune(ctx)
	if err != nil {
		return c, err
	}
	s.intune.mu.Lock()
	s.intune.settings, s.intune.settingsAt = &c, s.now()
	s.intune.mu.Unlock()
	return c, nil
}

func (s *Server) loadIntuneStatus(ctx context.Context) intuneStatus {
	var st intuneStatus
	_ = s.st.GetSetting(ctx, keyIntuneStatus, &st)
	return st
}

// configured reports whether the settings are complete enough to connect.
func (c intuneSettings) configured() bool {
	if !intune.ValidGUID(c.TenantID) || !intune.ValidGUID(c.ClientID) {
		return false
	}
	if c.AuthMethod == intuneAuthCertificate {
		return c.CertificatePEM != "" && c.PrivateKey != ""
	}
	return c.ClientSecret != ""
}

// intuneClient returns a Graph client for the settings, reusing the last one
// (and its cached token) while the settings stay the same.
func (s *Server) intuneClient(c intuneSettings) (*intune.Client, error) {
	key := strings.Join([]string{c.TenantID, c.ClientID, c.AuthMethod, c.ClientSecret, c.CertificatePEM, c.PrivateKey, intuneLoginURL, intuneGraphURL}, "\x00")
	s.intune.mu.Lock()
	if s.intune.client != nil && s.intune.clientKey == key {
		cl := s.intune.client
		s.intune.mu.Unlock()
		return cl, nil
	}
	s.intune.mu.Unlock()
	cfg := intune.Config{TenantID: c.TenantID, ClientID: c.ClientID, LoginURL: intuneLoginURL, GraphURL: intuneGraphURL,
		HTTP: intune.NewHTTPClient()}
	if c.AuthMethod == intuneAuthCertificate {
		keyPEM, err := s.box.Open(c.PrivateKey)
		if err != nil {
			return nil, err
		}
		if cfg.Certificate, cfg.PrivateKey, err = intune.ParsePair(c.CertificatePEM, keyPEM); err != nil {
			return nil, err
		}
	} else {
		secret, err := s.box.Open(c.ClientSecret)
		if err != nil {
			return nil, err
		}
		cfg.ClientSecret = secret
	}
	cl, err := intune.New(cfg)
	if err != nil {
		return nil, err
	}
	s.intune.mu.Lock()
	s.intune.client, s.intune.clientKey = cl, key
	s.intune.mu.Unlock()
	return cl, nil
}

// ---- settings ----

type intuneSettingsView struct {
	Enabled               bool       `json:"enabled"`
	TenantID              string     `json:"tenantId"`
	ClientID              string     `json:"clientId"`
	AuthMethod            string     `json:"authMethod"`
	ClientSecretSet       bool       `json:"clientSecretSet"`
	CertificateSet        bool       `json:"certificateSet"`
	CertificateThumbprint string     `json:"certificateThumbprint"`
	CertificateNotAfter   *time.Time `json:"certificateNotAfter"`
	// CertificatePEM is the public certificate only (to download the .cer
	// again); the private key never leaves the server.
	CertificatePEM      string     `json:"certificatePem"`
	SyncIntervalMinutes int        `json:"syncIntervalMinutes"`
	LastSync            *time.Time `json:"lastSync"`
	LastSyncError       string     `json:"lastSyncError"`
	DeviceCount         int        `json:"deviceCount"`
	MatchedCount        int        `json:"matchedCount"`
	IntuneOnlyCount     int        `json:"intuneOnlyCount"`
	AutopilotOnlyCount  int        `json:"autopilotOnlyCount"`
	// AutopilotRegistration: part 2, see intuneSettings.
	AutopilotRegistration bool `json:"autopilotRegistration"`
	// Part 3.
	Enrollment bool              `json:"enrollment"`
	Actions    bool              `json:"actions"`
	Ownership  map[string]string `json:"ownership"`
}

func (s *Server) handleGetIntuneSettings(w http.ResponseWriter, r *http.Request) {
	c, err := s.loadIntune(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	counts, err := s.st.IntuneCounts(r.Context(), s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	st := s.loadIntuneStatus(r.Context())
	v := intuneSettingsView{
		Enabled: c.Enabled, TenantID: c.TenantID, ClientID: c.ClientID, AuthMethod: c.AuthMethod,
		ClientSecretSet: c.ClientSecret != "", CertificateSet: c.CertificatePEM != "" && c.PrivateKey != "",
		SyncIntervalMinutes: c.SyncIntervalMinutes, LastSync: st.LastSync, LastSyncError: st.LastSyncError,
		DeviceCount: counts.Total, MatchedCount: counts.Matched, IntuneOnlyCount: counts.IntuneOnly,
		AutopilotOnlyCount: counts.AutopilotOnly, AutopilotRegistration: c.AutopilotRegistration,
		Enrollment: c.Enrollment, Actions: c.Actions, Ownership: c.ownership(),
	}
	if cert, err := intune.ParseCertificate(c.CertificatePEM); err == nil {
		na := cert.NotAfter
		v.CertificateThumbprint, v.CertificateNotAfter, v.CertificatePEM = intune.Thumbprint(cert), &na, c.CertificatePEM
	}
	writeJSON(w, http.StatusOK, v)
}

type intuneSettingsReq struct {
	Enabled             bool   `json:"enabled"`
	TenantID            string `json:"tenantId"`
	ClientID            string `json:"clientId"`
	AuthMethod          string `json:"authMethod"`
	SyncIntervalMinutes int    `json:"syncIntervalMinutes"`
	// AutopilotRegistration: part 2, default false.
	AutopilotRegistration bool `json:"autopilotRegistration"`
	// Part 3, default false / "report"; ownership null keeps the stored one.
	Enrollment bool              `json:"enrollment"`
	Actions    bool              `json:"actions"`
	Ownership  map[string]string `json:"ownership"`
	// Write-only; empty keeps the stored value.
	ClientSecret   string `json:"clientSecret"`
	CertificatePEM string `json:"certificatePem"`
	PrivateKeyPEM  string `json:"privateKeyPem"`
}

func (s *Server) handlePutIntuneSettings(w http.ResponseWriter, r *http.Request) {
	var req intuneSettingsReq
	if !decode(w, r, &req) {
		return
	}
	cur, err := s.loadIntune(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	next := cur
	next.Enabled = req.Enabled
	next.AutopilotRegistration = req.AutopilotRegistration
	next.Enrollment, next.Actions = req.Enrollment, req.Actions
	if req.Ownership != nil {
		own, ok := cleanOwnership(req.Ownership)
		if !ok {
			apiError(w, http.StatusBadRequest, "invalid_ownership")
			return
		}
		next.Ownership = own
	}
	next.TenantID = strings.ToLower(strings.TrimSpace(req.TenantID))
	next.ClientID = strings.ToLower(strings.TrimSpace(req.ClientID))
	next.AuthMethod = req.AuthMethod
	if next.AuthMethod == "" {
		next.AuthMethod = intuneAuthSecret
	}
	if next.AuthMethod != intuneAuthSecret && next.AuthMethod != intuneAuthCertificate {
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
	next.SyncIntervalMinutes = req.SyncIntervalMinutes
	if next.SyncIntervalMinutes == 0 {
		next.SyncIntervalMinutes = intuneDefaultInterval
	}
	if next.SyncIntervalMinutes < 5 || next.SyncIntervalMinutes > 1440 {
		apiError(w, http.StatusBadRequest, "invalid_interval")
		return
	}
	// The IDs end up in the login URL: only GUIDs, also when disabled.
	if (next.TenantID != "" || next.Enabled) && !intune.ValidGUID(next.TenantID) {
		apiError(w, http.StatusBadRequest, "invalid_tenant_id")
		return
	}
	if (next.ClientID != "" || next.Enabled) && !intune.ValidGUID(next.ClientID) {
		apiError(w, http.StatusBadRequest, "invalid_client_id")
		return
	}
	certChanged := false
	switch {
	case req.PrivateKeyPEM != "":
		certPEM := req.CertificatePEM
		if certPEM == "" {
			certPEM = cur.CertificatePEM
		}
		if _, _, err := intune.ParsePair(certPEM, req.PrivateKeyPEM); err != nil {
			apiError(w, http.StatusBadRequest, "invalid_certificate")
			return
		}
		if next.PrivateKey, err = s.box.Seal(req.PrivateKeyPEM); err != nil {
			s.internalError(w, r, err)
			return
		}
		next.CertificatePEM, certChanged = certPEM, true
	case req.CertificatePEM != "":
		// A new certificate for the stored key (e.g. renewed elsewhere).
		keyPEM, err := s.box.Open(cur.PrivateKey)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if _, _, err := intune.ParsePair(req.CertificatePEM, keyPEM); err != nil {
			apiError(w, http.StatusBadRequest, "invalid_certificate")
			return
		}
		next.CertificatePEM, certChanged = req.CertificatePEM, true
	}
	if req.ClientSecret != "" {
		if next.ClientSecret, err = s.box.Seal(req.ClientSecret); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if next.Enabled && !next.configured() {
		apiError(w, http.StatusBadRequest, "credential_required")
		return
	}
	if err := s.saveIntune(r.Context(), next); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "intune.settings", "intune", true, map[string]any{
		"enabled": next.Enabled, "tenantId": next.TenantID, "clientId": next.ClientID, "authMethod": next.AuthMethod,
		"syncIntervalMinutes": next.SyncIntervalMinutes, "secretChanged": req.ClientSecret != "", "certificateChanged": certChanged,
		"autopilotRegistration": next.AutopilotRegistration, "enrollment": next.Enrollment, "actions": next.Actions,
		"ownership": next.ownership(),
	})
	if !maps.Equal(cur.ownership(), next.ownership()) {
		// Online agents pause or resume the areas at once.
		s.pushIntuneOwnership(r.Context())
	}
	s.handleGetIntuneSettings(w, r)
}

// handleIntuneGenerateCert makes a self-signed certificate for the app
// registration. The private key is stored sealed and never leaves the server.
func (s *Server) handleIntuneGenerateCert(w http.ResponseWriter, r *http.Request) {
	cur, err := s.loadIntune(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	certPEM, keyPEM, err := intune.GenerateCertificate("FleetWarden Intune", s.now())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	cert, err := intune.ParseCertificate(certPEM)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if cur.PrivateKey, err = s.box.Seal(keyPEM); err != nil {
		s.internalError(w, r, err)
		return
	}
	cur.CertificatePEM = certPEM
	if err := s.saveIntune(r.Context(), cur); err != nil {
		s.internalError(w, r, err)
		return
	}
	thumb := intune.Thumbprint(cert)
	s.audit(r, "intune.settings", "intune", true, map[string]any{"generatedCertificate": thumb, "notAfter": cert.NotAfter})
	writeJSON(w, http.StatusOK, map[string]any{"certificatePem": certPEM, "thumbprint": thumb, "notAfter": cert.NotAfter})
}

// ---- test and sync ----

type intuneTestResult struct {
	OK          bool                `json:"ok"`
	Error       string              `json:"error"`
	Permissions []intune.Permission `json:"permissions"`
}

func (s *Server) handleIntuneTest(w http.ResponseWriter, r *http.Request) {
	c, err := s.loadIntune(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !c.configured() {
		apiError(w, http.StatusConflict, "not_configured")
		return
	}
	res := intuneTestResult{Permissions: []intune.Permission{
		{Key: intune.PermManagedDevicesRead, Feature: "import"},
		{Key: intune.PermServiceConfigRead, Feature: "autopilot-read"},
		{Key: intune.PermServiceConfigWrite, Feature: "autopilot-register"},
		{Key: intune.PermPrivilegedOperation, Feature: "actions"},
	}}
	cl, err := s.intuneClient(c)
	if err != nil {
		res.Error = err.Error()
		writeJSON(w, http.StatusOK, res)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	perms, err := cl.Probe(ctx)
	if perms != nil {
		res.Permissions = perms
	}
	if err != nil {
		res.Error = err.Error()
	}
	res.OK = perms != nil && *perms[0].Granted && *perms[1].Granted
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleIntuneSync(w http.ResponseWriter, r *http.Request) {
	c, err := s.loadIntune(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !c.Enabled || !c.configured() {
		apiError(w, http.StatusConflict, "not_configured")
		return
	}
	if !s.startIntuneSync() {
		apiError(w, http.StatusConflict, "sync_running")
		return
	}
	s.audit(r, "intune.sync", "intune", true, nil)
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
}

// intuneTick starts a sync when one is due. The workers call it every
// minute while the module is on; it reads the settings from the database at
// most every intuneSettingsTTL.
func (s *Server) intuneTick(ctx context.Context) {
	s.intuneEnrollTick(ctx)
	c, err := s.cachedIntune(ctx)
	if err != nil || !c.Enabled || !c.configured() {
		return
	}
	s.intune.mu.Lock()
	due := !s.intune.running && s.now().Sub(s.intune.tried) >= time.Duration(c.SyncIntervalMinutes)*time.Minute
	s.intune.mu.Unlock()
	if due {
		s.startIntuneSync()
	}
	if c.AutopilotRegistration {
		s.startAutopilotPump()
	}
}

// startIntuneSync runs a sync in the background; false when one runs.
func (s *Server) startIntuneSync() bool {
	s.intune.mu.Lock()
	if s.intune.running {
		s.intune.mu.Unlock()
		return false
	}
	s.intune.running, s.intune.tried = true, s.now()
	s.intune.mu.Unlock()
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		for {
			s.runIntuneSync()
			s.intune.mu.Lock()
			again := s.intune.again && s.bgCtx.Err() == nil
			s.intune.again = false
			if !again {
				s.intune.running = false
				s.intune.mu.Unlock()
				return
			}
			s.intune.tried = s.now()
			s.intune.mu.Unlock()
		}
	}()
	return true
}

// queueIntuneSync starts a sync, or, when one runs, has another one follow
// it: the running one may have read Intune before the change that asks for
// the sync (a completed Autopilot import). Several requests during one sync
// give one follow-up.
func (s *Server) queueIntuneSync() {
	s.intune.mu.Lock()
	if s.intune.running {
		s.intune.again = true
		s.intune.mu.Unlock()
		return
	}
	s.intune.mu.Unlock()
	if !s.startIntuneSync() {
		// It started in between; make sure it is followed.
		s.intune.mu.Lock()
		s.intune.again = true
		s.intune.mu.Unlock()
	}
}

// runIntuneSync runs one sync and records its outcome.
func (s *Server) runIntuneSync() {
	ctx, cancel := context.WithTimeout(s.bgCtx, intuneSyncTimeout)
	defer cancel()
	warn, err := s.syncIntune(ctx)
	st := s.loadIntuneStatus(ctx)
	if err != nil {
		st.LastSyncError = err.Error()
		s.log.Warn("intune sync", "err", err)
	} else {
		now := s.now()
		st.LastSync, st.LastSyncError = &now, warn
		s.autopilotAutoRegister(ctx)
		s.intuneEnrollProgress(ctx, false)
		s.refreshIntuneManaged(ctx)
	}
	if err := s.st.PutSetting(ctx, keyIntuneStatus, st); err != nil {
		s.log.Warn("intune sync status", "err", err)
	}
}

// syncIntune reads Intune and Autopilot, matches and stores the rows. A
// missing Autopilot permission is a warning: the managed devices are still
// imported.
func (s *Server) syncIntune(ctx context.Context) (warn string, err error) {
	c, err := s.loadIntune(ctx)
	if err != nil {
		return "", err
	}
	cl, err := s.intuneClient(c)
	if err != nil {
		return "", err
	}
	managed, err := cl.ManagedDevices(ctx)
	if err != nil {
		return "", err
	}
	autopilot, err := cl.AutopilotDevices(ctx)
	if intune.Forbidden(err) {
		// Without the permission the Autopilot rows go (the list shows what
		// Intune says now, not stale identities); lastSyncError tells why.
		warn, autopilot = "autopilot: "+intune.PermServiceConfigRead+" not granted", nil
	} else if err != nil {
		return "", err
	}
	// Matching to FleetWarden devices happens when the rows are read.
	rows := intune.Merge(managed, autopilot)
	if err := s.st.ReplaceIntuneDevices(ctx, rows); err != nil {
		return "", err
	}
	s.log.Info("intune sync", "managed", len(managed), "autopilot", len(autopilot), "rows", len(rows))
	return warn, nil
}

// ---- devices ----

func (s *Server) handleIntuneDevices(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.IntuneFilter(q.Get("filter"))
	switch f {
	case "", store.IntuneAll, store.IntuneMatched, store.IntuneOnly, store.IntuneAutopilotOnly:
	default:
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
	// Optional paging (not in the contract of part 1): without limit every
	// row is sent, as before; total is the number of rows before paging.
	// A user with a limited device-group scope sees only the rows matched to
	// a device in scope; rows that exist only in Intune or Autopilot belong to
	// no group and are shown to users with full scope only.
	iq := store.IntuneQuery{Scope: s.scope(r), Filter: f, Search: q.Get("q")}
	for _, p := range []struct {
		name string
		dst  *int
		max  int
	}{{"limit", &iq.Limit, intuneMaxPage}, {"offset", &iq.Offset, 1 << 30}} {
		if v := q.Get(p.name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > p.max {
				apiError(w, http.StatusBadRequest, "bad_request")
				return
			}
			*p.dst = n
		}
	}
	list, total, err := s.st.ListIntuneDevices(r.Context(), iq)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": list, "total": total})
}

// deviceIntuneView is GET /api/v1/devices/{id}/intune: the Intune row when
// the device is in Intune (its fields, inIntune true) and the Autopilot state
// of the device. The hash itself is never sent.
type deviceIntuneView struct {
	*intune.Device
	InIntune bool `json:"inIntune"`
	store.AutopilotState
	LastImport *store.AutopilotImport `json:"lastImport"`
	// Part 3: the MDM state the agent reports and the conflicts.
	deviceMDMView
}

func (s *Server) handleDeviceIntune(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceInScope(w, r)
	if !ok {
		return
	}
	var v deviceIntuneView
	row, err := s.st.IntuneDeviceByFleetID(r.Context(), d.ID)
	switch {
	case err == nil:
		v.Device, v.InIntune = &row, true
	case !errors.Is(err, store.ErrNotFound):
		s.internalError(w, r, err)
		return
	}
	if v.AutopilotState, v.LastImport, err = s.st.DeviceAutopilotState(r.Context(), d.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	if v.deviceMDMView, err = s.deviceMDMView(r.Context(), d.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// intuneSummaries returns the Intune state per device for the device list,
// nil while the module is off.
func (s *Server) intuneSummaries(ctx context.Context, items []store.Device) map[string]store.IntuneSummary {
	if !s.mods.On(modules.Intune) || len(items) == 0 {
		return nil
	}
	ids := make([]string, len(items))
	for i, d := range items {
		ids[i] = d.ID
	}
	m, err := s.st.IntuneSummaries(ctx, ids)
	if err != nil {
		s.log.Warn("intune summaries", "err", err)
		return nil
	}
	return m
}
