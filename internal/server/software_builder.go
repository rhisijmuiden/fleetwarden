package server

// Package builder on the server: validation of the builder fields of a
// package (detection rules, requirements, scripts, exit codes,
// dependencies, replaced packages) and how they go into a software job.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	maxPkgScript     = 64 << 10
	maxPkgRules      = 20
	maxPkgCodes      = 20
	maxPkgDeps       = 10
	maxPkgSupersedes = 10
)

var (
	regKeyRE   = regexp.MustCompile(`(?i)^(HKLM|HKEY_LOCAL_MACHINE|HKCR|HKEY_CLASSES_ROOT|HKU|HKEY_USERS)\\.+`)
	categoryRE = regexp.MustCompile(`^[a-z0-9-]{0,40}$`)
)

// cleanScript keeps the lines of a script but drops NUL bytes and invalid UTF-8.
func cleanScript(v string) string {
	v = strings.ReplaceAll(strings.ToValidUTF8(v, ""), "\x00", "")
	return strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n"))
}

func validDownloadURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && len(raw) <= 2000
}

// validBuilder checks and cleans the package builder fields. It returns an
// API error code, or "".
func (s *Server) validBuilder(ctx context.Context, p *store.SoftwarePackage) string {
	p.Category = strings.ToLower(cleanText(p.Category, 40))
	p.TemplateKey = cleanText(p.TemplateKey, 64)
	p.InstallCommand = cleanText(p.InstallCommand, 2000)
	p.UninstallArgs = cleanText(p.UninstallArgs, 2000)
	p.Script, p.PreScript, p.PostScript = cleanScript(p.Script), cleanScript(p.PreScript), cleanScript(p.PostScript)
	if !categoryRE.MatchString(p.Category) {
		return "invalid_category"
	}
	if len(p.Script) > maxPkgScript || len(p.PreScript) > maxPkgScript || len(p.PostScript) > maxPkgScript {
		return "invalid_script"
	}
	if len(p.SuccessCodes) > maxPkgCodes || len(p.RebootCodes) > maxPkgCodes {
		return "invalid_exit_codes"
	}
	for _, c := range append(append([]int{}, p.SuccessCodes...), p.RebootCodes...) {
		if c == 0 {
			return "invalid_exit_codes"
		}
	}
	windowsOnly := p.PreScript != "" || p.PostScript != "" || len(p.DetectRules) > 0 || p.Requirements.MinOSBuild != 0 ||
		p.Requirements.MinFreeMB != 0 || len(p.Requirements.Arch) > 0 || p.InstallCommand != ""
	if p.Platform != "windows" && windowsOnly {
		return "windows_only"
	}
	if code := validRules(p.DetectRules); code != "" {
		return code
	}
	if code := validRequirements(&p.Requirements); code != "" {
		return code
	}
	if p.InstallerKind == agentproto.KindZIP && p.InstallCommand == "" {
		return "invalid_command"
	}
	return s.validLinks(ctx, p)
}

func validRules(rules []agentproto.DetectRule) string {
	if len(rules) > maxPkgRules {
		return "invalid_detect_rule"
	}
	for i := range rules {
		r := &rules[i]
		r.Name, r.Path, r.Key, r.Value = cleanText(r.Name, 300), cleanText(r.Path, 500), cleanText(r.Key, 500), cleanText(r.Value, 200)
		r.Data, r.Version = cleanText(r.Data, 300), cleanText(r.Version, 100)
		r.ProductCode = strings.ToUpper(cleanText(r.ProductCode, 40))
		r.Script = cleanScript(r.Script)
		switch r.Op {
		case agentproto.OpExists, agentproto.OpEqual, agentproto.OpAtLeast:
		case agentproto.OpContains: // lists in registry values only
			if r.Type != agentproto.RuleRegistry {
				return "invalid_detect_rule"
			}
		default:
			return "invalid_detect_rule"
		}
		needsValue := r.Op != agentproto.OpExists
		ok := true
		switch r.Type {
		case agentproto.RuleProgram:
			ok = r.Name != "" && (!needsValue || r.Version != "")
		case agentproto.RuleFile:
			ok = r.Path != "" && (!needsValue || r.Version != "")
		case agentproto.RuleRegistry:
			ok = regKeyRE.MatchString(r.Key) && (!needsValue || (r.Value != "" && (r.Data != "" || r.Version != "")))
		case agentproto.RuleMSI:
			ok = guidRE.MatchString(r.ProductCode) && (!needsValue || r.Version != "")
		case agentproto.RuleScript:
			ok = r.Script != "" && len(r.Script) <= maxPkgScript && r.Op == agentproto.OpExists
		default:
			ok = false
		}
		if !ok {
			return "invalid_detect_rule"
		}
	}
	return ""
}

func validRequirements(r *agentproto.Requirements) string {
	seen := map[string]bool{}
	arch := []string{}
	for _, a := range r.Arch {
		switch a {
		case "amd64", "arm64", "386":
			if !seen[a] {
				arch = append(arch, a)
			}
			seen[a] = true
		default:
			return "invalid_requirements"
		}
	}
	if len(arch) == 0 {
		arch = nil
	}
	r.Arch = arch
	if r.MinOSBuild < 0 || r.MinOSBuild > 99999 || r.MinFreeMB < 0 || r.MinFreeMB > 1_000_000 {
		return "invalid_requirements"
	}
	return ""
}

// validLinks checks dependencies and replaced packages: they exist, are on
// the same platform, and dependencies form no cycle.
func (s *Server) validLinks(ctx context.Context, p *store.SoftwarePackage) string {
	if len(p.Dependencies) > maxPkgDeps || len(p.Supersedes) > maxPkgSupersedes {
		return "invalid_dependency"
	}
	seen := map[int64]bool{}
	for _, id := range p.Dependencies {
		if id == p.ID || seen[id] {
			return "invalid_dependency"
		}
		seen[id] = true
		d, err := s.st.SoftwarePackageByID(ctx, id)
		if err != nil || d.Platform != p.Platform {
			return "invalid_dependency"
		}
		if p.ID != 0 && s.dependsOn(ctx, id, p.ID, 0) {
			return "dependency_cycle"
		}
	}
	sup := map[int64]bool{}
	for _, x := range p.Supersedes {
		if x.PackageID == p.ID || sup[x.PackageID] || seen[x.PackageID] {
			return "invalid_supersedes"
		}
		sup[x.PackageID] = true
		o, err := s.st.SoftwarePackageByID(ctx, x.PackageID)
		if err != nil || o.Platform != p.Platform {
			return "invalid_supersedes"
		}
	}
	return ""
}

// dependsOn reports whether package id (indirectly) depends on target.
func (s *Server) dependsOn(ctx context.Context, id, target int64, depth int) bool {
	if depth > maxPkgDeps {
		return true
	}
	p, err := s.st.SoftwarePackageByID(ctx, id)
	if err != nil {
		return false
	}
	for _, d := range p.Dependencies {
		if d == target || s.dependsOn(ctx, d, target, depth+1) {
			return true
		}
	}
	return false
}

// packageInstaller returns the installer and detection of a package for a
// device architecture.
func (s *Server) packageInstaller(ctx context.Context, p store.SoftwarePackage, arch string) (agentproto.Installer, *agentproto.Detect, error) {
	var in agentproto.Installer
	var det *agentproto.Detect
	switch p.Source {
	case store.SourceWinget:
		m, err := s.winget.Manifest(ctx, p.WingetID, p.Version)
		if err != nil {
			return in, nil, fmt.Errorf("winget catalog: %w", err)
		}
		c, err := m.Resolve(arch)
		if err != nil {
			return in, nil, err
		}
		in = c.Installer
		if p.InstallArgs != "" {
			in.Args = p.InstallArgs
		}
		in.AnyHash = p.AnyHash
		d := c.Detect
		if p.DetectName != "" {
			d.Name = p.DetectName
		}
		if p.ProductCode != "" {
			d.ProductCode = p.ProductCode
		}
		det = &d
	case store.SourceUpload:
		in = agentproto.Installer{Kind: p.InstallerKind, File: p.FileSHA256, SHA256: p.FileSHA256, Size: p.FileSize, FileName: p.FileName, Args: p.InstallArgs}
		if p.DetectName != "" || p.ProductCode != "" {
			det = &agentproto.Detect{Name: p.DetectName, ProductCode: p.ProductCode, Version: p.Version}
		}
	case store.SourceURL:
		in = agentproto.Installer{Kind: p.InstallerKind, URL: p.DownloadURL, AnyHash: true, FileName: p.FileName, Args: p.InstallArgs}
		if p.DetectName != "" || p.ProductCode != "" {
			det = &agentproto.Detect{Name: p.DetectName, ProductCode: p.ProductCode, Version: p.Version}
		}
	case store.SourceScript:
		in = agentproto.Installer{Kind: agentproto.KindScript, Script: p.Script}
	case store.SourceApt:
		in = agentproto.Installer{Kind: agentproto.KindApt, Package: p.AptPackage, Args: p.InstallArgs}
		det = &agentproto.Detect{Name: p.AptPackage, Version: p.Version}
	case store.SourceM365:
		return s.m365Installer(p)
	default:
		return in, nil, fmt.Errorf("unknown package source %q", p.Source)
	}
	in.Command = p.InstallCommand
	in.SuccessCodes = append(in.SuccessCodes, p.SuccessCodes...)
	in.RebootCodes = append(in.RebootCodes, p.RebootCodes...)
	if len(p.DetectRules) > 0 {
		det = &agentproto.Detect{Rules: p.DetectRules}
	}
	return in, det, nil
}

// addBuilderParts puts requirements, scripts, dependencies and replaced
// packages of p into a job.
func (s *Server) addBuilderParts(ctx context.Context, job *agentproto.SoftwareJob, p store.SoftwarePackage, arch string) error {
	job.PreScript, job.PostScript = p.PreScript, p.PostScript
	if r := p.Requirements; len(r.Arch) > 0 || r.MinOSBuild > 0 || r.MinFreeMB > 0 {
		job.Requirements = &r
	}
	deps, err := s.dependencyOrder(ctx, p, map[int64]bool{p.ID: true}, 0)
	if err != nil {
		return err
	}
	for _, d := range deps {
		in, det, err := s.packageInstaller(ctx, d, arch)
		if err != nil {
			return fmt.Errorf("dependency %s: %w", d.Name, err)
		}
		if det == nil {
			return fmt.Errorf("dependency %s has no detection", d.Name)
		}
		job.Dependencies = append(job.Dependencies, agentproto.SoftwarePart{Name: d.Name, Installer: in, Detect: det, PreScript: d.PreScript,
			PostScript: d.PostScript, TimeoutMinutes: d.TimeoutMinutes})
	}
	for _, x := range p.Supersedes {
		if !x.Uninstall {
			continue
		}
		o, err := s.st.SoftwarePackageByID(ctx, x.PackageID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		name := o.DetectName
		if name == "" {
			name = o.Name
		}
		if o.Source == store.SourceApt {
			name = o.AptPackage
		}
		job.Replaces = append(job.Replaces, agentproto.Uninstall{Name: name, Prefix: o.Source != store.SourceApt, ProductCode: o.ProductCode, Args: o.UninstallArgs})
	}
	return nil
}

// dependencyOrder lists the dependencies of p, deepest first, each once.
func (s *Server) dependencyOrder(ctx context.Context, p store.SoftwarePackage, seen map[int64]bool, depth int) ([]store.SoftwarePackage, error) {
	if depth > 3 {
		return nil, errors.New("dependencies are nested too deep")
	}
	var out []store.SoftwarePackage
	for _, id := range p.Dependencies {
		if seen[id] {
			continue
		}
		seen[id] = true
		d, err := s.st.SoftwarePackageByID(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("a dependency of %s was deleted", p.Name)
		}
		if err != nil {
			return nil, err
		}
		sub, err := s.dependencyOrder(ctx, d, seen, depth+1)
		if err != nil {
			return nil, err
		}
		out = append(append(out, sub...), d)
	}
	if len(out) > maxPkgDeps {
		return nil, errors.New("too many dependencies")
	}
	return out, nil
}
