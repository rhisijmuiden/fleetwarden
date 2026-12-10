package server

// Endpoint Management: policies built with a wizard (see package epm). A
// policy is compiled into configurations and one profile that belong to it;
// the configuration scheduler sends them to the agents like any other.

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/auth"
	"github.com/rhisijmuiden/fleetwarden/internal/epm"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// moduleOn reports whether a module is switched on: steps of modules that
// are off are not offered and cannot be saved.
func (s *Server) moduleOn(key string) bool { return s.mods.On(key) }

func (s *Server) endpointRoutes(mux *http.ServeMux) {
	view := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermDevicesView, 0, h) }
	manage := func(h http.HandlerFunc) http.Handler { return s.authed(auth.PermConfigManage, 0, h) }
	mux.Handle("GET /api/v1/endpoint/policies", view(s.epHandleListPolicies))
	mux.Handle("POST /api/v1/endpoint/policies", manage(s.epHandleCreatePolicy))
	mux.Handle("POST /api/v1/endpoint/preview", manage(s.epHandlePreviewPolicy))
	mux.Handle("GET /api/v1/endpoint/policies/{id}", view(s.epHandleGetPolicy))
	mux.Handle("PUT /api/v1/endpoint/policies/{id}", manage(s.epHandleUpdatePolicy))
	mux.Handle("DELETE /api/v1/endpoint/policies/{id}", manage(s.epHandleDeletePolicy))
	mux.Handle("POST /api/v1/endpoint/policies/{id}/apply", manage(s.epHandleApplyPolicy))
}

// epStepView tells the wizard which steps exist and which it may offer.
type epStepView struct {
	Key       string   `json:"key"`
	Module    string   `json:"module"`
	Platforms []string `json:"platforms"`
	Kinds     []string `json:"kinds"`     // device kinds it is for; empty: every kind
	Available bool     `json:"available"` // its module is on
}

func (s *Server) epStepViews() []epStepView {
	out := []epStepView{}
	for _, st := range epm.Steps() {
		out = append(out, epStepView{Key: st.Key, Module: st.Module, Platforms: st.Platforms, Kinds: kinds(st.Kinds), Available: s.moduleOn(st.Module)})
	}
	return out
}

func kinds(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

type epPolicyList struct {
	Items []store.EndpointPolicy `json:"items"`
	Steps []epStepView           `json:"steps"`
	// Levels are the device control levels per platform and device kind.
	Levels map[string]map[string][]string `json:"levels"`
}

// epHideAnswers clears the answers for users who may not see configuration
// settings (they can hold names of servers and accounts).
func epHideAnswers(r *http.Request, p *store.EndpointPolicy) {
	if !canSeeSettings(r) {
		p.Answers = map[string]json.RawMessage{}
	}
}

func (s *Server) epHandleListPolicies(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListEndpointPolicies(r.Context(), s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i := range list {
		epHideAnswers(r, &list[i])
	}
	writeJSON(w, http.StatusOK, epPolicyList{Items: list, Steps: s.epStepViews(), Levels: agentproto.DeviceAccessLevels})
}

type epPolicyReq struct {
	Name        string                     `json:"name"`
	Description string                     `json:"description"`
	Platform    string                     `json:"platform"`
	DeviceKind  *string                    `json:"deviceKind"`
	Template    string                     `json:"template"`
	Answers     map[string]json.RawMessage `json:"answers"`
	Enabled     *bool                      `json:"enabled"`
	GroupIDs    []int64                    `json:"groupIds"`
	Priority    *int                       `json:"priority"`
}

// epPreviewItem is one configuration a policy makes.
type epPreviewItem struct {
	Key      string          `json:"key"`
	Step     string          `json:"step"`
	Name     string          `json:"name"`
	Type     string          `json:"type"`
	Settings json.RawMessage `json:"settings"`
}

// epCompilePolicy checks a policy and turns it into configurations. It
// answers the request itself when something is wrong.
func (s *Server) epCompilePolicy(w http.ResponseWriter, p *store.EndpointPolicy) ([]store.PolicyConfig, []epPreviewItem, bool) {
	p.Name = cleanText(p.Name, 150)
	p.Description = cleanText(p.Description, 1000)
	p.Template = cleanText(p.Template, 40)
	switch {
	case p.Name == "":
		apiError(w, http.StatusBadRequest, "invalid_name")
		return nil, nil, false
	case !validPlatform(p.Platform):
		apiError(w, http.StatusBadRequest, "invalid_platform")
		return nil, nil, false
	case !epm.ValidKind(p.DeviceKind):
		apiError(w, http.StatusBadRequest, "invalid_device_kind")
		return nil, nil, false
	case p.Priority < 0 || p.Priority > 1000:
		apiError(w, http.StatusBadRequest, "invalid_priority")
		return nil, nil, false
	case len(p.Answers) == 0:
		apiError(w, http.StatusBadRequest, "no_steps")
		return nil, nil, false
	}
	compiled, err := epm.Compile(p.Platform, p.DeviceKind, p.Answers, s.moduleOn)
	var se *epm.StepError
	if errors.As(err, &se) {
		code := "invalid_step"
		switch {
		case errors.Is(err, epm.ErrModuleOff):
			code = "module_disabled"
		case errors.Is(err, epm.ErrWrongKind):
			code = "step_wrong_kind"
		}
		apiErrorDetail(w, http.StatusBadRequest, code, se.Step)
		return nil, nil, false
	}
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid_step")
		return nil, nil, false
	}
	var configs []store.PolicyConfig
	var preview []epPreviewItem
	for _, c := range compiled {
		// The same checks as a configuration made by hand.
		cfg := store.Configuration{Name: p.Name + " · " + c.Label, Type: c.Type, Platform: p.Platform, Settings: c.Settings}
		if bad := validateConfig(&cfg); bad != "" {
			apiErrorDetail(w, http.StatusBadRequest, bad, c.Step)
			return nil, nil, false
		}
		configs = append(configs, store.PolicyConfig{Key: c.Key(), Name: cfg.Name, Type: c.Type, Settings: cfg.Settings})
		preview = append(preview, epPreviewItem{Key: c.Key(), Step: c.Step, Name: cfg.Name, Type: c.Type, Settings: cfg.Settings})
	}
	// Keep the answers as the server read them.
	for k, v := range p.Answers {
		var x any
		if json.Unmarshal(v, &x) != nil {
			apiErrorDetail(w, http.StatusBadRequest, "invalid_step", k)
			return nil, nil, false
		}
		p.Answers[k], _ = json.Marshal(x)
	}
	return configs, preview, true
}

func (s *Server) epPolicyFromReq(w http.ResponseWriter, r *http.Request, req epPolicyReq, p *store.EndpointPolicy) bool {
	p.Name, p.Description, p.Template, p.Answers = req.Name, req.Description, req.Template, req.Answers
	if req.DeviceKind != nil {
		p.DeviceKind = *req.DeviceKind
	}
	if req.Enabled != nil {
		p.Enabled = *req.Enabled
	}
	if req.Priority != nil {
		p.Priority = *req.Priority
	}
	p.GroupIDs = slices.Compact(slices.Sorted(slices.Values(req.GroupIDs)))
	for _, g := range p.GroupIDs {
		if _, err := s.st.GroupByID(r.Context(), g); err != nil {
			apiError(w, http.StatusBadRequest, "unknown_group")
			return false
		}
	}
	return true
}

func (s *Server) epHandlePreviewPolicy(w http.ResponseWriter, r *http.Request) {
	var req epPolicyReq
	if !decode(w, r, &req) {
		return
	}
	p := store.EndpointPolicy{Platform: req.Platform, Enabled: true, Priority: 100}
	if !s.epPolicyFromReq(w, r, req, &p) {
		return
	}
	if _, preview, ok := s.epCompilePolicy(w, &p); ok {
		writeJSON(w, http.StatusOK, map[string]any{"items": preview})
	}
}

func (s *Server) epSavePolicy(w http.ResponseWriter, r *http.Request, p store.EndpointPolicy, configs []store.PolicyConfig, action string, status int) {
	u, _ := currentUser(r)
	p, err := s.st.SaveEndpointPolicy(r.Context(), p, configs, u.Username)
	switch {
	case errors.Is(err, store.ErrConflict):
		apiError(w, http.StatusConflict, "policy_exists")
		return
	case errors.Is(err, store.ErrNotFound):
		apiError(w, http.StatusNotFound, "not_found")
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	steps := make([]string, 0, len(p.Answers))
	for k := range p.Answers {
		steps = append(steps, k)
	}
	slices.Sort(steps)
	s.audit(r, action, p.Name, true, map[string]any{"id": p.ID, "platform": p.Platform, "deviceKind": p.DeviceKind, "steps": steps, "groups": p.GroupIDs, "enabled": p.Enabled})
	s.pushConfigsSoon()
	writeJSON(w, status, p)
}

func (s *Server) epHandleCreatePolicy(w http.ResponseWriter, r *http.Request) {
	var req epPolicyReq
	if !decode(w, r, &req) {
		return
	}
	p := store.EndpointPolicy{Platform: req.Platform, Enabled: true, Priority: 100}
	if !s.epPolicyFromReq(w, r, req, &p) {
		return
	}
	configs, _, ok := s.epCompilePolicy(w, &p)
	if !ok {
		return
	}
	s.epSavePolicy(w, r, p, configs, "endpoint.policy.create", http.StatusCreated)
}

func (s *Server) epLoadPolicy(w http.ResponseWriter, r *http.Request) (store.EndpointPolicy, bool) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return store.EndpointPolicy{}, false
	}
	p, err := s.st.EndpointPolicyByID(r.Context(), id, s.scope(r))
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

type epPolicyView struct {
	Policy  store.EndpointPolicy           `json:"policy"`
	Devices []store.PolicyDeviceState      `json:"devices"`
	Steps   []epStepView                   `json:"steps"`
	Levels  map[string]map[string][]string `json:"levels"`
}

func (s *Server) epHandleGetPolicy(w http.ResponseWriter, r *http.Request) {
	p, ok := s.epLoadPolicy(w, r)
	if !ok {
		return
	}
	devs, err := s.st.EndpointPolicyDevices(r.Context(), p.ID, s.scope(r))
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
	epHideAnswers(r, &p)
	writeJSON(w, http.StatusOK, epPolicyView{Policy: p, Devices: devs, Steps: s.epStepViews(), Levels: agentproto.DeviceAccessLevels})
}

func (s *Server) epHandleUpdatePolicy(w http.ResponseWriter, r *http.Request) {
	p, ok := s.epLoadPolicy(w, r)
	if !ok {
		return
	}
	var req epPolicyReq
	if !decode(w, r, &req) {
		return
	}
	if req.Platform != "" && req.Platform != p.Platform {
		apiError(w, http.StatusBadRequest, "platform_cannot_change")
		return
	}
	if !s.epPolicyFromReq(w, r, req, &p) {
		return
	}
	configs, _, ok := s.epCompilePolicy(w, &p)
	if !ok {
		return
	}
	s.epSavePolicy(w, r, p, configs, "endpoint.policy.update", http.StatusOK)
}

func (s *Server) epHandleDeletePolicy(w http.ResponseWriter, r *http.Request) {
	p, ok := s.epLoadPolicy(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteEndpointPolicy(r.Context(), p.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "endpoint.policy.delete", p.Name, true, map[string]any{"id": p.ID})
	s.pushConfigsSoon()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) epHandleApplyPolicy(w http.ResponseWriter, r *http.Request) {
	p, ok := s.epLoadPolicy(w, r)
	if !ok {
		return
	}
	devs, err := s.st.EndpointPolicyDevices(r.Context(), p.ID, s.scope(r))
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
	s.audit(r, "endpoint.policy.apply", p.Name, true, map[string]any{"id": p.ID, "devices": sent})
	writeJSON(w, http.StatusOK, applyResult{Sent: sent})
}
