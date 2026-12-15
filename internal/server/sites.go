package server

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	siteMaxSatellites = 3  // per route sent to agents
	sitePreviewSample = 10 // example devices in a preview
)

// siteNet is a site as matching needs it.
type siteNet struct {
	ID             int64
	Name           string
	ServerLocation bool
	Subnets        []string
	Prefixes       []netip.Prefix
}

// siteCache keeps the site list in memory; any site change invalidates it.
type siteCache struct {
	mu     sync.Mutex
	list   []siteNet
	loaded bool
	// writeMu orders the writes of devices' sites: a full recompute and a
	// heartbeat that moves a device never interleave, so the site the hub
	// remembers per session is always the one stored.
	writeMu sync.Mutex
}

func toSiteNets(sites []store.Site) []siteNet {
	out := make([]siteNet, 0, len(sites))
	for _, st := range sites {
		n := siteNet{ID: st.ID, Name: st.Name, ServerLocation: st.ServerLocation, Subnets: st.Subnets}
		for _, v := range st.Subnets {
			if p, err := netip.ParsePrefix(v); err == nil {
				n.Prefixes = append(n.Prefixes, p.Masked())
			}
		}
		out = append(out, n)
	}
	return out
}

// siteNets returns the cached site list.
func (s *Server) siteNets(ctx context.Context) ([]siteNet, error) {
	c := &s.sites
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded {
		return c.list, nil
	}
	sites, err := s.st.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	c.list, c.loaded = toSiteNets(sites), true
	return c.list, nil
}

func (s *Server) invalidateSites() {
	s.sites.mu.Lock()
	s.sites.loaded, s.sites.list = false, nil
	s.sites.mu.Unlock()
}

func parseAddrs(vals []string) []netip.Addr {
	var out []netip.Addr
	for _, v := range vals {
		if a, err := netip.ParseAddr(strings.TrimSpace(v)); err == nil {
			out = append(out, a.Unmap())
		}
	}
	return out
}

// bestSite returns the index of the site with the most specific subnet
// holding one of the addresses (-1: none) and the address that matched.
func bestSite(sites []siteNet, addrs []netip.Addr) (int, netip.Addr) {
	best, bits := -1, -1
	var hit netip.Addr
	for i, st := range sites {
		for _, p := range st.Prefixes {
			for _, a := range addrs {
				if p.Contains(a) && p.Bits() > bits {
					best, bits, hit = i, p.Bits(), a
				}
			}
		}
	}
	return best, hit
}

// matchSite picks a device's site: its local addresses decide; only when
// none of them matches does the remote address the server sees count.
func matchSite(sites []siteNet, local []string, remote string) (int, netip.Addr) {
	if i, a := bestSite(sites, parseAddrs(local)); i >= 0 {
		return i, a
	}
	return bestSite(sites, parseAddrs([]string{remote}))
}

func siteIDOf(sites []siteNet, i int) *int64 {
	if i < 0 {
		return nil
	}
	id := sites[i].ID
	return &id
}

// siteKeyOf is the matched site id, 0 for none.
func siteKeyOf(sites []siteNet, local []string, remote string) int64 {
	if i, _ := matchSite(sites, local, remote); i >= 0 {
		return sites[i].ID
	}
	return 0
}

func sitePtr(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

// updateDeviceSite stores the site of a device after a heartbeat or
// inventory; it reports whether the site changed. Matching runs in memory;
// the database is only written when the site differs from the one this
// session stored last (once per session, then only on a move).
func (s *Server) updateDeviceSite(ctx context.Context, id string, local []string, remote string) bool {
	sites, err := s.siteNets(ctx)
	if err != nil {
		return false
	}
	want := siteKeyOf(sites, local, remote)
	if cur, ok := s.hub.knownSite(id); ok && cur == want {
		return false
	}
	s.sites.writeMu.Lock()
	defer s.sites.writeMu.Unlock()
	if sites, err = s.siteNets(ctx); err != nil { // a recompute may have changed the list meanwhile
		return false
	}
	want = siteKeyOf(sites, local, remote)
	changed, err := s.st.SetDeviceSite(ctx, id, sitePtr(want))
	if err != nil {
		s.log.Warn("device site", "device", id, "err", err)
		return false
	}
	s.hub.setSites(map[string]int64{id: want})
	return changed
}

// siteChanges matches every device and returns those whose site differs
// from the stored one, and the matched site of every device.
func siteChanges(sites []siteNet, devs []store.DeviceAddr) ([]store.SiteChange, map[string]int64) {
	var out []store.SiteChange
	all := make(map[string]int64, len(devs))
	for _, d := range devs {
		want := siteKeyOf(sites, d.LocalIPs, d.RemoteIP)
		all[d.ID] = want
		if cur := d.SiteID; (cur == nil) != (want == 0) || (cur != nil && *cur != want) {
			out = append(out, store.SiteChange{ID: d.ID, SiteID: sitePtr(want)})
		}
	}
	return out, all
}

// recomputeSites matches every device again after a site changed: in
// memory, then one statement for all devices that moved.
func (s *Server) recomputeSites(ctx context.Context) error {
	s.sites.writeMu.Lock()
	defer s.sites.writeMu.Unlock()
	s.invalidateSites()
	sites, err := s.siteNets(ctx)
	if err != nil {
		return err
	}
	devs, err := s.st.DeviceAddrs(ctx)
	if err != nil {
		return err
	}
	changes, all := siteChanges(sites, devs)
	if _, err := s.st.SetDeviceSites(ctx, changes); err != nil {
		return err
	}
	s.hub.setSites(all)
	return nil
}

// ---- what agents connect to ----

// endpointsMessage is the address list every agent gets: the default list
// (external URL, gateways), and per site the satellite servers that relay
// for it, with their certificate pins. The site the server itself is on
// gets a route without addresses: agents there go direct.
func (s *Server) endpointsMessage(ctx context.Context) agentproto.Endpoints {
	ep := agentproto.Endpoints{URLs: s.agentEndpoints(ctx)}
	if ep.URLs == nil {
		ep.URLs = []string{}
	}
	sites, err := s.siteNets(ctx)
	if err != nil || len(sites) == 0 {
		return ep
	}
	all, err := s.st.ListDistributionServers(ctx)
	if err != nil {
		return ep
	}
	sort.SliceStable(all, func(i, j int) bool { // most recently seen first
		a, b := all[i].LastSeenAt, all[j].LastSeenAt
		return a != nil && (b == nil || a.After(*b))
	})
	for _, st := range sites {
		if len(st.Subnets) == 0 {
			continue
		}
		route := agentproto.EndpointRoute{Subnets: st.Subnets, URLs: []string{}}
		if !st.ServerLocation {
			for _, d := range all {
				if d.SiteID == nil || *d.SiteID != st.ID || !s.relaySatellite(d) || len(route.URLs) == siteMaxSatellites {
					continue
				}
				route.URLs = append(route.URLs, d.URL)
				if ep.Pins == nil {
					ep.Pins = map[string]string{}
				}
				ep.Pins[d.URL] = d.CertSHA256
			}
			if len(route.URLs) == 0 {
				continue // no satellite: the default list, as without a site
			}
		}
		ep.Routes = append(ep.Routes, route)
	}
	return ep
}

// ---- API ----

func (s *Server) siteRoutes(mux *http.ServeMux) {
	adm := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermSettingsManage, 0, h) }
	// Every user who sees devices gets the site filter in the device list;
	// the device counts are those within the user's group scope.
	mux.Handle("GET /api/v1/sites", s.authed(auth.PermDevicesView, 0, s.handleListSites))
	mux.Handle("POST /api/v1/sites", adm(s.handleCreateSite))
	mux.Handle("POST /api/v1/sites/preview", adm(s.handlePreviewSite))
	mux.Handle("PUT /api/v1/sites/{id}", adm(s.handleUpdateSite))
	mux.Handle("DELETE /api/v1/sites/{id}", adm(s.handleDeleteSite))
}

type siteListView struct {
	Sites             []store.Site `json:"sites"`
	UnassignedDevices int          `json:"unassignedDevices"`
}

// withDetails fills in the satellite servers of the sites and their device
// counts within the scope (one grouped query); it returns the number of
// devices in the scope without a site.
func (s *Server) withDetails(ctx context.Context, sites []store.Site, sc store.Scope) (int, error) {
	all, err := s.st.ListDistributionServers(ctx)
	if err != nil {
		return 0, err
	}
	counts, err := s.st.SiteDeviceCounts(ctx, sc)
	if err != nil {
		return 0, err
	}
	idx := make(map[int64]int, len(sites))
	for i := range sites {
		idx[sites[i].ID] = i
		sites[i].Devices = counts[sites[i].ID]
	}
	for _, d := range all {
		if d.SiteID == nil {
			continue
		}
		if i, ok := idx[*d.SiteID]; ok {
			sites[i].Satellites = append(sites[i].Satellites, store.SiteSatellite{ID: d.ID, Name: d.Name, State: s.distStateOf(d)})
		}
	}
	return counts[0], nil
}

func (s *Server) handleListSites(w http.ResponseWriter, r *http.Request) {
	sites, err := s.st.ListSites(r.Context())
	var unassigned int
	if err == nil {
		unassigned, err = s.withDetails(r.Context(), sites, s.scope(r))
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if u, _ := currentUser(r); !auth.Role(u.Role).Has(auth.PermSettingsManage) {
		// Subnets, satellites and the rest are for administrators; the
		// device list filter needs the names only.
		out := siteSummaryList{Sites: make([]siteSummary, 0, len(sites)), UnassignedDevices: unassigned}
		for _, st := range sites {
			out.Sites = append(out.Sites, siteSummary{ID: st.ID, Name: st.Name, Devices: st.Devices})
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	writeJSON(w, http.StatusOK, siteListView{Sites: sites, UnassignedDevices: unassigned})
}

// siteSummary is a site as users without settings.manage see it.
type siteSummary struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Devices int    `json:"devices"`
}

type siteSummaryList struct {
	Sites             []siteSummary `json:"sites"`
	UnassignedDevices int           `json:"unassignedDevices"`
}

type siteReq struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Subnets        []string `json:"subnets"`
	ServerLocation bool     `json:"serverLocation"`
}

// Site subnets are never wider than these: a /0 (or a few bits) would put
// every device in one site and route it to that site's satellites.
const (
	siteMinBits4 = 8
	siteMinBits6 = 16
)

// normalizeSubnets is normalizeNetworks for site subnets: no subnet wider
// than /8 (IPv4) or /16 (IPv6).
func normalizeSubnets(in []string) ([]string, bool) {
	nets, ok := normalizeNetworks(in)
	if !ok {
		return nil, false
	}
	for _, v := range nets {
		p, err := netip.ParsePrefix(v)
		if err != nil || (p.Addr().Is4() && p.Bits() < siteMinBits4) || (!p.Addr().Is4() && p.Bits() < siteMinBits6) {
			return nil, false
		}
	}
	return nets, true
}

func (s *Server) validSiteReq(w http.ResponseWriter, r *http.Request, req *siteReq, id int64) bool {
	req.Name = cleanText(req.Name, 100)
	req.Description = cleanText(req.Description, 500)
	nets, ok := normalizeSubnets(req.Subnets)
	if req.Name == "" {
		apiError(w, http.StatusBadRequest, "invalid_name")
		return false
	}
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_subnet")
		return false
	}
	req.Subnets = nets
	taken, err := s.st.SiteNameTaken(r.Context(), req.Name, id)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if taken {
		apiError(w, http.StatusConflict, "name_taken")
		return false
	}
	inUse, err := s.st.SiteSubnetInUse(r.Context(), req.Subnets, id)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if inUse {
		apiError(w, http.StatusConflict, "subnet_in_use")
		return false
	}
	return true
}

// sitesChanged matches every device again and tells the agents.
func (s *Server) sitesChanged(ctx context.Context) {
	if err := s.recomputeSites(ctx); err != nil {
		s.log.Warn("matching devices to sites", "err", err)
	}
	s.broadcastEndpoints(ctx)
	s.assignDistribution(ctx)
}

func (s *Server) siteView(r *http.Request, id int64) (store.Site, error) {
	st, err := s.st.SiteByID(r.Context(), id)
	if err != nil {
		return st, err
	}
	list := []store.Site{st}
	_, err = s.withDetails(r.Context(), list, s.scope(r))
	return list[0], err
}

func (s *Server) handleCreateSite(w http.ResponseWriter, r *http.Request) {
	var req siteReq
	if !decode(w, r, &req) || !s.validSiteReq(w, r, &req, 0) {
		return
	}
	u, _ := currentUser(r)
	st, err := s.st.CreateSite(r.Context(), store.Site{Name: req.Name, Description: req.Description, Subnets: req.Subnets,
		ServerLocation: req.ServerLocation, CreatedBy: u.Username})
	if errors.Is(err, store.ErrConflict) {
		apiError(w, http.StatusConflict, "name_taken")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "site.create", st.Name, true, map[string]any{"subnets": st.Subnets, "serverLocation": st.ServerLocation})
	s.sitesChanged(r.Context())
	if st, err = s.siteView(r, st.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, st)
}

func (s *Server) siteByPath(w http.ResponseWriter, r *http.Request) (store.Site, bool) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return store.Site{}, false
	}
	st, err := s.st.SiteByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "not_found")
		return st, false
	}
	if err != nil {
		s.internalError(w, r, err)
		return st, false
	}
	return st, true
}

func (s *Server) handleUpdateSite(w http.ResponseWriter, r *http.Request) {
	st, ok := s.siteByPath(w, r)
	if !ok {
		return
	}
	var req siteReq
	if !decode(w, r, &req) || !s.validSiteReq(w, r, &req, st.ID) {
		return
	}
	st.Name, st.Description, st.Subnets, st.ServerLocation = req.Name, req.Description, req.Subnets, req.ServerLocation
	if err := s.st.UpdateSite(r.Context(), st); err != nil {
		if errors.Is(err, store.ErrConflict) {
			apiError(w, http.StatusConflict, "name_taken")
			return
		}
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "site.update", st.Name, true, map[string]any{"subnets": st.Subnets, "serverLocation": st.ServerLocation})
	s.sitesChanged(r.Context())
	st, err := s.siteView(r, st.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleDeleteSite(w http.ResponseWriter, r *http.Request) {
	st, ok := s.siteByPath(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteSite(r.Context(), st.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "site.delete", st.Name, true, map[string]any{"subnets": st.Subnets})
	s.sitesChanged(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

type sitePreviewReq struct {
	ID      int64    `json:"id"`
	Subnets []string `json:"subnets"`
}

type sitePreviewDevice struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
	IP       string `json:"ip"`
	FromSite string `json:"fromSite"`
}

type sitePreviewView struct {
	Devices int                 `json:"devices"`
	Moves   int                 `json:"moves"`
	Sample  []sitePreviewDevice `json:"sample"`
}

// inScope keeps the devices in the scope.
func inScope(devs []store.DeviceAddr, sc store.Scope) []store.DeviceAddr {
	if sc.All {
		return devs
	}
	return slices.DeleteFunc(devs, func(d store.DeviceAddr) bool { return !sc.Allows(d.GroupID) })
}

// previewSite counts the devices a site would hold with other subnets.
func previewSite(sites []siteNet, id int64, subnets []string, devs []store.DeviceAddr) sitePreviewView {
	names := map[int64]string{}
	trial := make([]siteNet, 0, len(sites)+1)
	for _, st := range sites {
		names[st.ID] = st.Name
		if st.ID != id {
			trial = append(trial, st)
		}
	}
	if id <= 0 {
		id = -1 // a site that does not exist yet
	}
	trial = append(trial, toSiteNets([]store.Site{{ID: id, Subnets: subnets}})...)
	out := sitePreviewView{Sample: []sitePreviewDevice{}}
	for _, d := range devs {
		i, a := matchSite(trial, d.LocalIPs, d.RemoteIP)
		if i < 0 || trial[i].ID != id {
			continue
		}
		out.Devices++
		from := ""
		if d.SiteID != nil && *d.SiteID != id {
			out.Moves++
			from = names[*d.SiteID]
		}
		if len(out.Sample) < sitePreviewSample {
			out.Sample = append(out.Sample, sitePreviewDevice{ID: d.ID, Hostname: d.Hostname, IP: a.String(), FromSite: from})
		}
	}
	return out
}

func (s *Server) handlePreviewSite(w http.ResponseWriter, r *http.Request) {
	var req sitePreviewReq
	if !decode(w, r, &req) {
		return
	}
	nets, ok := normalizeSubnets(req.Subnets)
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid_subnet")
		return
	}
	sites, err := s.siteNets(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	devs, err := s.st.DeviceAddrs(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// Counts and examples within the user's scope, as in the device list.
	writeJSON(w, http.StatusOK, previewSite(sites, req.ID, nets, inScope(devs, s.scope(r))))
}
