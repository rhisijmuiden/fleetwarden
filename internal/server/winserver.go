package server

// Windows Server management: the roles and features of every Windows
// Server, a pending restart, installing and removing roles and features,
// and services the agent watches (and restarts) with an alert when one is
// down. Devices count as a server when Windows says so (ProductType 2 or 3,
// stored as kind "server").

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

var errNotServer = errors.New("not a Windows Server")

func isWindowsServer(d store.Device) bool { return d.Platform == "windows" && d.Kind == "server" }

// cleanServerReport bounds every field of a report.
func cleanServerReport(in agentproto.ServerReport) agentproto.ServerReport {
	out := agentproto.ServerReport{CollectedAt: in.CollectedAt, PendingReboot: in.PendingReboot,
		Features: []agentproto.ServerFeature{}, Services: []agentproto.WatchedServiceState{}, Errors: cleanStrings(in.Errors, 20, 500)}
	for _, r := range in.PendingReasons {
		switch r {
		case "cbs", "windows-update", "file-rename", "computer-rename":
			if !slices.Contains(out.PendingReasons, r) {
				out.PendingReasons = append(out.PendingReasons, r)
			}
		}
	}
	for _, f := range in.Features {
		if len(out.Features) >= agentproto.MaxServerFeatures {
			break
		}
		if !agentproto.ValidFeatureName(f.Name) {
			continue
		}
		cf := agentproto.ServerFeature{Name: f.Name, DisplayName: cleanText(f.DisplayName, 200), Type: f.Type, Depth: min(max(f.Depth, 1), 5),
			State: f.State}
		if agentproto.ValidFeatureName(f.Parent) {
			cf.Parent = f.Parent
		}
		switch cf.Type {
		case "role", "role-service", "feature":
		default:
			cf.Type = "feature"
		}
		switch cf.State {
		case "installed", "available", "removed", "install-pending", "uninstall-pending":
		default:
			cf.State = "available"
		}
		if cf.DisplayName == "" {
			cf.DisplayName = cf.Name
		}
		out.Features = append(out.Features, cf)
	}
	for _, s := range in.Services {
		if len(out.Services) >= agentproto.MaxWatched {
			break
		}
		name := cleanText(s.Name, 256)
		if name == "" {
			continue
		}
		out.Services = append(out.Services, agentproto.WatchedServiceState{Name: name, DisplayName: cleanText(s.DisplayName, 256),
			State: cleanServiceState(s.State), StartType: cleanText(s.StartType, 30)})
	}
	return out
}

func cleanServiceState(s string) string {
	switch s {
	case "running", "stopped", "starting", "stopping", "paused", "failed", agentproto.ServiceEventMissing:
		return s
	}
	return "stopped"
}

// installedRoles returns the display names of the installed roles and the
// number of installed roles, role services and features.
func installedRoles(r agentproto.ServerReport) ([]string, int) {
	roles := []string{}
	n := 0
	for _, f := range r.Features {
		if f.State != "installed" && f.State != "install-pending" {
			continue
		}
		n++
		if f.Type == "role" {
			roles = append(roles, f.DisplayName)
		}
	}
	return roles, n
}

func (s *Server) handleServerReportMsg(ctx context.Context, c *agentConn, e *agentproto.Envelope) error {
	var rep agentproto.ServerReport
	if err := e.Decode(&rep); err != nil {
		return err
	}
	clean := cleanServerReport(rep)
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
	roles, n := installedRoles(clean)
	u := store.ServerReportUpdate{DeviceID: c.deviceID, CollectedAt: *at, Roles: roles, Features: n, PendingReboot: clean.PendingReboot, Report: raw}
	for _, w := range clean.Services {
		u.Services = append(u.Services, store.WatchedState{Name: w.Name, DisplayName: w.DisplayName, State: w.State})
	}
	return s.st.SaveServerReport(ctx, u)
}

func (s *Server) handleServerActionStatusMsg(ctx context.Context, c *agentConn, e *agentproto.Envelope) error {
	var st agentproto.ServerActionStatus
	if err := e.Decode(&st); err != nil {
		return err
	}
	switch st.State {
	case agentproto.ServerActionRunning, agentproto.ServerActionCompleted, agentproto.ServerActionFailed:
	default:
		return errors.New("unknown server action state")
	}
	a, ok, err := s.st.UpdateServerAction(ctx, c.deviceID, st.ID, st.State, cleanText(st.Message, 500), st.RestartNeeded)
	if err != nil || !ok {
		return err
	}
	if st.State != agentproto.ServerActionRunning {
		s.log.Info("server action finished", "device", c.deviceID, "action", a.Action, "state", a.State)
		_ = s.st.Audit(context.WithoutCancel(ctx), auditSystem("server."+a.Action, c.deviceID, st.State == agentproto.ServerActionCompleted,
			map[string]any{"action": a.ID, "features": a.Names, "message": a.Message, "restartNeeded": a.RestartNeeded}))
	}
	return nil
}

func (s *Server) handleServerServiceEventMsg(ctx context.Context, c *agentConn, e *agentproto.Envelope) error {
	var ev agentproto.ServerServiceEvent
	if err := e.Decode(&ev); err != nil {
		return err
	}
	name := cleanText(ev.Name, 256)
	if name == "" {
		return errors.New("service event without a name")
	}
	var state string
	switch ev.Event {
	case agentproto.ServiceEventStopped:
		state = "stopped"
	case agentproto.ServiceEventRestarted, agentproto.ServiceEventRecovered:
		state = "running"
	case agentproto.ServiceEventRestartFailed:
		state = agentproto.ServiceEventRestartFailed
	case agentproto.ServiceEventMissing:
		state = agentproto.ServiceEventMissing
	default:
		return errors.New("unknown service event")
	}
	at := validTime(ev.At)
	if at == nil {
		now := s.now().UTC()
		at = &now
	}
	msg := cleanText(ev.Message, 300)
	ok, err := s.st.ServiceEvent(ctx, c.deviceID, name, ev.Event, state, msg, *at)
	if err != nil || !ok {
		return err
	}
	s.log.Info("watched service", "device", c.deviceID, "service", name, "event", ev.Event)
	_ = s.st.Audit(context.WithoutCancel(ctx), auditSystem("server.service."+ev.Event, c.deviceID,
		ev.Event == agentproto.ServiceEventRestarted || ev.Event == agentproto.ServiceEventRecovered, map[string]any{"service": name, "message": msg}))
	return nil
}

// sendServerConfig tells a server agent which services it watches.
func (s *Server) sendServerConfig(ctx context.Context, deviceID string) bool {
	list, err := s.st.ListWatched(ctx, deviceID)
	if err != nil {
		return false
	}
	cfg := agentproto.ServerConfig{Watch: make([]agentproto.WatchedService, 0, len(list))}
	for _, w := range list {
		cfg.Watch = append(cfg.Watch, agentproto.WatchedService{Name: w.Name, Restart: w.Restart})
	}
	return s.hub.send(deviceID, agentproto.TypeServerConfig, cfg)
}

func serverActionMsg(a store.ServerAction) agentproto.ServerAction {
	return agentproto.ServerAction{ID: a.ID, Action: a.Action, Names: a.Names, ManagementTools: a.ManagementTools, Restart: a.Restart}
}

// winServerOnConnect sends a server its configuration and the changes that
// waited for it. The configuration also makes the agent send a report.
func (s *Server) winServerOnConnect(ctx context.Context, dev store.Device) {
	if !isWindowsServer(dev) {
		return
	}
	s.sendServerConfig(ctx, dev.ID)
	list, err := s.st.OpenServerActions(ctx, dev.ID)
	if err != nil {
		return
	}
	for _, a := range list {
		s.hub.send(dev.ID, agentproto.TypeServerAction, serverActionMsg(a))
	}
}

func (s *Server) winServerTick(ctx context.Context) {
	if err := s.st.ExpireServerActions(ctx); err != nil {
		s.log.Warn("server actions", "err", err)
	}
}

// winServerModuleOn sends the configuration to the online servers after
// the module was switched on.
func (s *Server) winServerModuleOn(ctx context.Context) {
	for _, id := range s.hub.onlineIDs() {
		if d, err := s.st.DeviceByID(ctx, id); err == nil {
			s.winServerOnConnect(ctx, d)
		}
	}
}

// queueServerFeatures installs roles and features on a server, for example
// after OS deployment. It sends the change right away when the server is
// online, and when it connects otherwise.
func (s *Server) queueServerFeatures(ctx context.Context, deviceID string, install []string) error {
	return s.queueServerAction(ctx, deviceID, store.ServerAction{Action: agentproto.ServerInstallFeatures, Names: install,
		ManagementTools: true, RequestedBy: "system"})
}

var (
	errInvalidFeatures = errors.New("invalid feature list")
	errActionOpen      = errors.New("a change is still running")
)

func cleanFeatureNames(in []string) ([]string, bool) {
	out := make([]string, 0, len(in))
	for _, n := range in {
		n = strings.TrimSpace(n)
		if !agentproto.ValidFeatureName(n) {
			return nil, false
		}
		if !slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, n) }) {
			out = append(out, n)
		}
	}
	return out, len(out) > 0 && len(out) <= agentproto.MaxActionFeatures
}

func (s *Server) queueServerAction(ctx context.Context, deviceID string, a store.ServerAction) error {
	if !s.mods.On(modules.WindowsServer) {
		return errors.New("the Windows Server module is off")
	}
	dev, err := s.st.DeviceByID(ctx, deviceID)
	if err != nil {
		return err
	}
	if !isWindowsServer(dev) {
		return errNotServer
	}
	names, ok := cleanFeatureNames(a.Names)
	if !ok {
		return errInvalidFeatures
	}
	a.DeviceID, a.Names = dev.ID, names
	created, err := s.st.CreateServerAction(ctx, a)
	if errors.Is(err, store.ErrConflict) {
		return errActionOpen
	}
	if err != nil {
		return err
	}
	s.hub.send(dev.ID, agentproto.TypeServerAction, serverActionMsg(created))
	return nil
}

// ---- API ----

func (s *Server) winServerRoutes(mux *http.ServeMux) {
	view := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermDevicesView, 0, h) }
	manage := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermDevicesManage, 0, h) }
	mux.Handle("GET /api/v1/servers", view(s.handleListServers))
	mux.Handle("GET /api/v1/devices/{id}/server", view(s.handleDeviceServer))
	mux.Handle("POST /api/v1/devices/{id}/server/refresh", manage(s.handleServerRefresh))
	mux.Handle("POST /api/v1/devices/{id}/server/actions", manage(s.handleServerAction))
	mux.Handle("PUT /api/v1/devices/{id}/server/watch", manage(s.handleServerWatch))
}

var serverFilters = []string{"", "reboot", "services", "unreported"}

func (s *Server) handleListServers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sq := store.ServerQuery{Scope: s.scope(r), Search: cleanText(q.Get("search"), 100), Filter: q.Get("filter")}
	sq.GroupID, _ = strconv.ParseInt(q.Get("group"), 10, 64)
	if !slices.Contains(serverFilters, sq.Filter) {
		apiError(w, http.StatusBadRequest, "invalid_filter")
		return
	}
	list, err := s.st.ListServers(r.Context(), sq)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type deviceServerView struct {
	Reported    bool                   `json:"reported"`
	CollectedAt *time.Time             `json:"collectedAt"`
	ReceivedAt  *time.Time             `json:"receivedAt"`
	Report      json.RawMessage        `json:"report"`
	Watched     []store.WatchedService `json:"watched"`
	Actions     []store.ServerAction   `json:"actions"`
}

// serverDevice is deviceInScope for a Windows Server.
func (s *Server) serverDevice(w http.ResponseWriter, r *http.Request) (store.Device, bool) {
	d, ok := s.deviceInScope(w, r)
	if !ok {
		return d, false
	}
	if !isWindowsServer(d) {
		apiError(w, http.StatusBadRequest, "not_a_server")
		return d, false
	}
	return d, true
}

func (s *Server) handleDeviceServer(w http.ResponseWriter, r *http.Request) {
	d, ok := s.serverDevice(w, r)
	if !ok {
		return
	}
	out := deviceServerView{Report: json.RawMessage("null")}
	ds, err := s.st.DeviceServer(r.Context(), d.ID)
	switch {
	case err == nil:
		out.Reported, out.CollectedAt, out.ReceivedAt, out.Report = true, &ds.CollectedAt, &ds.ReceivedAt, ds.Report
	case !errors.Is(err, store.ErrNotFound):
		s.internalError(w, r, err)
		return
	}
	if out.Watched, err = s.st.ListWatched(r.Context(), d.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	if out.Actions, err = s.st.ListServerActions(r.Context(), d.ID, 20); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleServerRefresh(w http.ResponseWriter, r *http.Request) {
	d, ok := s.serverDevice(w, r)
	if !ok {
		return
	}
	// The configuration first, so an agent that missed it (module switched
	// on while it was busy) knows it is a server.
	if !s.sendServerConfig(r.Context(), d.ID) || !s.hub.send(d.ID, agentproto.TypeServerRequest, struct{}{}) {
		apiError(w, http.StatusConflict, "device_offline")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

type serverActionReq struct {
	Action          string   `json:"action"`
	Names           []string `json:"names"`
	ManagementTools bool     `json:"managementTools"`
	Restart         bool     `json:"restart"`
}

func (s *Server) handleServerAction(w http.ResponseWriter, r *http.Request) {
	d, ok := s.serverDevice(w, r)
	if !ok {
		return
	}
	var req serverActionReq
	if !decode(w, r, &req) {
		return
	}
	if req.Action != agentproto.ServerInstallFeatures && req.Action != agentproto.ServerRemoveFeatures {
		apiError(w, http.StatusBadRequest, "invalid_server_action")
		return
	}
	if req.Action == agentproto.ServerRemoveFeatures {
		req.ManagementTools = false
	}
	u, _ := currentUser(r)
	err := s.queueServerAction(r.Context(), d.ID, store.ServerAction{Action: req.Action, Names: req.Names, ManagementTools: req.ManagementTools,
		Restart: req.Restart, RequestedBy: u.Username})
	switch {
	case errors.Is(err, errInvalidFeatures):
		apiError(w, http.StatusBadRequest, "invalid_features")
		return
	case errors.Is(err, errActionOpen):
		apiError(w, http.StatusConflict, "action_open")
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "server."+req.Action, d.Hostname, true, map[string]any{"features": req.Names, "restart": req.Restart})
	w.WriteHeader(http.StatusAccepted)
}

type watchReq struct {
	Services []struct {
		Name    string `json:"name"`
		Restart bool   `json:"restart"`
	} `json:"services"`
}

func (s *Server) handleServerWatch(w http.ResponseWriter, r *http.Request) {
	d, ok := s.serverDevice(w, r)
	if !ok {
		return
	}
	var req watchReq
	if !decode(w, r, &req) {
		return
	}
	if len(req.Services) > agentproto.MaxWatched {
		apiError(w, http.StatusBadRequest, "too_many_services")
		return
	}
	list := make([]store.WatchedService, 0, len(req.Services))
	for _, sv := range req.Services {
		name := strings.TrimSpace(sv.Name)
		if !validWatchName(name) {
			apiError(w, http.StatusBadRequest, "invalid_service")
			return
		}
		if slices.ContainsFunc(list, func(x store.WatchedService) bool { return strings.EqualFold(x.Name, name) }) {
			continue
		}
		list = append(list, store.WatchedService{Name: name, Restart: sv.Restart})
	}
	if err := s.st.SetWatched(r.Context(), d.ID, list); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.sendServerConfig(r.Context(), d.ID)
	names := make([]string, len(list))
	for i, x := range list {
		names[i] = x.Name
	}
	s.audit(r, "server.watch", d.Hostname, true, map[string]any{"services": names})
	out, err := s.st.ListWatched(r.Context(), d.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// validWatchName accepts a Windows service name: no slashes, no control
// characters, at most 256 characters (the agent checks again).
func validWatchName(n string) bool {
	if n == "" || len(n) > 256 || strings.ContainsAny(n, `/\`) {
		return false
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// ---- alerts ----

// serviceDetails is what a service alert shows.
type serviceDetails struct {
	Service string `json:"service"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

func serviceAlertSubject(w store.WatchedService) string { return strings.ToLower(w.Name) }

func serviceAlertName(w store.WatchedService) string {
	if w.DisplayName != "" && !strings.EqualFold(w.DisplayName, w.Name) {
		return w.DisplayName + " (" + w.Name + ")"
	}
	return w.Name
}
