package server

// Device management: the BIOS of Dell, HP and Lenovo business devices.
// Agents report the management interface, the password state and the BIOS
// settings; FleetWarden sets, changes and removes the BIOS administrator
// password by hand or by the policy of the device group (none, unique per
// device, one shared password, or open).
//
// Passwords are sealed with the server's secret key before they are stored
// and are only opened to send them to the device in a BIOS action, or to
// show one to a user with the bios.passwords permission (written to the
// audit log). A new password is stored before it is sent, so a lost answer
// never loses the password the BIOS has.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// biosPasswordRE matches what agents accept: letters, digits and a few
// symbols every vendor and a US BIOS keyboard take. Never commas,
// semicolons or colons (they separate fields in the Lenovo interface).
var biosPasswordRE = regexp.MustCompile(`^[A-Za-z0-9!#$%*+\-.=?@_]{4,32}$`)

// biosAlphabet is what generated passwords use: lower case letters and
// digits that cannot be mixed up (no 0/o, 1/l/i) and letters that sit in
// the same place on QWERTY, QWERTZ and AZERTY keyboards (no a, q, w, y, z,
// m), so a technician types them right at the BIOS prompt. Twelve
// characters fit the oldest Lenovo limit and give about 55 bits.
const biosAlphabet = "bcdefghjknprstuvx23456789"

const biosPasswordLen = 12

func generateBIOSPassword() (string, error) {
	b := make([]byte, biosPasswordLen)
	n := big.NewInt(int64(len(biosAlphabet)))
	for i := range b {
		v, err := rand.Int(rand.Reader, n)
		if err != nil {
			return "", err
		}
		b[i] = biosAlphabet[v.Int64()]
	}
	return string(b), nil
}

const (
	maxBIOSSettings  = 1000
	biosPolicyRetry  = 24 * time.Hour
	biosPolicyBatch  = 50
	biosActionLock   = "lock"
	biosActionRotate = "rotate"
	biosActionUnlock = "unlock"
	biosActionTake   = "takeover"
)

// cleanBIOS bounds every field of a report.
func cleanBIOS(in agentproto.BIOSReport) agentproto.BIOSReport {
	out := agentproto.BIOSReport{CollectedAt: in.CollectedAt, Errors: cleanStrings(in.Errors, 20, 500), Settings: []agentproto.BIOSSetting{}}
	switch in.Vendor {
	case "dell", "hp", "lenovo":
		out.Vendor = in.Vendor
	}
	switch in.Interface {
	case agentproto.BIOSInterfaceDell, agentproto.BIOSInterfaceHP, agentproto.BIOSInterfaceLenovo, agentproto.BIOSInterfaceSysfs:
		out.Interface = in.Interface
		out.PendingReboot = in.PendingReboot
		out.AdminPassword, out.PowerOnPassword, out.CanSetFirst = in.AdminPassword, in.PowerOnPassword, in.CanSetFirst
		out.PasswordMinLength = min(max(in.PasswordMinLength, 0), 256)
		out.PasswordMaxLength = min(max(in.PasswordMaxLength, 0), 256)
	}
	for _, st := range in.Settings {
		if len(out.Settings) >= maxBIOSSettings {
			break
		}
		name := cleanText(st.Name, 200)
		if name == "" {
			continue
		}
		out.Settings = append(out.Settings, agentproto.BIOSSetting{Name: name, Value: cleanText(st.Value, 500),
			Options: cleanStrings(st.Options, 64, 200), ReadOnly: st.ReadOnly})
	}
	return out
}

func (s *Server) handleBIOSReportMsg(ctx context.Context, c *agentConn, e *agentproto.Envelope) error {
	var rep agentproto.BIOSReport
	if err := e.Decode(&rep); err != nil {
		return err
	}
	clean := cleanBIOS(rep)
	at := validTime(clean.CollectedAt)
	if at == nil {
		now := s.now().UTC()
		at = &now
	}
	clean.CollectedAt = *at
	raw, err := json.Marshal(clean)
	if err != nil {
		return err
	}
	return s.st.SaveBIOS(ctx, store.BIOSUpdate{DeviceID: c.deviceID, CollectedAt: *at, Vendor: clean.Vendor, Interface: clean.Interface,
		Admin: clean.AdminPassword, PowerOn: clean.PowerOnPassword, CanSetFirst: clean.CanSetFirst, Settings: len(clean.Settings), Report: raw})
}

func (s *Server) handleBIOSActionStatusMsg(ctx context.Context, c *agentConn, e *agentproto.Envelope) error {
	var st agentproto.BIOSActionStatus
	if err := e.Decode(&st); err != nil {
		return err
	}
	code := cleanBIOSCode(st.Code)
	switch st.State {
	case agentproto.BIOSActionRunning:
		_, err := s.st.StartBIOSAction(ctx, c.deviceID, st.ID)
		return err
	case agentproto.BIOSActionCompleted, agentproto.BIOSActionFailed:
	default:
		return errors.New("unknown bios action state")
	}
	ok := st.State == agentproto.BIOSActionCompleted
	var err error
	var results json.RawMessage
	if len(st.Results) > 0 {
		if results, err = json.Marshal(cleanBIOSResults(st.Results)); err != nil {
			return err
		}
	}
	a, done, err := s.st.FinishBIOSAction(ctx, c.deviceID, st.ID, ok, code, cleanText(st.Message, 500), results)
	if err != nil || !done {
		return err
	}
	s.log.Info("bios action finished", "device", c.deviceID, "action", a.Action, "state", a.State, "code", code)
	_ = s.st.Audit(context.WithoutCancel(ctx), auditSystem("bios."+a.Action, c.deviceID, ok,
		map[string]any{"action": a.ID, "trigger": a.Trigger, "code": code, "message": a.Message}))
	return nil
}

// openSealed opens a stored password by its ID.
func (s *Server) openBIOSPassword(ctx context.Context, id *int64) (string, error) {
	if id == nil {
		return "", nil
	}
	if s.box == nil {
		return "", errNoSecrets
	}
	p, err := s.st.BIOSPasswordByID(ctx, *id)
	if err != nil {
		return "", err
	}
	return s.box.Open(p.Password())
}

// sendBIOSAction sends an action to its device with the passwords opened.
// It reports whether the device was online.
func (s *Server) sendBIOSAction(ctx context.Context, a store.BIOSAction) bool {
	if !s.hub.online(a.DeviceID) {
		return false
	}
	cur, err := s.openBIOSPassword(ctx, a.CurrentPasswordID)
	if err != nil {
		s.log.Warn("bios action password", "action", a.ID, "err", err)
		return false
	}
	msg := agentproto.BIOSAction{ID: a.ID, Current: cur}
	switch a.Action {
	case biosActionSettings:
		msg.Action = agentproto.BIOSSetSettings
		if err := json.Unmarshal(a.Settings, &msg.Settings); err != nil || len(msg.Settings) == 0 {
			s.log.Warn("bios action settings", "action", a.ID, "err", err)
			return false
		}
	case biosActionUnlock:
		msg.Action = agentproto.BIOSClearPassword
	default:
		msg.Action = agentproto.BIOSSetPassword
		if msg.New, err = s.openBIOSPassword(ctx, a.NewPasswordID); err != nil {
			s.log.Warn("bios action password", "action", a.ID, "err", err)
			return false
		}
	}
	if !s.hub.send(a.DeviceID, agentproto.TypeBIOSAction, msg) {
		return false
	}
	if err := s.st.MarkBIOSActionSent(ctx, a.ID); err != nil {
		s.log.Warn("bios action sent", "action", a.ID, "err", err)
	}
	return true
}

// biosOnConnect sends the actions that waited for the device.
func (s *Server) biosOnConnect(ctx context.Context, deviceID string) {
	list, err := s.st.OpenBIOSActions(ctx, deviceID)
	if err != nil {
		return
	}
	for _, a := range list {
		s.sendBIOSAction(ctx, a)
	}
}

func (s *Server) biosTick(ctx context.Context) {
	if err := s.st.ExpireBIOSActions(ctx); err != nil {
		s.log.Warn("bios actions", "err", err)
	}
	started, err := s.applyBIOSPolicies(ctx)
	if err != nil {
		s.log.Warn("bios policies", "err", err)
	}
	if err := s.applyBIOSSettings(ctx, biosPolicyBatch-started); err != nil {
		s.log.Warn("bios settings", "err", err)
	}
}

// biosPolicyAction decides what a group's policy asks of one device: an
// action and the source of the new password, or "" when it is in line or
// cannot be helped automatically (a password FleetWarden does not know, a
// Lenovo without a first password).
func biosPolicyAction(d store.BIOSPolicyDevice, now time.Time) (action, source string) {
	if d.Admin == nil || d.HasPending {
		return "", ""
	}
	locked := *d.Admin
	switch d.Mode {
	case "unique":
		switch {
		case !locked && d.CanSetFirst:
			return biosActionLock, "unique"
		case locked && d.HasActive && d.ActiveSource != "unique":
			return biosActionRotate, "unique"
		case locked && d.HasActive && d.RotateDays > 0 && d.ActiveActivated != nil &&
			now.Sub(*d.ActiveActivated) >= time.Duration(d.RotateDays)*24*time.Hour:
			return biosActionRotate, "unique"
		}
	case "shared":
		switch {
		case !locked && d.CanSetFirst:
			return biosActionLock, "shared"
		case locked && d.HasActive && (d.ActiveSource != "shared" || d.ActiveSharedVer != d.SharedVer):
			return biosActionRotate, "shared"
		}
	case "open":
		if locked && d.HasActive {
			return biosActionUnlock, ""
		}
	}
	return "", ""
}

// applyBIOSPolicies starts the actions group policies ask for, on devices
// that are online, a batch at a time. A device whose last policy action
// failed waits a day before the next try.
func (s *Server) applyBIOSPolicies(ctx context.Context) (int, error) {
	list, err := s.st.BIOSPolicyDevices(ctx)
	if err != nil {
		return 0, err
	}
	now := s.now()
	started := 0
	policies := map[int64]store.BIOSPolicy{}
	for _, d := range list {
		if started >= biosPolicyBatch {
			break
		}
		if d.LastPolicyFailed != nil && now.Sub(*d.LastPolicyFailed) < biosPolicyRetry {
			continue
		}
		action, source := biosPolicyAction(d, now)
		if action == "" || !s.hub.online(d.DeviceID) {
			continue
		}
		c := store.BIOSActionCreate{DeviceID: d.DeviceID, Action: action, Trigger: "policy", RequestedBy: "policy"}
		if source != "" {
			p, ok := policies[d.GroupID]
			if !ok {
				if p, err = s.st.BIOSPolicyOf(ctx, d.GroupID); err != nil {
					return started, err
				}
				policies[d.GroupID] = p
			}
			if c.New, err = s.newBIOSPassword(source, p); err != nil {
				s.log.Warn("bios policy", "device", d.DeviceID, "err", err)
				continue
			}
		}
		a, err := s.st.CreateBIOSAction(ctx, c)
		if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return started, err
		}
		started++
		s.sendBIOSAction(ctx, a)
		_ = s.st.Audit(ctx, auditSystem("bios."+action, d.Hostname, true, map[string]any{"action": a.ID, "trigger": "policy"}))
	}
	return started, nil
}

// newBIOSPassword makes the password an action sets: a fresh one for
// unique, the group's for shared.
func (s *Server) newBIOSPassword(source string, p store.BIOSPolicy) (*store.NewBIOSPassword, error) {
	if s.box == nil {
		return nil, errNoSecrets
	}
	if source == "shared" {
		if p.SharedSealed() == "" {
			return nil, errors.New("group has no shared password")
		}
		// Sealed again, so each stored row stands on its own.
		pw, err := s.box.Open(p.SharedSealed())
		if err != nil {
			return nil, err
		}
		sealed, err := s.box.Seal(pw)
		if err != nil {
			return nil, err
		}
		return &store.NewBIOSPassword{Sealed: sealed, Source: "shared", SharedVersion: p.SharedVersion}, nil
	}
	pw, err := generateBIOSPassword()
	if err != nil {
		return nil, err
	}
	sealed, err := s.box.Seal(pw)
	if err != nil {
		return nil, err
	}
	return &store.NewBIOSPassword{Sealed: sealed, Source: "unique"}, nil
}

// ---- API ----

func (s *Server) biosRoutes(mux *http.ServeMux) {
	view := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermDevicesView, 0, h) }
	refresh := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermDevicesManage, 0, h) }
	manage := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermBIOSManage, 0, h) }
	passwords := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermBIOSPasswords, 0, h) }

	mux.Handle("GET /api/v1/bios/summary", view(s.handleBIOSSummary))
	mux.Handle("GET /api/v1/bios/devices", view(s.handleBIOSDevices))
	mux.Handle("GET /api/v1/bios/policies", view(s.handleBIOSPolicies))
	mux.Handle("PUT /api/v1/bios/policies/{id}", manage(s.handleSaveBIOSPolicy))
	mux.Handle("GET /api/v1/bios/settings/{id}", view(s.handleBIOSSettings))
	mux.Handle("PUT /api/v1/bios/settings/{id}", manage(s.handleSaveBIOSSettings))
	mux.Handle("GET /api/v1/bios/passwords", passwords(s.handleListBIOSPasswords))
	mux.Handle("POST /api/v1/bios/passwords/{id}/reveal", passwords(s.handleRevealBIOSPassword))
	mux.Handle("GET /api/v1/devices/{id}/bios", view(s.handleDeviceBIOS))
	mux.Handle("POST /api/v1/devices/{id}/bios/refresh", refresh(s.handleBIOSRefresh))
	mux.Handle("POST /api/v1/devices/{id}/bios/actions", manage(s.handleBIOSAction))
}

func canSeeBIOSPasswords(r *http.Request) bool {
	u, _ := currentUser(r)
	return auth.Role(u.Role).Has(auth.PermBIOSPasswords)
}

func (s *Server) handleBIOSSummary(w http.ResponseWriter, r *http.Request) {
	st, err := s.st.BIOSStats(r.Context(), s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

var biosFilters = []string{"", "unreported", "unsupported", "open", "known", "unknown", "locked", "manageable", "failed"}

func (s *Server) handleBIOSDevices(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bq := store.BIOSQuery{Scope: s.scope(r), Search: cleanText(q.Get("search"), 100), Filter: q.Get("filter")}
	bq.GroupID, _ = strconv.ParseInt(q.Get("group"), 10, 64)
	ok := false
	for _, f := range biosFilters {
		ok = ok || f == bq.Filter
	}
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_filter")
		return
	}
	list, err := s.st.ListBIOS(r.Context(), bq)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleBIOSPolicies(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListBIOSPolicies(r.Context(), s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type biosPolicyReq struct {
	Mode       string `json:"mode"`
	RotateDays int    `json:"rotateDays"`
	// SharedPassword replaces the group's shared password when not empty.
	SharedPassword string `json:"sharedPassword"`
}

func (s *Server) handleSaveBIOSPolicy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !s.scope(r).Allows(id) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	var req biosPolicyReq
	if !decode(w, r, &req) {
		return
	}
	switch req.Mode {
	case "none", "unique", "shared", "open":
	default:
		apiError(w, http.StatusBadRequest, "invalid_mode")
		return
	}
	if req.RotateDays < 0 || req.RotateDays > 3650 {
		apiError(w, http.StatusBadRequest, "invalid_rotate_days")
		return
	}
	cur, err := s.st.BIOSPolicyOf(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var sealed *string
	if req.SharedPassword != "" {
		// A group password is shared by many devices: at least 8 characters.
		if !biosPasswordRE.MatchString(req.SharedPassword) {
			apiError(w, http.StatusBadRequest, "invalid_bios_password")
			return
		}
		if len(req.SharedPassword) < 8 {
			apiError(w, http.StatusBadRequest, "shared_password_short")
			return
		}
		if s.box == nil {
			s.internalError(w, r, errNoSecrets)
			return
		}
		v, err := s.box.Seal(req.SharedPassword)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		sealed = &v
	}
	if req.Mode == "shared" && sealed == nil && !cur.HasShared {
		apiError(w, http.StatusBadRequest, "shared_password_required")
		return
	}
	u, _ := currentUser(r)
	if err := s.st.SaveBIOSPolicy(r.Context(), id, req.Mode, req.RotateDays, sealed, u.Username); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "bios.policy", cur.GroupName, true, map[string]any{"mode": req.Mode, "rotateDays": req.RotateDays,
		"sharedPasswordChanged": sealed != nil})
	p, err := s.st.BIOSPolicyOf(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

type deviceBIOSView struct {
	Reported     bool                 `json:"reported"`
	CollectedAt  *time.Time           `json:"collectedAt"`
	ReceivedAt   *time.Time           `json:"receivedAt"`
	Report       json.RawMessage      `json:"report"`
	Policy       store.BIOSPolicy     `json:"policy"`
	HasActive    bool                 `json:"hasActivePassword"`
	CanPasswords bool                 `json:"canPasswords"`
	Passwords    []store.BIOSPassword `json:"passwords"`
	Actions      []store.BIOSAction   `json:"actions"`
	// Settings compares the device with its group's BIOS settings.
	Settings []biosSettingState `json:"settings"`
}

func (s *Server) handleDeviceBIOS(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceInScope(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	out := deviceBIOSView{CanPasswords: canSeeBIOSPasswords(r), Passwords: []store.BIOSPassword{}, Report: json.RawMessage("null")}
	db, err := s.st.DeviceBIOS(ctx, d.ID)
	switch {
	case err == nil:
		out.Reported, out.CollectedAt, out.ReceivedAt, out.Report = true, &db.CollectedAt, &db.ReceivedAt, db.Report
	case !errors.Is(err, store.ErrNotFound):
		s.internalError(w, r, err)
		return
	}
	if out.Policy, err = s.st.BIOSPolicyOf(ctx, d.GroupID); err != nil {
		s.internalError(w, r, err)
		return
	}
	_, err = s.st.ActiveBIOSPassword(ctx, d.ID)
	switch {
	case err == nil:
		out.HasActive = true
	case !errors.Is(err, store.ErrNotFound):
		s.internalError(w, r, err)
		return
	}
	if out.CanPasswords {
		if out.Passwords, err = s.st.ListBIOSPasswords(ctx, store.BIOSPasswordQuery{Scope: s.scope(r), DeviceID: d.ID}); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if out.Actions, err = s.st.ListBIOSActions(ctx, d.ID, 20); err != nil {
		s.internalError(w, r, err)
		return
	}
	out.Settings = []biosSettingState{}
	if out.Reported {
		rules, err := s.st.BIOSSettingRules(ctx, d.GroupID)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out.Settings = biosCompare(decodeBIOSReport(db.Report), rules)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleBIOSRefresh(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceInScope(w, r)
	if !ok {
		return
	}
	if !s.hub.send(d.ID, agentproto.TypeBIOSRequest, struct{}{}) {
		apiError(w, http.StatusConflict, "device_offline")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

type biosActionReq struct {
	Action string `json:"action"`
	// Password is the password the BIOS has now (takeover).
	Password string `json:"password"`
}

func (s *Server) handleBIOSAction(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceInScope(w, r)
	if !ok {
		return
	}
	var req biosActionReq
	if !decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	db, err := s.st.DeviceBIOS(ctx, d.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && db.Interface == "") {
		apiError(w, http.StatusBadRequest, "not_supported")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if s.box == nil {
		s.internalError(w, r, errNoSecrets)
		return
	}
	pol, err := s.st.BIOSPolicyOf(ctx, d.GroupID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// The password a lock, rotate or takeover sets follows the group: its
	// shared password, otherwise a unique one.
	source := "unique"
	if pol.Mode == "shared" && pol.HasShared {
		source = "shared"
	}
	u, _ := currentUser(r)
	c := store.BIOSActionCreate{DeviceID: d.ID, Action: req.Action, Trigger: "manual", RequestedBy: u.Username}
	switch req.Action {
	case biosActionLock:
		if db.Admin == nil {
			apiError(w, http.StatusConflict, "state_unknown")
			return
		}
		if *db.Admin {
			apiError(w, http.StatusConflict, "already_locked")
			return
		}
		if !db.CanSetFirst {
			apiError(w, http.StatusBadRequest, "first_password_manual")
			return
		}
	case biosActionRotate:
		if source == "shared" {
			if a, err := s.st.ActiveBIOSPassword(ctx, d.ID); err == nil && a.Source == "shared" && a.SharedVersion == pol.SharedVersion {
				// The group's password is on it already; change the
				// group's password to change it.
				apiError(w, http.StatusConflict, "shared_current")
				return
			}
		}
	case biosActionUnlock:
		source = ""
	case biosActionSettings:
		source = ""
		_, aerr := s.st.ActiveBIOSPassword(ctx, d.ID)
		if aerr != nil && !errors.Is(aerr, store.ErrNotFound) {
			s.internalError(w, r, aerr)
			return
		}
		changes, code, err := s.biosSettingsChanges(ctx, d.GroupID, db, aerr == nil)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if code != "" {
			apiError(w, http.StatusConflict, code)
			return
		}
		if c.Settings, err = json.Marshal(changes); err != nil {
			s.internalError(w, r, err)
			return
		}
	case biosActionTake:
		if !biosPasswordRE.MatchString(req.Password) {
			apiError(w, http.StatusBadRequest, "invalid_bios_password")
			return
		}
		sealed, err := s.box.Seal(req.Password)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		// Recording the group's password without asking the device is for
		// users who may see it anyway; others get a real takeover, so the
		// answer tells nothing about the group's password.
		if source == "shared" && canSeeBIOSPasswords(r) {
			if shared, err := s.box.Open(pol.SharedSealed()); err == nil && shared == req.Password {
				// The device has the group's password already: record it.
				if _, err := s.st.ClaimBIOSPassword(ctx, d.ID, store.NewBIOSPassword{Sealed: sealed, Source: "shared",
					SharedVersion: pol.SharedVersion}); err != nil {
					s.internalError(w, r, err)
					return
				}
				s.audit(r, "bios.takeover", d.Hostname, true, map[string]any{"claimed": true})
				writeJSON(w, http.StatusOK, map[string]bool{"claimed": true})
				return
			}
		}
		c.Entered = &store.NewBIOSPassword{Sealed: sealed, Source: "entered"}
	default:
		apiError(w, http.StatusBadRequest, "invalid_bios_action")
		return
	}
	if source != "" {
		if c.New, err = s.newBIOSPassword(source, pol); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	a, err := s.st.CreateBIOSAction(ctx, c)
	switch {
	case errors.Is(err, store.ErrConflict):
		apiError(w, http.StatusConflict, "action_open")
		return
	case errors.Is(err, store.ErrNotFound):
		apiError(w, http.StatusConflict, "no_password")
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	// Offline devices get it when they connect.
	s.sendBIOSAction(ctx, a)
	s.audit(r, "bios."+req.Action, d.Hostname, true, map[string]any{"action": a.ID})
	writeJSON(w, http.StatusAccepted, a)
}

func (s *Server) handleListBIOSPasswords(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListBIOSPasswords(r.Context(), store.BIOSPasswordQuery{Scope: s.scope(r), Search: cleanText(r.URL.Query().Get("search"), 100),
		Current: r.URL.Query().Get("all") != "1"})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleRevealBIOSPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	var req revealReq
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	p, err := s.st.BIOSPasswordByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !p.InScope(s.scope(r))) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if s.box == nil {
		s.internalError(w, r, errNoSecrets)
		return
	}
	pw, err := s.box.Open(p.Password())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	u, _ := currentUser(r)
	if err := s.st.MarkBIOSPasswordRevealed(r.Context(), p.ID, u.Username); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "bios.password.reveal", p.Hostname, true, map[string]any{"password": p.ID, "state": p.State,
		"reason": cleanText(req.Reason, 300)})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"password": pw})
}
