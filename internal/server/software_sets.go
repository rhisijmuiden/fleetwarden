package server

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// Software sets: a list of packages ("Standard workstation") linked to
// device groups. Each package of a set gets one ongoing deployment that the
// set keeps: devices that join a group get the whole set, a package with a
// new version goes out again, and packages or groups taken out of the set
// stop (jobs that did not start are cancelled; installed software stays).

const (
	maxSetPackages = 50
	maxSetGroups   = 100
)

type setView struct {
	store.SoftwareSet
	Packages    []setPackage        `json:"packages"`
	Groups      []store.GroupRef    `json:"groups"`
	Compliance  store.SetCompliance `json:"compliance"`
	Deployments []store.Deployment  `json:"deployments"`
}

type setPackage struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Source   string `json:"source"`
}

func (s *Server) setView(ctx context.Context, x store.SoftwareSet, sc store.Scope) (setView, error) {
	v := setView{SoftwareSet: x, Packages: []setPackage{}, Groups: []store.GroupRef{}}
	for _, id := range x.PackageIDs {
		p, err := s.st.SoftwarePackageByID(ctx, id)
		if err != nil {
			continue
		}
		v.Packages = append(v.Packages, setPackage{ID: p.ID, Name: p.Name, Platform: p.Platform, Source: p.Source})
	}
	for _, id := range x.GroupIDs {
		if g, err := s.st.GroupByID(ctx, id); err == nil {
			v.Groups = append(v.Groups, store.GroupRef{ID: g.ID, Name: g.Name})
		}
	}
	var err error
	if v.Deployments, err = s.st.SetDeployments(ctx, x.ID, sc); err != nil {
		return v, err
	}
	v.Compliance, err = s.st.SoftwareSetCompliance(ctx, x.ID, sc)
	return v, err
}

func (s *Server) handleListSoftwareSets(w http.ResponseWriter, r *http.Request) {
	sets, err := s.st.ListSoftwareSets(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	sc := s.scope(r)
	out := []setView{}
	for _, x := range sets {
		v, err := s.setView(r.Context(), x, sc)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

// validSet checks a set from the API; it returns an error code.
func (s *Server) validSet(r *http.Request, x *store.SoftwareSet) string {
	x.Name = cleanText(x.Name, 200)
	x.Description = cleanText(x.Description, 1000)
	if x.Name == "" {
		return "invalid_name"
	}
	if len(x.PackageIDs) == 0 || len(x.PackageIDs) > maxSetPackages || len(x.GroupIDs) > maxSetGroups {
		return "invalid_set"
	}
	var pkgs []int64
	for _, id := range x.PackageIDs {
		if slices.Contains(pkgs, id) {
			continue
		}
		if _, err := s.st.SoftwarePackageByID(r.Context(), id); err != nil {
			return "unknown_package"
		}
		pkgs = append(pkgs, id)
	}
	x.PackageIDs = pkgs
	sc := s.scope(r)
	var groups []int64
	for _, g := range x.GroupIDs {
		if slices.Contains(groups, g) {
			continue
		}
		if !sc.Allows(g) {
			return "forbidden"
		}
		if _, err := s.st.GroupByID(r.Context(), g); err != nil {
			return "unknown_group"
		}
		groups = append(groups, g)
	}
	x.GroupIDs = groups
	return ""
}

func setError(w http.ResponseWriter, code string) {
	status := http.StatusBadRequest
	if code == "forbidden" {
		status = http.StatusForbidden
	}
	apiError(w, status, code)
}

func (s *Server) handleCreateSoftwareSet(w http.ResponseWriter, r *http.Request) {
	var x store.SoftwareSet
	if !decode(w, r, &x) {
		return
	}
	if bad := s.validSet(r, &x); bad != "" {
		setError(w, bad)
		return
	}
	u, _ := currentUser(r)
	x.CreatedBy = u.Username
	saved, err := s.st.CreateSoftwareSet(r.Context(), x)
	if errors.Is(err, store.ErrConflict) {
		apiError(w, http.StatusConflict, "set_exists")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.syncSoftwareSet(r.Context(), saved, u.Username); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "software.set.create", saved.Name, true, map[string]any{"packages": len(saved.PackageIDs), "groups": saved.GroupIDs})
	v, _ := s.setView(r.Context(), saved, s.scope(r))
	writeJSON(w, http.StatusCreated, v)
}

// setInScope loads a set the caller may change: all its groups in scope.
func (s *Server) setInScope(w http.ResponseWriter, r *http.Request) (store.SoftwareSet, bool) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, http.StatusNotFound, "not_found")
		return store.SoftwareSet{}, false
	}
	x, err := s.st.SoftwareSetByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, http.StatusNotFound, "not_found")
		return x, false
	}
	if err != nil {
		s.internalError(w, r, err)
		return x, false
	}
	sc := s.scope(r)
	for _, g := range x.GroupIDs {
		if !sc.Allows(g) {
			apiError(w, http.StatusForbidden, "forbidden")
			return x, false
		}
	}
	return x, true
}

func (s *Server) handleUpdateSoftwareSet(w http.ResponseWriter, r *http.Request) {
	old, ok := s.setInScope(w, r)
	if !ok {
		return
	}
	var x store.SoftwareSet
	if !decode(w, r, &x) {
		return
	}
	x.ID = old.ID
	if bad := s.validSet(r, &x); bad != "" {
		setError(w, bad)
		return
	}
	saved, err := s.st.UpdateSoftwareSet(r.Context(), x)
	if errors.Is(err, store.ErrConflict) {
		apiError(w, http.StatusConflict, "set_exists")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	u, _ := currentUser(r)
	if err := s.syncSoftwareSet(r.Context(), saved, u.Username); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "software.set.update", saved.Name, true, map[string]any{"packages": len(saved.PackageIDs), "groups": saved.GroupIDs})
	v, _ := s.setView(r.Context(), saved, s.scope(r))
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleDeleteSoftwareSet(w http.ResponseWriter, r *http.Request) {
	x, ok := s.setInScope(w, r)
	if !ok {
		return
	}
	u, _ := currentUser(r)
	deps, err := s.st.SetDeployments(r.Context(), x.ID, store.Scope{All: true})
	if err == nil {
		for _, d := range deps {
			if err = s.st.CancelDeployment(r.Context(), d.ID, u.Username, store.Scope{All: true}); err != nil {
				break
			}
		}
	}
	if err == nil {
		err = s.st.DeleteSoftwareSet(r.Context(), x.ID)
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "software.set.delete", x.Name, true, nil)
	w.WriteHeader(http.StatusNoContent)
}

// syncSoftwareSet makes the set's deployments match its packages and groups.
func (s *Server) syncSoftwareSet(ctx context.Context, x store.SoftwareSet, by string) error {
	deps, err := s.st.SetDeployments(ctx, x.ID, store.Scope{All: true})
	if err != nil {
		return err
	}
	have := map[int64]store.Deployment{}
	for _, d := range deps {
		if d.PackageID == nil || !slices.Contains(x.PackageIDs, *d.PackageID) {
			if err := s.st.CancelDeployment(ctx, d.ID, by, store.Scope{All: true}); err != nil {
				return err
			}
			continue
		}
		have[*d.PackageID] = d
	}
	for _, id := range x.PackageIDs {
		if d, ok := have[id]; ok {
			if !slices.Equal(d.GroupIDs, x.GroupIDs) {
				if err := s.st.SetDeploymentGroups(ctx, d.ID, x.GroupIDs); err != nil {
					return err
				}
			}
			continue
		}
		p, err := s.st.SoftwarePackageByID(ctx, id)
		if err != nil {
			return err
		}
		setID := x.ID
		pid := p.ID
		nd := store.NewDeployment{Deployment: store.Deployment{Action: agentproto.ActionInstall, PackageID: &pid, Platform: p.Platform,
			Name: cleanText(x.Name+": "+p.Name, 200), GroupIDs: x.GroupIDs, Ongoing: true, ExpireDays: 30, RequestedBy: by,
			StartAt: s.now(), SetID: &setID}}
		if _, _, err := s.st.CreateDeployment(ctx, nd); err != nil {
			return err
		}
	}
	go s.sendSoftwareJobs(context.WithoutCancel(ctx), s.hub.onlineIDs())
	return nil
}
