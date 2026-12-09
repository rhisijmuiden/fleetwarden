package agent

// Package builder parts of a software job: detection rules, requirements,
// scripts before and after the installer, dependencies installed first and
// replaced programs removed first. The rules are evaluated here; the
// platform answers single checks through SoftwareExtras (Windows only).

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// SoftwareExtras is implemented by backends that support the package
// builder (Windows).
type SoftwareExtras interface {
	// CheckRule reports whether one detection rule matches, with the
	// version it found (if any).
	CheckRule(ctx context.Context, r agentproto.DetectRule) (bool, string, error)
	// Unmet returns why the requirements do not hold, or "".
	Unmet(r agentproto.Requirements) string
	// RunScript runs a PowerShell script in dir.
	RunScript(ctx context.Context, script, dir, name string) (RunResult, error)
}

var errBuilderUnsupported = errors.New("this package uses detection rules or scripts, which this platform does not support")

const (
	maxDependencies = 10
	maxDetectRules  = 20
	maxScriptLen    = 64 << 10
)

// hasDetect reports whether d identifies a program at all.
func hasDetect(d *agentproto.Detect) bool {
	return d != nil && (d.Name != "" || d.ProductCode != "" || len(d.Rules) > 0)
}

// detectInstalled checks d: its rules when it has them (all must match),
// otherwise the name or product code.
func detectInstalled(ctx context.Context, be SoftwareBackend, d agentproto.Detect) (bool, string, error) {
	if len(d.Rules) == 0 {
		return be.Find(ctx, d)
	}
	ex, ok := be.(SoftwareExtras)
	if !ok {
		return false, "", errBuilderUnsupported
	}
	return evalRules(ctx, d.Rules, ex.CheckRule)
}

// evalRules is true when every rule matches. The version is the first one
// a rule reported.
func evalRules(ctx context.Context, rules []agentproto.DetectRule, check func(context.Context, agentproto.DetectRule) (bool, string, error)) (bool, string, error) {
	version := ""
	for _, r := range rules {
		ok, v, err := check(ctx, r)
		if err != nil {
			return false, "", fmt.Errorf("detection rule %s: %w", r.Type, err)
		}
		if !ok {
			return false, "", nil
		}
		if version == "" {
			version = v
		}
	}
	return true, version, nil
}

// compareFound applies a rule's operator to what was found.
func compareFound(found bool, got, op, want string) bool {
	if !found {
		return false
	}
	switch op {
	case agentproto.OpEqual:
		return strings.EqualFold(strings.TrimSpace(got), strings.TrimSpace(want)) || (got != "" && compareVersions(got, want) == 0 && numericVersion(want))
	case agentproto.OpAtLeast:
		return got != "" && compareVersions(got, want) >= 0
	case agentproto.OpContains:
		for _, v := range strings.Split(got, ",") {
			if strings.EqualFold(strings.TrimSpace(v), strings.TrimSpace(want)) {
				return true
			}
		}
		return false
	}
	return true
}

func numericVersion(v string) bool {
	p := versionParts(v)
	for _, x := range p {
		if !numeric(x) {
			return false
		}
	}
	return len(p) > 0
}

// checkInstaller validates an installer of a job or a dependency.
func checkInstaller(in *agentproto.Installer) string {
	if in == nil || in.Kind == "" {
		return "the job has no installer"
	}
	switch in.Kind {
	case agentproto.KindApt:
		if !aptNameRE.MatchString(in.Package) {
			return "invalid package name"
		}
		return ""
	case agentproto.KindScript:
		if strings.TrimSpace(in.Script) == "" || len(in.Script) > maxScriptLen {
			return "the script is empty or too long"
		}
		if in.URL != "" || in.File != "" {
			return "a script package has no file"
		}
		return ""
	case agentproto.KindZIP:
		if strings.TrimSpace(in.Command) == "" {
			return "the archive has no command to run"
		}
	case agentproto.KindODT:
		// Only Microsoft's own setup.exe, whatever the server says.
		if in.URL != agentproto.ODTURL || in.File != "" {
			return "the Office Deployment Tool must come from Microsoft's Office CDN"
		}
		if !strings.HasPrefix(strings.TrimSpace(in.Config), "<Configuration") || len(in.Config) > maxScriptLen {
			return "invalid Office configuration"
		}
	}
	if (in.URL == "") == (in.File == "") {
		return "the installer needs either a download URL or a server file"
	}
	if in.URL != "" {
		if msg := checkPublicURL(in.URL); msg != "" {
			return msg
		}
		if !sha256RE.MatchString(in.SHA256) && !in.AnyHash {
			return "the installer has no SHA-256"
		}
	}
	if in.File != "" && (!sha256RE.MatchString(in.File) || !strings.EqualFold(in.File, in.SHA256)) {
		return "invalid server file"
	}
	if in.FileName != "" && !fileNameRE.MatchString(in.FileName) {
		return "invalid installer file name"
	}
	return ""
}

// checkBuilderParts validates scripts, rules and dependencies of a job.
func checkBuilderParts(job agentproto.SoftwareJob) string {
	if len(job.PreScript) > maxScriptLen || len(job.PostScript) > maxScriptLen {
		return "a script is too long"
	}
	if job.Detect != nil && len(job.Detect.Rules) > maxDetectRules {
		return "too many detection rules"
	}
	if len(job.Dependencies) > maxDependencies {
		return "too many dependencies"
	}
	for _, d := range job.Dependencies {
		in := d.Installer
		if msg := checkInstaller(&in); msg != "" {
			return "dependency " + d.Name + ": " + msg
		}
		if !hasDetect(d.Detect) {
			return "dependency " + d.Name + " has no detection"
		}
	}
	for _, u := range job.Replaces {
		if strings.TrimSpace(u.Name) == "" && u.ProductCode == "" {
			return "a replaced program has no name"
		}
	}
	return ""
}

// usesBuilder reports whether a job needs SoftwareExtras.
func usesBuilder(job agentproto.SoftwareJob) bool {
	if job.PreScript != "" || job.PostScript != "" || job.Requirements != nil || (job.Detect != nil && len(job.Detect.Rules) > 0) {
		return true
	}
	if job.Installer != nil && (job.Installer.Kind == agentproto.KindScript || job.Installer.Kind == agentproto.KindZIP) {
		return true
	}
	for _, d := range job.Dependencies {
		if d.PreScript != "" || d.PostScript != "" || (d.Detect != nil && len(d.Detect.Rules) > 0) {
			return true
		}
	}
	return false
}

func checkPublicURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "the download URL must use https"
	}
	return ""
}

// installStep is the installer part of a job or a dependency.
type installStep struct {
	name       string
	in         agentproto.Installer
	detect     *agentproto.Detect
	pre, post  string
	minutes    int
	dependency bool
}

// runInstallStep downloads, runs the scripts and the installer, and
// checks the detection afterwards. It returns "" on success, or why not.
func (a *Agent) runInstallStep(ctx context.Context, r *softwareRun, be SoftwareBackend, dir string, st installStep) (string, error) {
	runCtx := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(ctx, time.Duration(st.minutes)*time.Minute)
	}
	in := st.in
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = restrictDir(dir)
	file := ""
	switch in.Kind {
	case agentproto.KindApt:
	case agentproto.KindScript:
		file = filepath.Join(dir, "install.ps1")
		if err := os.WriteFile(file, []byte(in.Script), 0o600); err != nil {
			return "", err
		}
	default:
		r.report(agentproto.SoftwareDownloading, depMsg(st))
		file = filepath.Join(dir, installerFileName(in))
		var err error
		if in.File != "" {
			err = a.downloadSigned(ctx, agentproto.PathSoftware+strings.ToLower(in.File), in.File, in.Size, file)
		} else {
			err = a.downloadPublic(ctx, in, file)
		}
		if err != nil {
			return "", fmt.Errorf("download: %w", err)
		}
	}
	r.report(agentproto.SoftwareInstalling, depMsg(st))
	ex, _ := be.(SoftwareExtras)
	script := func(body, name string) error {
		if body == "" {
			return nil
		}
		if ex == nil {
			return errBuilderUnsupported
		}
		cctx, cancel := runCtx()
		res, err := ex.RunScript(cctx, body, dir, name)
		cancel()
		r.apply(res)
		if err != nil {
			return fmt.Errorf("%s script: %w", name, err)
		}
		if res.ExitCode != 0 {
			return fmt.Errorf("%s script: exit code %d", name, res.ExitCode)
		}
		return nil
	}
	a.installMu.Lock()
	defer a.installMu.Unlock()
	if err := script(st.pre, "pre"); err != nil {
		return "", err
	}
	cctx, cancel := runCtx()
	res, err := be.Install(cctx, in, file)
	cancel()
	r.apply(res)
	if err != nil {
		return "", err
	}
	if err := script(st.post, "post"); err != nil {
		return "", err
	}
	if hasDetect(st.detect) {
		ok, v, err := detectInstalled(ctx, be, *st.detect)
		switch {
		case err == nil && ok:
			if !st.dependency {
				r.st.Version = v
			}
		case err == nil:
			return "installed, but the detection does not find the program", nil
		}
	}
	return "", nil
}

func depMsg(st installStep) string {
	if st.dependency {
		return "dependency: " + st.name
	}
	return ""
}

// maxUnpacked bounds what an archive package may unpack to.
const maxUnpacked = 8 << 30

// unzip unpacks an archive into dir, refusing paths outside it.
func unzip(file, dir string) error {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer zr.Close()
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	var total int64
	for _, f := range zr.File {
		name := filepath.FromSlash(strings.ReplaceAll(f.Name, `\`, "/"))
		dst := filepath.Join(root, name)
		if dst != root && !strings.HasPrefix(dst, root+string(filepath.Separator)) {
			return fmt.Errorf("the archive contains a path outside its folder: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dst, 0o700); err != nil {
				return err
			}
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("the archive contains a link: %s", f.Name)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			rc.Close()
			return err
		}
		n, err := io.Copy(out, io.LimitReader(rc, maxUnpacked-total+1))
		rc.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		if total += n; total > maxUnpacked {
			return errors.New("the archive unpacks to more than 8 GiB")
		}
	}
	return nil
}

// leadingVersion keeps the numeric dotted prefix of a version string, reading
// commas as dots; "" when it does not start with a digit.
func leadingVersion(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), ", ", ".")
	s = strings.ReplaceAll(s, ",", ".")
	end := 0
	for end < len(s) && (s[end] == '.' || (s[end] >= '0' && s[end] <= '9')) {
		end++
	}
	return strings.Trim(s[:end], ".")
}
