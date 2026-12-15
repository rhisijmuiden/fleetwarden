package server

// Microsoft Intune integration (part 2): Windows Autopilot registration.
// The agent reads the hardware hash (see internal/agent/autopilot.go); the
// server posts it to Microsoft as an imported Autopilot identity, polls the
// import every minute until Microsoft finishes it, deletes the imported
// record and syncs. Registered identities get a group tag and user or are
// removed. The hash never appears in a JSON answer, a log line or an audit
// entry; it leaves the server only in the CSV export and in the import. The
// API contract is in docs/intune-contract.md, "Part 2".

import (
	"context"
	"encoding/base64"
	"encoding/csv"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/intune"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	autopilotMaxRegister = 500
	// The contract sets no limit on the export. 10,000 ids fit in the 1 MB
	// request body (about 40 bytes each) and give a CSV of about 40 MB (a
	// hash is about 4 KB), which is still held in memory once.
	autopilotMaxExport     = 10000
	autopilotImportTimeout = 24 * time.Hour
	autopilotMaxHash       = 64 << 10 // a real hash is about 4 KB of base64
	autopilotPumpBatch     = 200
	autopilotPumpTimeout   = 10 * time.Minute
	autopilotMaxTag        = 128
	// autopilotAskEvery is the shortest time between two requests for the
	// hash of one device: reading it takes the agent seconds of WMI work.
	autopilotAskEvery = time.Minute
)

var upnRE = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

func (s *Server) intuneAutopilotRoutes(mux *http.ServeMux) {
	view := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermIntuneView, 0, h) }
	manage := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermIntuneManage, 0, h) }
	register := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermIntuneRegister, 0, h) }
	mux.Handle("POST /api/v1/intune/autopilot/register", register(s.handleAutopilotRegister))
	mux.Handle("GET /api/v1/intune/autopilot/imports", view(s.handleAutopilotImports))
	mux.Handle("POST /api/v1/intune/autopilot/export", register(s.handleAutopilotExport))
	mux.Handle("GET /api/v1/intune/autopilot/group-rules", view(s.handleGetAutopilotRules))
	mux.Handle("PUT /api/v1/intune/autopilot/group-rules", manage(s.handlePutAutopilotRules))
	mux.Handle("POST /api/v1/intune/autopilot/{autopilotId}/properties", register(s.handleAutopilotProperties))
	mux.Handle("DELETE /api/v1/intune/autopilot/{autopilotId}", register(s.handleAutopilotDelete))
	// Not in the contract: asks the agent for a new reading of the hash
	// (message autopilot.request).
	mux.Handle("POST /api/v1/devices/{id}/intune/autopilot-hash", register(s.handleAutopilotCollect))
}

// autopilotGate answers 409 autopilot_disabled while the feature switch is
// off and, when Graph is needed, 409 not_configured without a connection.
func (s *Server) autopilotGate(w http.ResponseWriter, r *http.Request, needGraph bool) (intuneSettings, bool) {
	c, err := s.loadIntune(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return c, false
	}
	if !c.AutopilotRegistration {
		apiError(w, http.StatusConflict, "autopilot_disabled")
		return c, false
	}
	if needGraph && (!c.Enabled || !c.configured()) {
		apiError(w, http.StatusConflict, "not_configured")
		return c, false
	}
	return c, true
}

// cleanGroupTag trims a group tag; false when it is too long or holds
// control characters.
func cleanGroupTag(tag string) (string, bool) {
	tag = strings.TrimSpace(tag)
	if !utf8.ValidString(tag) || utf8.RuneCountInString(tag) > autopilotMaxTag {
		return "", false
	}
	for _, r := range tag {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return tag, true
}

func cleanUPN(u string) (string, bool) {
	u = strings.TrimSpace(u)
	return u, u == "" || (len(u) <= 256 && upnRE.MatchString(u))
}

// uniqueDeviceIDs drops repeated device ids, keeping the order.
func uniqueDeviceIDs(ids []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.ToLower(strings.TrimSpace(id))
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// ---- agent readings ----

// saveAutopilotReading stores the hash reading of an inventory. A hash that
// is not base64 or too large is dropped with a reason.
func (s *Server) saveAutopilotReading(ctx context.Context, deviceID string, in agentproto.AutopilotInfo) error {
	r := store.AutopilotReading{
		Hash: strings.TrimSpace(in.Hash), ProductID: cleanText(in.ProductID, 64), Error: cleanText(in.Error, 300),
		CollectedAt: time.Now().UTC(),
	}
	if t := validTime(in.CollectedAt); t != nil {
		r.CollectedAt = *t
	}
	if r.Hash != "" {
		// DecodeString skips CR and LF; a hash holding them (or other white
		// space) is refused, so the CSV cell stays plain base64.
		if _, err := base64.StdEncoding.DecodeString(r.Hash); err != nil || len(r.Hash) > autopilotMaxHash ||
			strings.ContainsAny(r.Hash, "\r\n\t ") {
			r.Hash, r.Error = "", "the agent sent an invalid hardware hash"
		} else {
			r.Error = ""
		}
	}
	if id := strings.ToLower(strings.TrimSpace(in.EntraDeviceID)); intune.ValidGUID(id) {
		r.EntraDeviceID = id
	}
	return s.st.SaveDeviceAutopilot(ctx, deviceID, r)
}

// autopilotMayAsk reports whether the device may be asked for its hash now,
// at most once per autopilotAskEvery, and if so records the time.
func (s *Server) autopilotMayAsk(deviceID string) bool {
	now := s.now()
	st := &s.intune
	st.mu.Lock()
	defer st.mu.Unlock()
	if t, ok := st.hashAsked[deviceID]; ok && now.Sub(t) < autopilotAskEvery && !now.Before(t) {
		return false
	}
	if st.hashAsked == nil {
		st.hashAsked = map[string]time.Time{}
	}
	if len(st.hashAsked) >= 1000 {
		for id, t := range st.hashAsked {
			if now.Sub(t) >= autopilotAskEvery {
				delete(st.hashAsked, id)
			}
		}
	}
	st.hashAsked[deviceID] = now
	return true
}

// autopilotForgetAsk drops the time of a request that was not sent (the
// device is offline), so asking again once it is online is not refused.
func (s *Server) autopilotForgetAsk(deviceID string) {
	s.intune.mu.Lock()
	delete(s.intune.hashAsked, deviceID)
	s.intune.mu.Unlock()
}

// autopilotAsk asks the agent for its hash unless it was asked less than
// autopilotAskEvery ago; false when it was not sent.
func (s *Server) autopilotAsk(deviceID string) bool {
	if !s.autopilotMayAsk(deviceID) {
		return false
	}
	if !s.hub.send(deviceID, agentproto.TypeAutopilotRequest, struct{}{}) {
		s.autopilotForgetAsk(deviceID)
		return false
	}
	return true
}

func (s *Server) handleAutopilotCollect(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceInScope(w, r)
	if !ok {
		return
	}
	if _, ok := s.autopilotGate(w, r, false); !ok {
		return
	}
	if d.Platform != "windows" {
		apiError(w, http.StatusConflict, "not_windows")
		return
	}
	if !s.autopilotMayAsk(d.ID) {
		apiError(w, http.StatusTooManyRequests, "too_soon")
		return
	}
	if !s.hub.send(d.ID, agentproto.TypeAutopilotRequest, struct{}{}) {
		s.autopilotForgetAsk(d.ID)
		apiError(w, http.StatusConflict, "device_offline")
		return
	}
	s.audit(r, "intune.autopilot.collect", d.Hostname, true, map[string]any{"deviceId": d.ID})
	w.WriteHeader(http.StatusAccepted)
}

// ---- register ----

type autopilotRegisterReq struct {
	DeviceIDs    []string `json:"deviceIds"`
	GroupTag     string   `json:"groupTag"`
	AssignedUser string   `json:"assignedUser"`
}

type autopilotSkip struct {
	DeviceID string `json:"deviceId"`
	Reason   string `json:"reason"` // no_hash, already_registered, not_windows, out_of_scope
}

func (s *Server) handleAutopilotRegister(w http.ResponseWriter, r *http.Request) {
	var req autopilotRegisterReq
	if !decode(w, r, &req) {
		return
	}
	if _, ok := s.autopilotGate(w, r, true); !ok {
		return
	}
	ids := uniqueDeviceIDs(req.DeviceIDs)
	if len(ids) == 0 {
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if len(ids) > autopilotMaxRegister {
		apiError(w, http.StatusBadRequest, "too_many")
		return
	}
	tag, ok := cleanGroupTag(req.GroupTag)
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_group_tag")
		return
	}
	user, ok := cleanUPN(req.AssignedUser)
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_assigned_user")
		return
	}
	cands, err := s.st.AutopilotCandidates(r.Context(), ids)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	byID := make(map[string]store.AutopilotCandidate, len(cands))
	for _, c := range cands {
		byID[c.ID] = c
	}
	u, _ := currentUser(r)
	sc := s.scope(r)
	skipped := []autopilotSkip{}
	var create []store.AutopilotImport
	for _, id := range ids {
		c, ok := byID[id]
		reason := ""
		switch {
		case !ok || !sc.Allows(c.GroupID):
			reason = "out_of_scope"
		case c.Platform != "windows":
			reason = "not_windows"
		case !c.HasHash:
			reason = "no_hash"
			// Ask the agent for the hash, so a second try may work (at most
			// once a minute per device).
			s.autopilotAsk(c.ID)
		case c.InAutopilot || c.Pending:
			reason = "already_registered"
		}
		if reason != "" {
			skipped = append(skipped, autopilotSkip{DeviceID: id, Reason: reason})
			continue
		}
		create = append(create, store.AutopilotImport{DeviceID: c.ID, Serial: strings.TrimSpace(c.Serial), GroupTag: tag,
			AssignedUser: user, CreatedBy: u.Username})
	}
	createIDs := make([]string, len(create))
	for i, p := range create {
		createIDs[i] = p.DeviceID
	}
	if !s.autopilotNoConflict(w, r, sc, "intune.autopilot.register", createIDs) {
		return
	}
	imports, err := s.st.CreateAutopilotImports(r.Context(), create)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "intune.autopilot.register", "intune", true, map[string]any{
		"count": len(imports), "skipped": len(skipped), "groupTag": tag, "assignedUser": user,
	})
	if len(imports) > 0 {
		s.startAutopilotPump()
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"imports": imports, "skipped": skipped})
}

func (s *Server) handleAutopilotImports(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	iq := store.AutopilotImportQuery{Scope: s.scope(r), DeviceID: q.Get("deviceId"), Status: q.Get("status")}
	switch iq.Status {
	case "", store.ImportPending, store.ImportComplete, store.ImportError:
	default:
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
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
	list, total, err := s.st.ListAutopilotImports(r.Context(), iq)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"imports": list, "total": total})
}

// ---- background: send, poll, auto-register ----

// startAutopilotPump sends and polls the pending imports in the background,
// unless that already runs.
func (s *Server) startAutopilotPump() {
	if !s.intune.autopilotBusy.CompareAndSwap(false, true) {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer s.intune.autopilotBusy.Store(false)
		ctx, cancel := context.WithTimeout(s.bgCtx, autopilotPumpTimeout)
		defer cancel()
		s.autopilotPump(ctx)
	}()
}

// autopilotPump posts the imports not sent yet and reads the state of the
// sent ones once. Finished imports (complete or error) get their imported
// record deleted at Microsoft; a completed one starts a sync, so the device
// shows as in Autopilot. Network trouble leaves an import pending for the
// next minute; after 24 hours it ends as error timeout.
func (s *Server) autopilotPump(ctx context.Context) {
	c, err := s.loadIntune(ctx)
	if err != nil || !c.AutopilotRegistration || !c.Enabled || !c.configured() {
		return
	}
	pending, err := s.st.PendingAutopilotImports(ctx, autopilotPumpBatch)
	if err != nil || len(pending) == 0 {
		if err != nil {
			s.log.Warn("autopilot imports", "err", err)
		}
		return
	}
	cl, err := s.intuneClient(c)
	if err != nil {
		s.log.Warn("autopilot imports", "err", err)
		return
	}
	var unsent []string
	for _, p := range pending {
		if p.GraphID == "" {
			unsent = append(unsent, p.DeviceID)
		}
	}
	hashes := map[string]store.AutopilotHash{}
	if len(unsent) > 0 {
		list, err := s.st.DeviceAutopilotHashes(ctx, unsent)
		if err != nil {
			s.log.Warn("autopilot hashes", "err", err)
			return
		}
		for _, h := range list {
			hashes[h.DeviceID] = h
		}
	}
	completed := false
	for _, p := range pending {
		if ctx.Err() != nil {
			return
		}
		if s.now().Sub(p.CreatedAt) > autopilotImportTimeout {
			s.finishImport(ctx, cl, p, store.ImportError, "timeout")
			continue
		}
		if p.GraphID == "" {
			h, ok := hashes[p.DeviceID]
			if !ok {
				s.finishImport(ctx, cl, p, store.ImportError, "bad_hash")
				continue
			}
			// Recorded before the post: when its answer gets lost (timeout,
			// restart) the next round looks the import up by its importId
			// instead of importing the device twice.
			if !p.PostTried {
				if err := s.st.MarkAutopilotImportPosting(ctx, p.ID); err != nil {
					s.log.Warn("autopilot import", "import", p.ID, "err", err)
					continue
				}
			}
			id, err := cl.ImportAutopilot(ctx, intune.AutopilotImport{Serial: p.Serial, Hash: h.Hash, GroupTag: p.GroupTag,
				AssignedUser: p.AssignedUser, ImportID: p.ImportID, MayExist: p.PostTried})
			if err != nil {
				if code := importFailCode(err); code != "" {
					s.finishImport(ctx, cl, p, store.ImportError, code)
				} else {
					s.log.Warn("autopilot import", "import", p.ID, "err", err)
				}
				continue
			}
			if err := s.st.UpdateAutopilotImport(ctx, p.ID, store.ImportPending, id, "", ""); err != nil {
				s.log.Warn("autopilot import", "import", p.ID, "err", err)
			}
			continue // its state is read at the next round
		}
		st, err := cl.AutopilotImportState(ctx, p.GraphID)
		var ge *intune.GraphError
		switch {
		case errors.As(err, &ge) && ge.Status == http.StatusNotFound:
			s.finishImport(ctx, cl, p, store.ImportError, "import_gone")
		case err != nil:
			s.log.Warn("autopilot import state", "import", p.ID, "err", err)
		case st.Status == intune.ImportComplete:
			s.finishImport(ctx, cl, p, store.ImportComplete, "")
			completed = true
		case st.Status == intune.ImportError:
			code := st.ErrorName
			if code == "" && st.ErrorCode != 0 {
				code = strconv.Itoa(st.ErrorCode)
			}
			s.finishImport(ctx, cl, p, store.ImportError, code)
		}
		// unknown, pending, partial: ask again in a minute.
	}
	if completed {
		// A sync that runs right now may have read Autopilot before the
		// import completed: then another one follows it.
		s.queueIntuneSync()
	}
}

// importFailCode is the error code of a failed POST that will not succeed
// on a retry; "" for trouble that may pass (network, 5xx, throttling).
func importFailCode(err error) string {
	if errors.Is(err, intune.ErrBadHash) {
		return "bad_hash"
	}
	if intune.Forbidden(err) {
		return "forbidden"
	}
	var ge *intune.GraphError
	if errors.As(err, &ge) && ge.Status >= 400 && ge.Status < 500 && ge.Status != http.StatusTooManyRequests && ge.Status != http.StatusUnauthorized {
		if ge.Code != "" {
			return ge.Code
		}
		return "http_" + strconv.Itoa(ge.Status)
	}
	return ""
}

// finishImport records the end of an import and deletes its imported record
// at Microsoft.
func (s *Server) finishImport(ctx context.Context, cl *intune.Client, p store.AutopilotImport, status, code string) {
	text := ""
	if status == store.ImportError {
		text = intune.ImportErrorText(code)
	}
	if err := s.st.UpdateAutopilotImport(ctx, p.ID, status, p.GraphID, code, text); err != nil {
		s.log.Warn("autopilot import", "import", p.ID, "err", err)
		return
	}
	if p.GraphID != "" && code != "import_gone" {
		if err := cl.DeleteAutopilotImport(ctx, p.GraphID); err != nil {
			s.log.Warn("autopilot delete imported record", "import", p.ID, "err", err)
		}
	}
	s.log.Info("autopilot import finished", "import", p.ID, "status", status, "code", code)
}

// autopilotAutoRegister registers the devices of groups with auto-register
// on. It runs after every successful sync.
func (s *Server) autopilotAutoRegister(ctx context.Context) {
	c, err := s.loadIntune(ctx)
	if err != nil || !c.AutopilotRegistration {
		return
	}
	cands, err := s.st.AutopilotAutoCandidates(ctx, autopilotMaxRegister)
	if err != nil {
		s.log.Warn("autopilot auto-register", "err", err)
		return
	}
	if len(cands) == 0 {
		return
	}
	create := make([]store.AutopilotImport, len(cands))
	for i, c := range cands {
		create[i] = store.AutopilotImport{DeviceID: c.ID, Serial: strings.TrimSpace(c.Serial), GroupTag: c.GroupTag, CreatedBy: "auto"}
	}
	imports, err := s.st.CreateAutopilotImports(ctx, create)
	if err != nil {
		s.log.Warn("autopilot auto-register", "err", err)
		return
	}
	_ = s.st.Audit(ctx, auditSystem("intune.autopilot.register", "intune", true, map[string]any{"count": len(imports), "automatic": true}))
	s.startAutopilotPump()
}

// ---- change and remove ----

// autopilotPropsReq: a missing field stays as it is; an empty string clears
// it.
type autopilotPropsReq struct {
	GroupTag     *string `json:"groupTag"`
	AssignedUser *string `json:"assignedUser"`
}

// autopilotRow loads the Intune row of the Autopilot identity in the path,
// answering 404 when it is unknown or out of scope and, for a user with a
// limited scope, 409 identifier_conflict when a device outside the scope
// reports its serial number or Entra device ID too.
func (s *Server) autopilotRow(w http.ResponseWriter, r *http.Request, action string) (string, store.AutopilotRow, bool) {
	id := r.PathValue("autopilotId")
	row, err := s.st.IntuneDeviceByAutopilotID(r.Context(), s.scope(r), id)
	if errors.Is(err, store.ErrNotFound) || id == "" {
		apiError(w, http.StatusNotFound, "not_found")
		return id, row, false
	}
	if errors.Is(err, store.ErrIdentifierConflict) {
		s.audit(r, action, row.Serial, false, map[string]any{"autopilotId": id, "error": "identifier_conflict"})
		apiError(w, http.StatusConflict, "identifier_conflict")
		return id, row, false
	}
	if err != nil {
		s.internalError(w, r, err)
		return id, row, false
	}
	return id, row, true
}

// autopilotNoConflict answers 409 identifier_conflict, for a user with a
// limited scope, when a device outside the scope reports the serial number
// or Entra device ID of one of the devices ids too. Users with full scope
// always pass.
func (s *Server) autopilotNoConflict(w http.ResponseWriter, r *http.Request, sc store.Scope, action string, ids []string) bool {
	if sc.All || len(ids) == 0 {
		return true
	}
	clash, err := s.st.AutopilotScopeConflicts(r.Context(), sc, ids)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if len(clash) > 0 {
		s.audit(r, action, "intune", false, map[string]any{"error": "identifier_conflict", "deviceIds": clash})
		apiError(w, http.StatusConflict, "identifier_conflict")
		return false
	}
	return true
}

// graphFailure answers a failed change at Microsoft with 502 and a code. The
// message of a Graph answer is passed on; any other error (network, DNS,
// TLS: a url.Error names hosts and addresses) is logged here and answered
// with a generic message.
func (s *Server) graphFailure(w http.ResponseWriter, r *http.Request, err error) {
	s.graphFailurePerm(w, r, err, intune.PermServiceConfigWrite)
}

// graphFailurePerm is graphFailure for a call that needs permission perm.
func (s *Server) graphFailurePerm(w http.ResponseWriter, r *http.Request, err error, perm string) {
	code, msg := "graph_error", ""
	var ge *intune.GraphError
	switch {
	case intune.Forbidden(err):
		code, msg = "graph_forbidden", "The app registration lacks the permission "+perm+"."
	case errors.As(err, &ge):
		msg = ge.Error()
	default:
		s.log.Warn("microsoft graph unreachable", "method", r.Method, "path", r.URL.Path, "err", err)
		msg = "could not reach Microsoft Graph"
	}
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": code, "message": msg})
}

func (s *Server) handleAutopilotProperties(w http.ResponseWriter, r *http.Request) {
	var req autopilotPropsReq
	if !decode(w, r, &req) {
		return
	}
	c, ok := s.autopilotGate(w, r, true)
	if !ok {
		return
	}
	if req.GroupTag == nil && req.AssignedUser == nil {
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
	var tag, user *string
	if req.GroupTag != nil {
		v, ok := cleanGroupTag(*req.GroupTag)
		if !ok {
			apiError(w, http.StatusBadRequest, "invalid_group_tag")
			return
		}
		tag = &v
	}
	if req.AssignedUser != nil {
		v, ok := cleanUPN(*req.AssignedUser)
		if !ok {
			apiError(w, http.StatusBadRequest, "invalid_assigned_user")
			return
		}
		user = &v
	}
	details := map[string]any{"autopilotId": r.PathValue("autopilotId")}
	if tag != nil {
		details["groupTag"] = *tag
	}
	if user != nil {
		details["assignedUser"] = *user
	}
	id, row, ok := s.autopilotRow(w, r, "intune.autopilot.properties")
	if !ok {
		return
	}
	cl, err := s.intuneClient(c)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if err := cl.UpdateAutopilotProperties(ctx, id, tag, user); err != nil {
		s.audit(r, "intune.autopilot.properties", row.Serial, false, details)
		s.graphFailure(w, r, err)
		return
	}
	if err := s.st.SetAutopilotProperties(r.Context(), id, tag, user); err != nil {
		s.internalError(w, r, err)
		return
	}
	details["previousGroupTag"], details["previousAssignedUser"] = row.GroupTag, row.AssignedUser
	s.audit(r, "intune.autopilot.properties", row.Serial, true, details)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAutopilotDelete(w http.ResponseWriter, r *http.Request) {
	c, ok := s.autopilotGate(w, r, true)
	if !ok {
		return
	}
	id, row, ok := s.autopilotRow(w, r, "intune.autopilot.delete")
	if !ok {
		return
	}
	cl, err := s.intuneClient(c)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if err := cl.DeleteAutopilotDevice(ctx, id); err != nil {
		s.audit(r, "intune.autopilot.delete", row.Serial, false, map[string]any{"autopilotId": id})
		s.graphFailure(w, r, err)
		return
	}
	if err := s.st.ForgetAutopilotIdentity(r.Context(), id); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "intune.autopilot.delete", row.Serial, true, map[string]any{"autopilotId": id, "groupTag": row.GroupTag})
	w.WriteHeader(http.StatusNoContent)
}

// ---- CSV export ----

type autopilotExportReq struct {
	DeviceIDs []string `json:"deviceIds"`
	GroupTag  string   `json:"groupTag"`
}

// handleAutopilotExport writes the hashes of the devices in scope in the CSV
// format of Microsoft's Autopilot import. Devices without a hash are left
// out.
func (s *Server) handleAutopilotExport(w http.ResponseWriter, r *http.Request) {
	var req autopilotExportReq
	if !decode(w, r, &req) {
		return
	}
	if _, ok := s.autopilotGate(w, r, false); !ok {
		return
	}
	ids := uniqueDeviceIDs(req.DeviceIDs)
	if len(ids) == 0 {
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if len(ids) > autopilotMaxExport {
		apiError(w, http.StatusBadRequest, "too_many")
		return
	}
	tag, ok := cleanGroupTag(req.GroupTag)
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_group_tag")
		return
	}
	cands, err := s.st.AutopilotCandidates(r.Context(), ids)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	sc := s.scope(r)
	allowed := make([]string, 0, len(cands))
	inScope := map[string]bool{}
	for _, c := range cands {
		if sc.Allows(c.GroupID) {
			inScope[c.ID] = true
		}
	}
	for _, id := range ids { // keep the order of the request
		if inScope[id] {
			allowed = append(allowed, id)
		}
	}
	if !s.autopilotNoConflict(w, r, sc, "intune.autopilot.export", allowed) {
		return
	}
	hashes, err := s.st.DeviceAutopilotHashes(r.Context(), allowed)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "intune.autopilot.export", "intune", true, map[string]any{"count": len(hashes), "requested": len(ids), "groupTag": tag})
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="autopilot-hashes.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	_ = cw.Write([]string{"Device Serial Number", "Windows Product ID", "Hardware Hash", "Group Tag", "Assigned User"})
	tagCell := autopilotCSVCell(tag)
	for _, h := range hashes {
		// The hash is written as is, unlike the other cells: Microsoft must
		// read it byte for byte, and an apostrophe in front breaks the
		// import. It may start with "+" (base64), but it is checked to be
		// base64 when the agent reports it (saveAutopilotReading), and
		// base64 (A-Z a-z 0-9 + / =) has no parentheses, quotes, "!" or "|":
		// no function call or DDE link can be written with it, so a
		// spreadsheet shows at worst an error value, never runs anything.
		_ = cw.Write([]string{autopilotCSVCell(strings.TrimSpace(h.Serial)), autopilotCSVCell(h.ProductID), h.Hash, tagCell, ""})
	}
	cw.Flush()
}

// autopilotCSVCell guards a CSV value against formula injection (OWASP "CSV
// Injection"): a value starting with =, +, -, @, tab or carriage return is
// read as a formula by Excel and LibreOffice, so it gets an apostrophe in
// front, which the spreadsheet shows as text. encoding/csv adds the quotes
// a value with a comma, quote or line break needs.
//
// The file is meant for Microsoft's Autopilot import, which reads every
// cell as text, so the apostrophe would become part of the serial number
// there. A value starting with + or - that holds only letters, digits and
// "-_. " is therefore left as it is: without parentheses, quotes, "!", "|"
// or "=" no function call, DDE link or cross-sheet reference can be written,
// so a spreadsheet shows at worst a number or an error value. A value
// starting with =, @, tab or CR is always escaped.
func autopilotCSVCell(v string) string {
	if v == "" {
		return v
	}
	switch v[0] {
	case '=', '@', '\t', '\r':
		return "'" + v
	case '+', '-':
		if !csvPlain(v[1:]) {
			return "'" + v
		}
	}
	return v
}

// csvPlain reports whether v holds only A-Z, a-z, 0-9, "-", "_", "." and
// spaces.
func csvPlain(v string) bool {
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == ' ') {
			return false
		}
	}
	return true
}

// ---- group rules ----

type autopilotRulesBody struct {
	Rules []store.AutopilotGroupRule `json:"rules"`
}

func (s *Server) handleGetAutopilotRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.st.AutopilotGroupRules(r.Context(), s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, autopilotRulesBody{Rules: rules})
}

func (s *Server) handlePutAutopilotRules(w http.ResponseWriter, r *http.Request) {
	var req autopilotRulesBody
	if !decode(w, r, &req) {
		return
	}
	if _, ok := s.autopilotGate(w, r, false); !ok {
		return
	}
	sc := s.scope(r)
	seen := map[int64]bool{}
	for i, rule := range req.Rules {
		tag, ok := cleanGroupTag(rule.GroupTag)
		if !ok {
			apiError(w, http.StatusBadRequest, "invalid_group_tag")
			return
		}
		req.Rules[i].GroupTag = tag
		if seen[rule.GroupID] || !sc.Allows(rule.GroupID) {
			apiError(w, http.StatusBadRequest, "invalid_group")
			return
		}
		seen[rule.GroupID] = true
		if _, err := s.st.GroupByID(r.Context(), rule.GroupID); errors.Is(err, store.ErrNotFound) {
			apiError(w, http.StatusBadRequest, "invalid_group")
			return
		} else if err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if req.Rules == nil {
		req.Rules = []store.AutopilotGroupRule{}
	}
	if err := s.st.ReplaceAutopilotGroupRules(r.Context(), sc, req.Rules); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "intune.autopilot.rules", "intune", true, map[string]any{"rules": req.Rules})
	s.handleGetAutopilotRules(w, r)
}
