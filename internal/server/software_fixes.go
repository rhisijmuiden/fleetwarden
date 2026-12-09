package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
	"github.com/rhisijmuiden/fleetwarden/internal/vulndb"
)

// Software and Security together: a package of the library fixes the open
// CVEs of a program when it is that program (the same winget ID, or the
// same product by name) and brings at least the fixed version. The library
// shows what each package fixes; "Roll out fix" deploys it to the affected
// devices, and the Security settings can do that automatically.

type packageFix struct {
	PackageID int64    `json:"packageId"`
	CVEs      int      `json:"cves"`
	Devices   int      `json:"devices"`
	Severity  string   `json:"severity"`
	KEV       bool     `json:"kev"`
	Top       []string `json:"top"`
	deviceIDs []string
	cveIDs    map[string]string // CVE -> severity
}

var severityRank = map[string]int{"none": 0, "low": 1, "medium": 2, "high": 3, "critical": 4}

// packageFixes says, per package, which open program CVEs it fixes.
func (s *Server) packageFixes(ctx context.Context, sc store.Scope) (map[int64]*packageFix, error) {
	out := map[int64]*packageFix{}
	if !s.mods.On(modules.Security) {
		return out, nil
	}
	rows, err := s.st.OpenProgramVulns(ctx, sc)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	pkgs, err := s.st.ListSoftwarePackages(ctx, store.Scope{All: true})
	if err != nil {
		return nil, err
	}
	for _, p := range pkgs {
		if p.Platform != "windows" || p.Source == store.SourceM365 {
			continue
		}
		name := ""
		if p.Source != store.SourceWinget {
			name = p.DetectName
			if name == "" {
				name = p.Name
			}
			if pr, ok := vulndb.MatchProgram(name); ok {
				name = pr.Name
			}
		}
		devs := map[string]bool{}
		f := &packageFix{PackageID: p.ID, Severity: "none", cveIDs: map[string]string{}}
		for _, r := range rows {
			if r.Platform != p.Platform {
				continue
			}
			match := (p.Source == store.SourceWinget && p.WingetID != "" && slices.Contains(r.FixRef, p.WingetID)) || (name != "" && sameProduct(name, r.Product))
			if !match {
				continue
			}
			// A package pinned to a version below the fix does not fix it.
			if p.Version != "" && r.Fixed != "" && vulndb.CompareProgram(p.Version, r.Fixed) < 0 {
				continue
			}
			devs[r.DeviceID] = true
			f.cveIDs[r.CVE] = r.Severity
			f.KEV = f.KEV || r.KEV
			if severityRank[r.Severity] > severityRank[f.Severity] {
				f.Severity = r.Severity
			}
		}
		if len(devs) == 0 {
			continue
		}
		for id := range devs {
			f.deviceIDs = append(f.deviceIDs, id)
		}
		sort.Strings(f.deviceIDs)
		f.Devices, f.CVEs = len(devs), len(f.cveIDs)
		cves := make([]string, 0, len(f.cveIDs))
		for c := range f.cveIDs {
			cves = append(cves, c)
		}
		sort.Slice(cves, func(i, j int) bool {
			a, b := severityRank[f.cveIDs[cves[i]]], severityRank[f.cveIDs[cves[j]]]
			if a != b {
				return a > b
			}
			return cves[i] > cves[j]
		})
		f.Top = cves[:min(5, len(cves))]
		out[p.ID] = f
	}
	return out, nil
}

func (s *Server) handlePackageFixes(w http.ResponseWriter, r *http.Request) {
	fixes, err := s.packageFixes(r.Context(), s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := []*packageFix{}
	for _, f := range fixes {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PackageID < out[j].PackageID })
	writeJSON(w, http.StatusOK, out)
}

// handleRolloutPackageFix deploys a package to the devices (in scope) with
// open CVEs it fixes.
func (s *Server) handleRolloutPackageFix(w http.ResponseWriter, r *http.Request) {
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
	fixes, err := s.packageFixes(r.Context(), s.scope(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	f := fixes[id]
	if f == nil {
		apiError(w, http.StatusConflict, "nothing_to_fix")
		return
	}
	u, _ := currentUser(r)
	depID, jobs, err := s.createFixDeployment(r.Context(), p, f.deviceIDs, "Vulnerability fix: ", u.Username)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "vulnerabilities.fix", p.Name, true, map[string]any{"deployment": depID, "devices": jobs, "cves": f.CVEs})
	writeJSON(w, http.StatusCreated, map[string]any{"id": depID, "jobs": jobs})
}

func (s *Server) createFixDeployment(ctx context.Context, p store.SoftwarePackage, devices []string, prefix, by string) (int64, int, error) {
	pid := p.ID
	d := store.NewDeployment{Deployment: store.Deployment{Action: agentproto.ActionInstall, PackageID: &pid, Platform: p.Platform,
		Name: cleanText(prefix+p.Name, 200), ExpireDays: 7, RequestedBy: by, StartAt: s.now()}, DeviceIDs: devices}
	id, jobs, err := s.st.CreateDeployment(ctx, d)
	if err == nil && jobs > 0 {
		go s.sendSoftwareJobs(context.WithoutCancel(ctx), s.hub.onlineIDs())
	}
	return id, jobs, err
}

// autoFixVulns rolls out library packages that fix open CVEs at or above
// the configured severity (or on CISA's KEV list), once a day per device.
func (s *Server) autoFixVulns(ctx context.Context) error {
	set := s.loadVulnSettings(ctx)
	if !set.AutoFix || !s.mods.On(modules.Software) {
		return nil
	}
	s.vulns.mu.Lock()
	due := s.now().Sub(s.vulns.lastAutoFix) >= 15*time.Minute
	if due {
		s.vulns.lastAutoFix = s.now()
	}
	s.vulns.mu.Unlock()
	if !due {
		return nil
	}
	min := severityRank[set.AutoFixSeverity]
	fixes, err := s.packageFixes(ctx, store.Scope{All: true})
	if err != nil {
		return err
	}
	ids := make([]int64, 0, len(fixes))
	for id := range fixes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		f := fixes[id]
		if severityRank[f.Severity] < min && !(set.AutoFixKEV && f.KEV) {
			continue
		}
		recent, err := s.st.DevicesWithRecentPackageJob(ctx, id, s.now().Add(-24*time.Hour))
		if err != nil {
			return err
		}
		var targets []string
		for _, d := range f.deviceIDs {
			if !recent[d] {
				targets = append(targets, d)
			}
		}
		if len(targets) == 0 {
			continue
		}
		p, err := s.st.SoftwarePackageByID(ctx, id)
		if err != nil {
			continue
		}
		depID, jobs, err := s.createFixDeployment(ctx, p, targets, "Automatic vulnerability fix: ", "security")
		if err != nil {
			return err
		}
		s.log.Info("automatic vulnerability fix", "package", p.Name, "deployment", depID, "devices", jobs, "cves", f.CVEs)
	}
	return nil
}

// sameProduct reports whether a package's program name is the vulnerable
// product: equal, or the product followed by a version or edition
// ("7-Zip" and "7-Zip 24.09 (x64)", not "Git" and "GitHub Desktop").
func sameProduct(name, product string) bool {
	n, p := strings.ToLower(strings.TrimSpace(name)), strings.ToLower(product)
	if p == "" || !strings.HasPrefix(n, p) {
		return false
	}
	rest := n[len(p):]
	return rest == "" || rest[0] == ' ' || rest[0] == '('
}
