package server

// Software templates: built-in recipes plus the administrators' own, with
// import and export as JSON files.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/store"
	"github.com/rhisijmuiden/fleetwarden/internal/swtemplates"
)

const maxOwnTemplates = 500

type templatesView struct {
	Templates []swtemplates.Template `json:"templates"`
}

// allTemplates returns the built-in and own templates; own templates that
// no longer load are skipped.
func (s *Server) allTemplates(r *http.Request) ([]swtemplates.Template, error) {
	out := swtemplates.Builtin()
	rows, err := s.st.ListSoftwareTemplates(r.Context())
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		var t swtemplates.Template
		if json.Unmarshal(row.Body, &t) != nil {
			continue
		}
		t.Key, t.Builtin = row.Key, false
		out = append(out, t)
	}
	return out, nil
}

func (s *Server) templateByKey(r *http.Request, key string) (swtemplates.Template, bool, error) {
	if t, ok := swtemplates.BuiltinByKey(key); ok {
		return t, true, nil
	}
	row, err := s.st.SoftwareTemplateByKey(r.Context(), key)
	if errors.Is(err, store.ErrNotFound) {
		return swtemplates.Template{}, false, nil
	}
	if err != nil {
		return swtemplates.Template{}, false, err
	}
	var t swtemplates.Template
	if err := json.Unmarshal(row.Body, &t); err != nil {
		return t, false, nil
	}
	t.Key, t.Builtin = row.Key, false
	return t, true, nil
}

func (s *Server) handleListSoftwareTemplates(w http.ResponseWriter, r *http.Request) {
	list, err := s.allTemplates(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, templatesView{Templates: list})
}

type templatePackageReq struct {
	Values map[string]string `json:"values"`
}

// handleTemplatePackage fills in a package from a template and its option
// values. Nothing is saved: the package builder opens it.
func (s *Server) handleTemplatePackage(w http.ResponseWriter, r *http.Request) {
	t, ok, err := s.templateByKey(r, r.PathValue("key"))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	var req templatePackageReq
	if !decode(w, r, &req) {
		return
	}
	p, err := t.Package(req.Values)
	if err != nil {
		apiErrorDetail(w, http.StatusBadRequest, "invalid_option", strings.TrimPrefix(err.Error(), swtemplates.ErrInvalid.Error()+": "))
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// saveTemplate checks and stores an own template. A built-in key gets
// "-own" added, so a changed copy never hides the original.
func (s *Server) saveTemplate(r *http.Request, t swtemplates.Template) (string, string) {
	t.Key = strings.ToLower(strings.TrimSpace(t.Key))
	if _, builtin := swtemplates.BuiltinByKey(t.Key); builtin {
		t.Key += "-own"
	}
	t.Builtin = false
	t.Name = cleanText(t.Name, 200)
	t.Publisher = cleanText(t.Publisher, 200)
	if err := t.Check(); err != nil {
		return "", "invalid_template"
	}
	if _, err := t.Package(nil); err != nil {
		return "", "invalid_template"
	}
	if code := validRules(t.DetectRules); code != "" {
		return "", code
	}
	if code := validRequirements(&t.Requirements); code != "" {
		return "", code
	}
	body, err := json.Marshal(t)
	if err != nil || len(body) > 512<<10 {
		return "", "invalid_template"
	}
	u, _ := currentUser(r)
	if err := s.st.PutSoftwareTemplate(r.Context(), t.Key, body, u.Username); err != nil {
		return "", "internal"
	}
	return t.Key, ""
}

func (s *Server) ownTemplateCount(r *http.Request) (int, error) {
	rows, err := s.st.ListSoftwareTemplates(r.Context())
	return len(rows), err
}

func (s *Server) handleSaveSoftwareTemplate(w http.ResponseWriter, r *http.Request) {
	var t swtemplates.Template
	if !decode(w, r, &t) {
		return
	}
	if n, err := s.ownTemplateCount(r); err != nil || n >= maxOwnTemplates {
		apiError(w, http.StatusBadRequest, "too_many_templates")
		return
	}
	key, code := s.saveTemplate(r, t)
	if code == "internal" {
		s.internalError(w, r, errors.New("saving the template failed"))
		return
	}
	if code != "" {
		apiError(w, http.StatusBadRequest, code)
		return
	}
	s.audit(r, "software.template.save", key, true, nil)
	t2, _, _ := s.templateByKey(r, key)
	writeJSON(w, http.StatusOK, t2)
}

func (s *Server) handleDeleteSoftwareTemplate(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if _, builtin := swtemplates.BuiltinByKey(key); builtin {
		apiError(w, http.StatusBadRequest, "builtin_template")
		return
	}
	err := s.st.DeleteSoftwareTemplate(r.Context(), key)
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "software.template.delete", key, true, nil)
	w.WriteHeader(http.StatusNoContent)
}

// handleExportSoftwareTemplates writes the chosen templates (?key=, any
// number; none: all own templates) as a file.
func (s *Server) handleExportSoftwareTemplates(w http.ResponseWriter, r *http.Request) {
	keys := r.URL.Query()["key"]
	out := swtemplates.Export{Format: swtemplates.ExportFormat, Version: 1, Templates: []swtemplates.Template{}}
	if len(keys) == 0 {
		all, err := s.allTemplates(r)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		for _, t := range all {
			if !t.Builtin {
				out.Templates = append(out.Templates, t)
			}
		}
	}
	for _, k := range keys {
		t, ok, err := s.templateByKey(r, k)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if ok {
			t.Builtin = false
			out.Templates = append(out.Templates, t)
		}
	}
	w.Header().Set("Content-Disposition", `attachment; filename="fleetwarden-software-templates.json"`)
	writeJSON(w, http.StatusOK, out)
}

type templateImportResult struct {
	Imported []string `json:"imported"`
	Failed   []string `json:"failed"`
}

func (s *Server) handleImportSoftwareTemplates(w http.ResponseWriter, r *http.Request) {
	var in swtemplates.Export
	if !decode(w, r, &in) {
		return
	}
	if in.Format != swtemplates.ExportFormat || in.Version != 1 || len(in.Templates) == 0 || len(in.Templates) > 100 {
		apiError(w, http.StatusBadRequest, "invalid_template_file")
		return
	}
	n, err := s.ownTemplateCount(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if n+len(in.Templates) > maxOwnTemplates {
		apiError(w, http.StatusBadRequest, "too_many_templates")
		return
	}
	res := templateImportResult{Imported: []string{}, Failed: []string{}}
	for _, t := range in.Templates {
		key, code := s.saveTemplate(r, t)
		if code != "" {
			res.Failed = append(res.Failed, cleanText(t.Name+" ("+t.Key+")", 200))
			continue
		}
		res.Imported = append(res.Imported, key)
	}
	s.audit(r, "software.template.import", "", len(res.Imported) > 0, map[string]any{"imported": res.Imported, "failed": res.Failed})
	writeJSON(w, http.StatusOK, res)
}

// handleSupersededDevices lists the devices that have a program of a
// package this package replaces, to update them in one deployment.
func (s *Server) handleSupersededDevices(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	p, err := s.st.SoftwarePackageByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	seen := map[string]bool{}
	out := []store.InstalledDevice{}
	for _, x := range p.Supersedes {
		o, err := s.st.SoftwarePackageByID(r.Context(), x.PackageID)
		if err != nil {
			continue
		}
		name := o.DetectName
		if name == "" {
			name = o.Name
		}
		devs, err := s.st.DevicesWithSoftwarePrefix(r.Context(), s.scope(r), name, o.Platform)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		for _, d := range devs {
			if !seen[d.DeviceID] {
				seen[d.DeviceID] = true
				out = append(out, d)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}
