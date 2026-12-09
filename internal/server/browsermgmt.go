package server

// Browser module: profiles of Chrome or Edge policies. Every policy of the
// vendors' Group Policy templates can be set, mandatory or recommended. A
// profile is assigned to device groups; the agents of those groups get it
// with their configurations (as a browser configuration with a negative ID)
// and report a state per profile.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/browsercatalog"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// browserModule is the key of the module in the module switch.
const browserModule = "browsers"

// browserModuleOn reports whether the browser module is switched on. Until
// the module switch exists it always is.
func (s *Server) browserModuleOn(context.Context) bool { return true }

// browserItemID is the configuration ID the agent sees for a profile.
func browserItemID(profileID int64) int64 { return -profileID }

// browserProfileItems turns the profiles that reach a group into browser
// configurations, in the order they apply.
func browserProfileItems(profiles []store.BrowserProfile, groupID int64, platform string) []agentproto.ConfigItem {
	if !slices.Contains(store.BrowserPlatforms, platform) {
		return nil
	}
	var out []agentproto.ConfigItem
	for _, p := range profiles {
		if !p.Enabled || !slices.Contains(p.GroupIDs, groupID) {
			continue
		}
		man, rec := map[string]any{}, map[string]any{}
		for name, v := range p.Policies {
			if v.Level == store.BrowserRecommended {
				rec[name] = v.Value
			} else {
				man[name] = v.Value
			}
		}
		bp := &agentproto.BrowserPolicy{Browsers: []string{p.Browser}, Extra: map[string]map[string]any{p.Browser: man}}
		if len(rec) > 0 {
			bp.Recommended = map[string]map[string]any{p.Browser: rec}
		}
		out = append(out, agentproto.ConfigItem{ID: browserItemID(p.ID), Revision: p.Revision, Name: "Browser profile: " + p.Name,
			Type: agentproto.ConfigBrowser, Browser: bp})
	}
	return out
}

// saveBrowserReports stores the states the agent reported for profiles.
func (s *Server) saveBrowserReports(ctx context.Context, deviceID string, items []store.ConfigItemReport) error {
	for i := range items {
		items[i].ConfigurationID = -items[i].ConfigurationID
	}
	return s.st.SaveBrowserProfileReport(ctx, deviceID, items, s.now())
}

// ---- validation ----

var (
	browserPolicyNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{1,127}$`)
)

const (
	maxBrowserPolicies    = 1000
	maxBrowserString      = 10000
	maxBrowserListEntries = 1000
	maxBrowserJSON        = 256 << 10
)

// browserValueError describes why a policy value is refused; the API
// returns it with the policy name.
type browserValueError struct {
	Policy string
	Code   string
}

func (e *browserValueError) Error() string { return e.Policy + ": " + e.Code }

// normalizeBrowserValue checks a value against the catalog type and returns
// it in the form the agent writes.
func normalizeBrowserValue(p *browsercatalog.Policy, v any) (any, string) {
	switch p.Type {
	case browsercatalog.TypeBool:
		b, ok := v.(bool)
		if !ok {
			return nil, "expected_bool"
		}
		return b, ""
	case browsercatalog.TypeInt:
		n, ok := toInt(v)
		if !ok {
			return nil, "expected_number"
		}
		if (p.Min != nil && n < *p.Min) || (p.Max != nil && n > *p.Max) {
			return nil, "out_of_range"
		}
		return n, ""
	case browsercatalog.TypeEnum:
		for _, o := range p.Options {
			if want, ok := toInt(o.Value); ok {
				if n, ok := toInt(v); ok && n == want {
					return n, ""
				}
				continue
			}
			if s, ok := v.(string); ok && s == fmt.Sprint(o.Value) {
				return s, ""
			}
		}
		return nil, "unknown_option"
	case browsercatalog.TypeString:
		s, ok := v.(string)
		if !ok {
			return nil, "expected_text"
		}
		s = strings.TrimSpace(s)
		if s == "" || utf8.RuneCountInString(s) > maxBrowserString || strings.ContainsRune(s, 0) {
			return nil, "invalid_text"
		}
		return s, ""
	case browsercatalog.TypeList:
		list, ok := v.([]any)
		if !ok {
			return nil, "expected_list"
		}
		out := make([]any, 0, len(list))
		for _, e := range list {
			s, ok := e.(string)
			if !ok {
				return nil, "expected_list"
			}
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if utf8.RuneCountInString(s) > 2048 || strings.ContainsRune(s, 0) {
				return nil, "invalid_text"
			}
			out = append(out, s)
		}
		if len(out) == 0 || len(out) > maxBrowserListEntries {
			return nil, "invalid_list"
		}
		return out, ""
	case browsercatalog.TypeJSON:
		// Accept the JSON as text too (pasted from the vendor's docs).
		if s, ok := v.(string); ok {
			var x any
			if json.Unmarshal([]byte(s), &x) != nil {
				return nil, "invalid_json"
			}
			v = x
		}
		switch v.(type) {
		case map[string]any, []any:
		default:
			return nil, "invalid_json"
		}
		raw, err := json.Marshal(v)
		if err != nil || len(raw) > maxBrowserJSON {
			return nil, "invalid_json"
		}
		return v, ""
	}
	return nil, "unknown_type"
}

// normalizeCustomValue checks a policy that is not in the catalog (newer
// than the templates FleetWarden ships): any JSON value but null.
func normalizeCustomValue(v any) (any, string) {
	switch x := v.(type) {
	case bool, string:
		return x, ""
	case json.Number, float64:
		if n, ok := toInt(x); ok {
			return n, ""
		}
		return nil, "expected_number"
	case map[string]any, []any:
		raw, err := json.Marshal(x)
		if err != nil || len(raw) > maxBrowserJSON {
			return nil, "invalid_json"
		}
		return x, ""
	}
	return nil, "invalid_value"
}

func toInt(v any) (int64, bool) {
	switch x := v.(type) {
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	case float64:
		if x != math.Trunc(x) || math.Abs(x) > 1<<53 {
			return 0, false
		}
		return int64(x), true
	case int64:
		return x, true
	case int:
		return int64(x), true
	}
	return 0, false
}

// validateBrowserProfile checks and normalises a profile; it returns an
// error code for the API and, for a bad policy, its name.
func validateBrowserProfile(p *store.BrowserProfile) (string, string) {
	p.Name = strings.TrimSpace(p.Name)
	p.Description = strings.TrimSpace(p.Description)
	if p.Name == "" || utf8.RuneCountInString(p.Name) > 100 {
		return "invalid_name", ""
	}
	if utf8.RuneCountInString(p.Description) > 2000 {
		return "invalid_description", ""
	}
	if p.Priority < 0 || p.Priority > 10000 {
		return "invalid_priority", ""
	}
	cat, err := browsercatalog.Get(p.Browser)
	if err != nil {
		return "invalid_browser", ""
	}
	if len(p.Policies) > maxBrowserPolicies {
		return "too_many_policies", ""
	}
	out := make(map[string]store.BrowserPolicyValue, len(p.Policies))
	for name, v := range p.Policies {
		if !browserPolicyNameRe.MatchString(name) {
			return "invalid_policy_name", name
		}
		level := v.Level
		if level == "" {
			level = store.BrowserMandatory
		}
		var val any
		var bad string
		if cp, ok := cat.Policy(name); ok {
			if level == store.BrowserRecommended && !cp.Recommended {
				return "not_recommendable", name
			}
			val, bad = normalizeBrowserValue(cp, v.Value)
		} else {
			val, bad = normalizeCustomValue(v.Value)
		}
		if level != store.BrowserMandatory && level != store.BrowserRecommended {
			bad = "invalid_level"
		}
		if bad != "" {
			return bad, name
		}
		out[name] = store.BrowserPolicyValue{Value: val, Level: level}
	}
	p.Policies = out
	p.GroupIDs = slices.Compact(slices.Sorted(slices.Values(p.GroupIDs)))
	return "", ""
}

// ---- API ----

func (s *Server) browserRoutes(mux *http.ServeMux) {
	view := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermDevicesView, 0, s.browserGate(h)) }
	manage := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermConfigManage, 0, s.browserGate(h)) }
	mux.Handle("GET /api/v1/browsers/catalog/{browser}", view(s.handleBrowserCatalog))
	mux.Handle("GET /api/v1/browsers/catalog/{browser}/policies/{name}", view(s.handleBrowserPolicyInfo))
	mux.Handle("GET /api/v1/browsers/profiles", view(s.handleListBrowserProfiles))
	mux.Handle("POST /api/v1/browsers/profiles", manage(s.handleCreateBrowserProfile))
	mux.Handle("GET /api/v1/browsers/profiles/{id}", view(s.handleGetBrowserProfile))
	mux.Handle("PUT /api/v1/browsers/profiles/{id}", manage(s.handleUpdateBrowserProfile))
	mux.Handle("DELETE /api/v1/browsers/profiles/{id}", manage(s.handleDeleteBrowserProfile))
	mux.Handle("POST /api/v1/browsers/profiles/{id}/apply", manage(s.handleApplyBrowserProfile))
	mux.Handle("GET /api/v1/devices/{id}/browser-profiles", view(s.handleDeviceBrowserProfiles))
}

// browserGate answers 404 module_disabled while the module is off.
func (s *Server) browserGate(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.browserModuleOn(r.Context()) {
			apiError(w, http.StatusNotFound, "module_disabled")
			return
		}
		h(w, r)
	}
}

func catalogLang(r *http.Request) string {
	if strings.HasPrefix(r.URL.Query().Get("lang"), "nl") {
		return "nl"
	}
	return "en"
}

type catalogCategoryView struct {
	ID     string `json:"id"`
	Parent string `json:"parent,omitempty"`
	Name   string `json:"name"`
}

type catalogOptionView struct {
	Value any    `json:"value"`
	Label string `json:"label"`
}

type catalogPolicyView struct {
	Name        string              `json:"name"`
	Category    string              `json:"category"`
	Type        string              `json:"type"`
	Caption     string              `json:"caption"`
	Options     []catalogOptionView `json:"options,omitempty"`
	Min         *int64              `json:"min,omitempty"`
	Max         *int64              `json:"max,omitempty"`
	Recommended bool                `json:"recommended,omitempty"`
	Since       string              `json:"since,omitempty"`
	Deprecated  bool                `json:"deprecated,omitempty"`
	DomainOnly  bool                `json:"domainOnly,omitempty"`
	Example     any                 `json:"example,omitempty"`
	// Explain is only filled in for a single policy.
	Explain string `json:"explain,omitempty"`
}

type catalogView struct {
	Browser    string                `json:"browser"`
	Version    string                `json:"version"`
	Categories []catalogCategoryView `json:"categories"`
	Policies   []catalogPolicyView   `json:"policies"`
}

func browserPolicyView(p *browsercatalog.Policy, lang string) catalogPolicyView {
	v := catalogPolicyView{Name: p.Name, Category: p.Category, Type: p.Type, Caption: p.Caption.In(lang), Min: p.Min, Max: p.Max,
		Recommended: p.Recommended, Since: p.Since, Deprecated: p.Deprecated, DomainOnly: p.DomainOnly, Example: p.Example}
	for _, o := range p.Options {
		v.Options = append(v.Options, catalogOptionView{Value: o.Value, Label: o.Label.In(lang)})
	}
	return v
}

func (s *Server) loadCatalog(w http.ResponseWriter, r *http.Request) (*browsercatalog.Catalog, bool) {
	b := r.PathValue("browser")
	if !slices.Contains(browsercatalog.Browsers, b) {
		apiError(w, http.StatusNotFound, "not_found")
		return nil, false
	}
	c, err := browsercatalog.Get(b)
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	return c, true
}

func (s *Server) handleBrowserCatalog(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadCatalog(w, r)
	if !ok {
		return
	}
	lang := catalogLang(r)
	out := catalogView{Browser: c.Browser, Version: c.Version, Categories: make([]catalogCategoryView, 0, len(c.Categories)),
		Policies: make([]catalogPolicyView, 0, len(c.Policies))}
	for _, cat := range c.Categories {
		out.Categories = append(out.Categories, catalogCategoryView{ID: cat.ID, Parent: cat.Parent, Name: cat.Name.In(lang)})
	}
	for i := range c.Policies {
		out.Policies = append(out.Policies, browserPolicyView(&c.Policies[i], lang))
	}
	// The catalog only changes with a FleetWarden update.
	w.Header().Set("Cache-Control", "private, max-age=3600")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleBrowserPolicyInfo(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadCatalog(w, r)
	if !ok {
		return
	}
	p, ok := c.Policy(r.PathValue("name"))
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	lang := catalogLang(r)
	v := browserPolicyView(p, lang)
	v.Explain = p.Explain.In(lang)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	writeJSON(w, http.StatusOK, v)
}

type browserProfileList struct {
	Items    []store.BrowserProfile `json:"items"`
	Versions map[string]string      `json:"versions"` // catalog version per browser
}

func (s *Server) handleListBrowserProfiles(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListBrowserProfiles(r.Context(), s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	versions := map[string]string{}
	for _, b := range browsercatalog.Browsers {
		if c, err := browsercatalog.Get(b); err == nil {
			versions[b] = c.Version
		}
	}
	writeJSON(w, http.StatusOK, browserProfileList{Items: list, Versions: versions})
}

type browserProfileReq struct {
	Name        string                              `json:"name"`
	Description string                              `json:"description"`
	Browser     string                              `json:"browser"`
	Policies    map[string]store.BrowserPolicyValue `json:"policies"`
	Enabled     *bool                               `json:"enabled"`
	GroupIDs    *[]int64                            `json:"groupIds"`
	Priority    *int                                `json:"priority"`
}

func (s *Server) browserProfileFromReq(w http.ResponseWriter, r *http.Request, req browserProfileReq, p *store.BrowserProfile) bool {
	p.Name, p.Description = req.Name, req.Description
	if req.Policies != nil {
		p.Policies = req.Policies
	}
	if req.Enabled != nil {
		p.Enabled = *req.Enabled
	}
	if req.GroupIDs != nil {
		p.GroupIDs = *req.GroupIDs
	}
	if req.Priority != nil {
		p.Priority = *req.Priority
	}
	if bad, policy := validateBrowserProfile(p); bad != "" {
		if policy == "" {
			apiError(w, http.StatusBadRequest, bad)
		} else {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": bad, "detail": policy})
		}
		return false
	}
	for _, id := range p.GroupIDs {
		if _, err := s.st.GroupByID(r.Context(), id); err != nil {
			apiError(w, http.StatusBadRequest, "unknown_group")
			return false
		}
	}
	return true
}

// decodeBrowserReq reads a request with numbers kept exact.
func decodeBrowserReq(w http.ResponseWriter, r *http.Request, req *browserProfileReq) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	dec.UseNumber()
	if err := dec.Decode(req); err != nil {
		apiError(w, http.StatusBadRequest, "invalid_json")
		return false
	}
	return true
}

func (s *Server) handleCreateBrowserProfile(w http.ResponseWriter, r *http.Request) {
	var req browserProfileReq
	if !decodeBrowserReq(w, r, &req) {
		return
	}
	p := store.BrowserProfile{Browser: req.Browser, Enabled: true, Priority: 100}
	if !s.browserProfileFromReq(w, r, req, &p) {
		return
	}
	u, _ := currentUser(r)
	p.CreatedBy = u.Username
	p, err := s.st.CreateBrowserProfile(r.Context(), p)
	if errors.Is(err, store.ErrConflict) {
		apiError(w, http.StatusConflict, "profile_exists")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "browser.profile.create", p.Name, true, map[string]any{"browser": p.Browser, "policies": len(p.Policies), "groups": p.GroupIDs})
	s.pushConfigsSoon()
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) loadBrowserProfile(w http.ResponseWriter, r *http.Request) (store.BrowserProfile, bool) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return store.BrowserProfile{}, false
	}
	p, err := s.st.BrowserProfileByID(r.Context(), id, s.scope(r))
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "not_found")
		return p, false
	}
	if err != nil {
		s.internalError(w, r, err)
		return p, false
	}
	return p, true
}

type browserProfileView struct {
	Profile store.BrowserProfile       `json:"profile"`
	Devices []store.DeviceBrowserState `json:"devices"`
}

func (s *Server) handleGetBrowserProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadBrowserProfile(w, r)
	if !ok {
		return
	}
	devs, err := s.st.BrowserProfileDevices(r.Context(), p.ID, s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i := range devs {
		devs[i].Online = s.hub.online(devs[i].DeviceID)
		if !p.Enabled {
			devs[i].State = "disabled"
		}
	}
	writeJSON(w, http.StatusOK, browserProfileView{Profile: p, Devices: devs})
}

func (s *Server) handleUpdateBrowserProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadBrowserProfile(w, r)
	if !ok {
		return
	}
	var req browserProfileReq
	if !decodeBrowserReq(w, r, &req) {
		return
	}
	if req.Browser != "" && req.Browser != p.Browser {
		apiError(w, http.StatusBadRequest, "browser_cannot_change")
		return
	}
	if !s.browserProfileFromReq(w, r, req, &p) {
		return
	}
	u, _ := currentUser(r)
	p.UpdatedBy = u.Username
	p, err := s.st.UpdateBrowserProfile(r.Context(), p)
	switch {
	case errors.Is(err, store.ErrConflict):
		apiError(w, http.StatusConflict, "profile_exists")
		return
	case errors.Is(err, store.ErrNotFound):
		apiError(w, http.StatusNotFound, "not_found")
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "browser.profile.update", p.Name, true, map[string]any{"id": p.ID, "revision": p.Revision, "enabled": p.Enabled,
		"policies": len(p.Policies), "groups": p.GroupIDs})
	s.pushConfigsSoon()
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleDeleteBrowserProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadBrowserProfile(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteBrowserProfile(r.Context(), p.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "browser.profile.delete", p.Name, true, map[string]any{"id": p.ID})
	s.pushConfigsSoon()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleApplyBrowserProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadBrowserProfile(w, r)
	if !ok {
		return
	}
	devs, err := s.st.BrowserProfileDevices(r.Context(), p.ID, s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	ids := make([]string, 0, len(devs))
	for _, d := range devs {
		ids = append(ids, d.DeviceID)
	}
	s.pushConfigPolicies(r.Context(), ids)
	sent := 0
	for _, id := range ids {
		if s.hub.send(id, agentproto.TypeConfigApply, nil) {
			sent++
		}
	}
	s.audit(r, "browser.profile.apply", p.Name, true, map[string]any{"id": p.ID, "devices": sent})
	writeJSON(w, http.StatusOK, applyResult{Sent: sent})
}

func (s *Server) handleDeviceBrowserProfiles(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceInScope(w, r)
	if !ok {
		return
	}
	items, err := s.st.DeviceBrowserProfiles(r.Context(), d.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
