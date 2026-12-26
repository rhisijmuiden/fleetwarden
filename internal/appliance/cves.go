package appliance

import (
	"sort"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/vulndb"
)

// Advisory is a Debian security tracker entry for a source package.
type Advisory struct {
	Package      string // source package
	CVE          string
	Status       string // open or resolved
	FixedVersion string
	Urgency      string
}

// CVE is a known vulnerability of an installed package. CVSS, KEV and the
// summary are filled in by the server from the CVE table.
type CVE struct {
	CVE           string  `json:"cve"`
	Package       string  `json:"package"`
	SourcePackage string  `json:"sourcePackage"`
	Installed     string  `json:"installed"`
	FixedVersion  string  `json:"fixedVersion"`
	FixAvailable  bool    `json:"fixAvailable"`
	Urgency       string  `json:"urgency"`
	Severity      string  `json:"severity"`
	CVSS          float64 `json:"cvss"`
	KEV           bool    `json:"kev"`
	Summary       string  `json:"summary"`
}

// SourcePackages are the source package names of the installed packages,
// sorted, for the tracker lookup.
func SourcePackages(installed []Package) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range installed {
		if !seen[p.Source] {
			seen[p.Source] = true
			out = append(out, p.Source)
		}
	}
	sort.Strings(out)
	return out
}

// MatchCVEs matches the installed packages against tracker entries of the
// server's release. A resolved entry affects the system while the installed
// source version is older than the fixed version; the fix is available when
// apt offers a candidate of one of its binaries that is at least the fixed
// version. Open entries have no fix. Severity, CVSS and KEV are left for the
// caller; Severity starts as the Debian urgency.
func MatchCVEs(installed []Package, advisories []Advisory, upgradable []Upgradable) []CVE {
	type src struct {
		version  string
		binaries []Package
	}
	srcs := map[string]*src{}
	for _, p := range installed {
		e := srcs[p.Source]
		if e == nil {
			e = &src{version: p.SourceVersion}
			srcs[p.Source] = e
		} else if vulndb.CompareDebian(p.SourceVersion, e.version) < 0 {
			e.version = p.SourceVersion // the oldest installed build counts
		}
		e.binaries = append(e.binaries, p)
	}
	candidate := map[string]string{}
	for _, u := range upgradable {
		candidate[u.Package] = u.Candidate
	}
	seen := map[[2]string]bool{}
	out := []CVE{}
	for _, a := range advisories {
		e := srcs[a.Package]
		if e == nil || seen[[2]string{a.Package, a.CVE}] {
			continue
		}
		switch a.Status {
		case "resolved":
			if a.FixedVersion == "" || vulndb.CompareDebian(e.version, a.FixedVersion) >= 0 {
				continue
			}
		case "open":
		default:
			continue
		}
		seen[[2]string{a.Package, a.CVE}] = true
		c := CVE{CVE: a.CVE, Package: mainBinary(a.Package, e.binaries), SourcePackage: a.Package, Installed: e.version,
			Urgency: a.Urgency, Severity: UrgencySeverity(a.Urgency)}
		if a.Status == "resolved" {
			c.FixedVersion = a.FixedVersion
			for _, b := range e.binaries {
				cand, ok := candidate[b.Package]
				if ok && vulndb.CompareDebian(vulndb.SourceVersion(cand), a.FixedVersion) >= 0 {
					c.FixAvailable = true
					break
				}
			}
		}
		out = append(out, c)
	}
	return out
}

// mainBinary names a source package by its binary of the same name, else
// the first binary by name.
func mainBinary(source string, bins []Package) string {
	best := ""
	for _, b := range bins {
		if b.Package == source {
			return source
		}
		if best == "" || b.Package < best {
			best = b.Package
		}
	}
	return best
}

// UrgencySeverity maps a Debian urgency to a severity, for CVEs without a
// CVSS score.
func UrgencySeverity(u string) string {
	switch u {
	case "high":
		return vulndb.SeverityHigh
	case "medium":
		return vulndb.SeverityMedium
	case "low":
		return vulndb.SeverityLow
	}
	return "unknown"
}

// SortCVEs orders known exploited first, then by CVSS (high first), then by id.
func SortCVEs(list []CVE) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.KEV != b.KEV {
			return a.KEV
		}
		if a.CVSS != b.CVSS {
			return a.CVSS > b.CVSS
		}
		if ra, rb := vulndb.SeverityRank(a.Severity), vulndb.SeverityRank(b.Severity); ra != rb {
			return ra > rb
		}
		if a.CVE != b.CVE {
			return a.CVE > b.CVE // newer ids first
		}
		return a.Package < b.Package
	})
}

// DueAutoRun reports whether the daily automatic security run is due: the
// setting is on, nothing runs, it is at most an hour past autoTime today
// (server local time) and the last automatic run was before today's slot.
// The window keeps a server that was off at autoTime, or a setting switched
// on in the afternoon, from upgrading at an unexpected moment.
func DueAutoRun(now time.Time, s Settings, lastRun *time.Time, running bool) bool {
	if !s.AutoSecurity || running {
		return false
	}
	at := s.AutoTime
	if !ValidTime(at) {
		at = DefaultAutoTime
	}
	t, _ := time.ParseInLocation("15:04", at, now.Location())
	slot := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
	if now.Before(slot) || now.Sub(slot) >= time.Hour {
		return false
	}
	return lastRun == nil || lastRun.Before(slot)
}
