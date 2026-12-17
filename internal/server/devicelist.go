package server

// The endpoint list: filters, facets, CSV export and bulk actions on the
// selected devices.

import (
	"encoding/csv"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/grouprules"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	maxBulkIDs    = 5000
	maxExportRows = 20000
	maxFilterLen  = 200
)

// deviceQueryFrom reads the filters and sort of the device list. It answers
// the request itself when a parameter is not valid.
func (s *Server) deviceQueryFrom(w http.ResponseWriter, r *http.Request) (store.DeviceQuery, bool) {
	return s.deviceQueryFromValues(w, r, r.URL.Query())
}

func (s *Server) deviceQueryFromValues(w http.ResponseWriter, r *http.Request, q url.Values) (store.DeviceQuery, bool) {
	text := func(k string) string { return cleanText(q.Get(k), maxFilterLen) }
	dq := store.DeviceQuery{Scope: s.scope(r), Search: text("search"), Platform: text("platform"), Software: text("software"),
		OSName: text("osName"), OSBuild: text("osBuild"), OSVersion: text("osVersion"), Manufacturer: text("manufacturer"), Model: text("model"), Site: text("site")}
	if v := q.Get("group"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			apiError(w, http.StatusBadRequest, "invalid_group")
			return dq, false
		}
		dq.GroupID = id
	}
	dq.Limit, _ = strconv.Atoi(q.Get("limit"))
	dq.Offset, _ = strconv.Atoi(q.Get("offset"))
	if dq.Offset < 0 {
		dq.Offset = 0
	}
	switch q.Get("status") {
	case "online":
		dq.IDs = s.hub.onlineIDs()
	case "offline":
		dq.ExcludeIDs = s.hub.onlineIDs()
	}
	switch k := q.Get("kind"); k {
	case "", "workstation", "server", "hypervisor":
		dq.Kind = k
	default:
		apiError(w, http.StatusBadRequest, "invalid_kind")
		return dq, false
	}
	if v := strings.TrimSpace(q.Get("subnet")); v != "" {
		p, err := grouprules.ParsePrefix(v)
		if err != nil || len(v) > 64 {
			apiError(w, http.StatusBadRequest, "invalid_subnet")
			return dq, false
		}
		dq.Subnet = p.String()
	}
	switch q.Get("domainJoined") {
	case "":
	case "true":
		dq.DomainJoined = new(bool)
		*dq.DomainJoined = true
	case "false":
		dq.DomainJoined = new(bool)
	default:
		apiError(w, http.StatusBadRequest, "invalid_domain_joined")
		return dq, false
	}
	if v := q.Get("sort"); v != "" {
		if !store.ValidDeviceSort(v) {
			apiError(w, http.StatusBadRequest, "invalid_sort")
			return dq, false
		}
		dq.Sort = v
		if v == "status" {
			dq.OnlineIDs = s.hub.onlineIDs()
		}
	}
	switch q.Get("dir") {
	case "", "asc":
	case "desc":
		dq.Desc = true
	default:
		apiError(w, http.StatusBadRequest, "invalid_sort")
		return dq, false
	}
	if v := q.Get("ids"); v != "" {
		ids := strings.Split(v, ",")
		if len(ids) > maxBulkIDs {
			apiError(w, http.StatusBadRequest, "too_many_ids")
			return dq, false
		}
		for i := range ids {
			ids[i] = strings.TrimSpace(ids[i])
		}
		if dq.IDs != nil { // status=online and ids: both
			ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(dq.IDs, id) })
		}
		dq.IDs = ids
	}
	return dq, true
}

func (s *Server) handleDeviceFacets(w http.ResponseWriter, r *http.Request) {
	f, err := s.st.Facets(r.Context(), s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

// csvCell makes a value safe for spreadsheets: a cell that starts with a
// formula character gets a leading quote.
func csvCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

// exportReq is the body of POST /devices/export.csv: the list filters (the
// query parameters of GET /devices, plus sort and dir) and the selected ids.
type exportReq struct {
	IDs     []string          `json:"ids"`
	Filters map[string]string `json:"filters"`
}

var exportFilterKeys = []string{"search", "group", "platform", "status", "kind", "osName", "osVersion", "osBuild", "subnet", "domainJoined",
	"manufacturer", "model", "software", "sort", "dir"}

var exportHeader = []string{"hostname", "status", "platform", "kind", "os", "osVersion", "osBuild", "group", "dynamicGroups", "ip",
	"remoteIp", "user", "domain", "manufacturer", "model", "serial", "lastSeen", "enrolled", "agentVersion", "patchMissing"}

// handleExportDevices exports the devices that match the filters of the
// query string (GET) or of the body (POST, for a selection of ids that does
// not fit in a URL).
func (s *Server) handleExportDevices(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if r.Method == http.MethodPost {
		var req exportReq
		if !decode(w, r, &req) {
			return
		}
		if len(req.IDs) > maxBulkIDs {
			apiError(w, http.StatusBadRequest, "too_many_ids")
			return
		}
		q = url.Values{}
		for k, v := range req.Filters {
			if slices.Contains(exportFilterKeys, k) && v != "" {
				q.Set(k, v)
			}
		}
		if len(req.IDs) > 0 {
			q.Set("ids", strings.Join(req.IDs, ","))
		}
	}
	dq, ok := s.deviceQueryFromValues(w, r, q)
	if !ok {
		return
	}
	dq.Limit, dq.Offset, dq.MaxRows = maxExportRows, 0, maxExportRows
	items, _, err := s.st.ListDevices(r.Context(), dq)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="endpoints-`+s.now().Format("20060102")+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	cw := csv.NewWriter(w)
	_ = cw.Write(exportHeader)
	for i := range items {
		d := &items[i]
		s.markOnline(d)
		status := "offline"
		if d.Online {
			status = "online"
		}
		dyn := make([]string, 0, len(d.DynamicGroups))
		for _, g := range d.DynamicGroups {
			dyn = append(dyn, g.Name)
		}
		row := []string{d.Hostname, status, d.Platform, d.Kind, d.OSName, d.OSVersion, d.OSBuild, d.GroupName, strings.Join(dyn, "; "), d.IP,
			d.RemoteIP, d.LoggedInUser, d.Domain, d.Manufacturer, d.Model, d.Serial, d.LastSeenAt.UTC().Format(time.RFC3339),
			d.EnrolledAt.UTC().Format(time.RFC3339), d.AgentVersion, strconv.Itoa(d.PatchMissing)}
		for j := range row {
			row[j] = csvCell(row[j])
		}
		_ = cw.Write(row)
	}
	cw.Flush()
	var details map[string]any
	if v := q.Get("ids"); v != "" {
		details = map[string]any{"selected": strings.Count(v, ",") + 1}
	}
	s.audit(r, "device.export", strconv.Itoa(len(items))+" devices", true, details)
}

// visibleDevices returns the devices of ids that lie within the user's scope.
func (s *Server) visibleDevices(r *http.Request, ids []string) ([]store.Device, error) {
	items, _, err := s.st.ListDevices(r.Context(), store.DeviceQuery{Scope: s.scope(r), IDs: ids, Limit: maxBulkIDs, MaxRows: maxBulkIDs})
	return items, err
}

type bulkReq struct {
	IDs     []string `json:"ids"`
	Action  string   `json:"action"`
	GroupID int64    `json:"groupId"`
}

type bulkResult struct {
	Done    int `json:"done"`
	Skipped int `json:"skipped"`
	Offline int `json:"offline"`
}

func (s *Server) handleBulkDevices(w http.ResponseWriter, r *http.Request) {
	var req bulkReq
	if !decode(w, r, &req) {
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > maxBulkIDs {
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
	switch req.Action {
	case "inventory", "move", "fullScan":
	case "patchScan":
		if !s.mods.On(modules.WindowsUpdate) && !s.mods.On(modules.LinuxUpdates) {
			apiError(w, http.StatusNotFound, "module_disabled")
			return
		}
	case "configApply":
		if !s.mods.On(modules.Configurations) {
			apiError(w, http.StatusNotFound, "module_disabled")
			return
		}
	default:
		apiError(w, http.StatusBadRequest, "invalid_action")
		return
	}
	if req.Action == "move" && !s.moveAllowed(w, r, req.GroupID) {
		return
	}
	devs, err := s.visibleDevices(r, req.IDs)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	res := bulkResult{Skipped: len(slices.Compact(slices.Sorted(slices.Values(req.IDs)))) - len(devs)}
	ids := make([]string, 0, len(devs))
	for _, d := range devs {
		ids = append(ids, d.ID)
	}
	switch req.Action {
	case "inventory":
		for _, d := range devs {
			if s.hub.send(d.ID, agentproto.TypeInventoryRequest, nil) {
				res.Done++
			} else {
				res.Offline++
			}
		}
	case "fullScan":
		for _, d := range devs {
			if s.fullScan(r.Context(), d, true) {
				res.Done++
			} else {
				res.Offline++
			}
		}
	case "patchScan":
		for _, d := range devs {
			if (d.Platform == "windows" && !s.mods.On(modules.WindowsUpdate)) || (d.Platform == "linux" && !s.mods.On(modules.LinuxUpdates)) {
				res.Skipped++
				continue
			}
			if !s.hub.send(d.ID, agentproto.TypePatchScan, nil) {
				res.Offline++
				continue
			}
			_ = s.st.MarkPatchScanRequested(r.Context(), d.ID)
			res.Done++
		}
	case "configApply":
		s.pushConfigPolicies(r.Context(), ids)
		for _, id := range ids {
			if s.hub.send(id, agentproto.TypeConfigApply, nil) {
				res.Done++
			} else {
				res.Offline++
			}
		}
	case "move":
		n, err := s.st.MoveDevices(r.Context(), ids, req.GroupID)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		res.Done = int(n)
		s.afterMove(r.Context(), ids)
	}
	details := map[string]any{"action": req.Action, "done": res.Done, "skipped": res.Skipped, "offline": res.Offline}
	if req.Action == "move" {
		details["toGroupId"] = req.GroupID
	}
	s.audit(r, "device.bulk", strconv.Itoa(len(devs))+" devices", true, details)
	writeJSON(w, http.StatusOK, res)
}

// ---- assign a policy to the groups of selected devices ----

type assignPolicyReq struct {
	IDs      []string `json:"ids"`
	Kind     string   `json:"kind"` // endpoint, configProfile, browserProfile, softwareSet
	PolicyID int64    `json:"policyId"`
	GroupID  int64    `json:"groupId"` // 0: the static groups of the devices
	DryRun   bool     `json:"dryRun"`
}

type assignPolicyResult struct {
	Groups       []store.GroupRef `json:"groups"`       // the groups the policy gets
	Added        []store.GroupRef `json:"added"`        // of those, the ones it did not have yet
	Devices      int              `json:"devices"`      // devices in those groups (in scope)
	ExtraDevices int              `json:"extraDevices"` // of those, the ones not selected
	Applied      bool             `json:"applied"`
}

// assignKinds maps a policy kind to its module and the permission it needs.
var assignKinds = map[string]struct {
	module string
	perm   auth.Permission
}{
	"endpoint":       {modules.EndpointManagement, auth.PermConfigManage},
	"configProfile":  {modules.Configurations, auth.PermConfigManage},
	"browserProfile": {modules.Browsers, auth.PermConfigManage},
	"softwareSet":    {modules.Software, auth.PermSoftwareDeploy},
}

func (s *Server) handleAssignPolicy(w http.ResponseWriter, r *http.Request) {
	var req assignPolicyReq
	if !decode(w, r, &req) {
		return
	}
	kind, ok := assignKinds[req.Kind]
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_kind")
		return
	}
	if !s.mods.On(kind.module) {
		apiError(w, http.StatusNotFound, "module_disabled")
		return
	}
	u, _ := currentUser(r)
	if !auth.Role(u.Role).Has(kind.perm) {
		apiError(w, http.StatusForbidden, "forbidden")
		return
	}
	if len(req.IDs) > maxBulkIDs || (len(req.IDs) == 0 && req.GroupID == 0) {
		apiError(w, http.StatusBadRequest, "bad_request")
		return
	}
	sc := s.scope(r)
	devs, err := s.visibleDevices(r, req.IDs)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	selected := make([]string, 0, len(devs))
	var targets []int64
	for _, d := range devs {
		selected = append(selected, d.ID)
		if req.GroupID == 0 && !slices.Contains(targets, d.GroupID) {
			targets = append(targets, d.GroupID)
		}
	}
	if req.GroupID != 0 {
		// Deliberately strict: a scoped user only reaches groups in their
		// scope list, dynamic ones included. A dynamic group can hold devices
		// of every static group, so it is not in reach by membership alone.
		if _, err := s.st.GroupByID(r.Context(), req.GroupID); err != nil || !sc.Allows(req.GroupID) {
			apiError(w, http.StatusBadRequest, "invalid_group")
			return
		}
		targets = []int64{req.GroupID}
	}
	if len(targets) == 0 {
		apiError(w, http.StatusBadRequest, "no_devices")
		return
	}
	slices.Sort(targets)

	// Load the policy and its current groups.
	var current []int64
	var name string
	switch req.Kind {
	case "endpoint":
		p, err := s.st.EndpointPolicyByID(r.Context(), req.PolicyID, sc)
		if !s.assignLoaded(w, r, err) {
			return
		}
		current, name = p.GroupIDs, p.Name
	case "configProfile":
		p, err := s.st.ConfigProfileByID(r.Context(), req.PolicyID, sc)
		if !s.assignLoaded(w, r, err) || policyManaged(w, p.PolicyID) {
			return
		}
		current, name = p.GroupIDs, p.Name
	case "browserProfile":
		p, err := s.st.BrowserProfileByID(r.Context(), req.PolicyID, sc)
		if !s.assignLoaded(w, r, err) {
			return
		}
		current, name = p.GroupIDs, p.Name
	case "softwareSet":
		x, err := s.st.SoftwareSetByID(r.Context(), req.PolicyID)
		if !s.assignLoaded(w, r, err) {
			return
		}
		for _, g := range x.GroupIDs {
			if !sc.Allows(g) {
				apiError(w, http.StatusForbidden, "forbidden")
				return
			}
		}
		current, name = x.GroupIDs, x.Name
	}
	res := assignPolicyResult{Groups: []store.GroupRef{}, Added: []store.GroupRef{}}
	merged := slices.Clone(current)
	for _, id := range targets {
		g, err := s.st.GroupByID(r.Context(), id)
		if err != nil {
			continue
		}
		ref := store.GroupRef{ID: g.ID, Name: g.Name}
		res.Groups = append(res.Groups, ref)
		if !slices.Contains(current, id) {
			res.Added = append(res.Added, ref)
			merged = append(merged, id)
		}
	}
	slices.Sort(merged)
	if res.Devices, res.ExtraDevices, err = s.st.CountGroupMembers(r.Context(), sc, targets, selected); err != nil {
		s.internalError(w, r, err)
		return
	}
	if req.DryRun || len(res.Added) == 0 {
		writeJSON(w, http.StatusOK, res)
		return
	}
	if req.Kind == "softwareSet" && len(merged) > maxSetGroups {
		apiError(w, http.StatusBadRequest, "invalid_set")
		return
	}
	if !s.assignSave(w, r, req, merged) {
		return
	}
	res.Applied = true
	s.audit(r, "device.assign_policy", name, true, map[string]any{"kind": req.Kind, "policyId": req.PolicyID, "added": res.Added,
		"devices": res.Devices, "extraDevices": res.ExtraDevices})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) assignLoaded(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "not_found")
		return false
	}
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	return true
}

// assignSave stores the new groups of a policy through the module's own
// store functions, with the same follow-up as its edit page.
func (s *Server) assignSave(w http.ResponseWriter, r *http.Request, req assignPolicyReq, groups []int64) bool {
	ctx, sc := r.Context(), s.scope(r)
	u, _ := currentUser(r)
	var err error
	switch req.Kind {
	case "endpoint":
		p, lerr := s.st.EndpointPolicyByID(ctx, req.PolicyID, sc)
		if !s.assignLoaded(w, r, lerr) {
			return false
		}
		p.GroupIDs = groups
		configs, _, ok := s.epCompilePolicy(w, &p)
		if !ok {
			return false
		}
		if p, err = s.st.SaveEndpointPolicy(ctx, p, configs, u.Username); err == nil {
			s.audit(r, "endpoint.policy.update", p.Name, true, map[string]any{"id": p.ID, "groups": p.GroupIDs, "via": "endpoints"})
			s.pushConfigsSoon()
		}
	case "configProfile":
		p, lerr := s.st.ConfigProfileByID(ctx, req.PolicyID, sc)
		if !s.assignLoaded(w, r, lerr) {
			return false
		}
		p.GroupIDs, p.UpdatedBy = groups, u.Username
		if p, err = s.st.UpdateConfigProfile(ctx, p); err == nil {
			s.audit(r, "config.profile.update", p.Name, true, map[string]any{"id": p.ID, "groups": p.GroupIDs, "via": "endpoints"})
			s.pushConfigsSoon()
		}
	case "browserProfile":
		p, lerr := s.st.BrowserProfileByID(ctx, req.PolicyID, sc)
		if !s.assignLoaded(w, r, lerr) {
			return false
		}
		p.GroupIDs, p.UpdatedBy = groups, u.Username
		if p, err = s.st.UpdateBrowserProfile(ctx, p); err == nil {
			s.audit(r, "browser.profile.update", p.Name, true, map[string]any{"id": p.ID, "groups": p.GroupIDs, "via": "endpoints"})
			s.pushConfigsSoon()
		}
	case "softwareSet":
		x, lerr := s.st.SoftwareSetByID(ctx, req.PolicyID)
		if !s.assignLoaded(w, r, lerr) {
			return false
		}
		x.GroupIDs = groups
		var saved store.SoftwareSet
		if saved, err = s.st.UpdateSoftwareSet(ctx, x); err == nil {
			if err = s.syncSoftwareSet(ctx, saved, u.Username); err == nil {
				s.audit(r, "software.set.update", saved.Name, true, map[string]any{"packages": len(saved.PackageIDs), "groups": saved.GroupIDs, "via": "endpoints"})
			}
		}
	}
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	return true
}
