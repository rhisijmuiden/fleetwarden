package appliance

import (
	"bufio"
	"io"
	"sort"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/vulndb"
)

// Package is an installed binary package from the dpkg database.
type Package struct {
	Package       string
	Version       string
	Arch          string
	Source        string // source package; the binary name when not given
	SourceVersion string
}

// ParseDpkgStatus reads /var/lib/dpkg/status and returns the installed
// packages ("Status: install ok installed"), sorted by name.
func ParseDpkgStatus(r io.Reader) ([]Package, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var out []Package
	fields := map[string]string{}
	flush := func() {
		if fields["Package"] != "" && fields["Version"] != "" && fields["Status"] == "install ok installed" {
			p := Package{Package: fields["Package"], Version: fields["Version"], Arch: fields["Architecture"]}
			src := fields["Source"]
			name, ver, hasVer := strings.Cut(src, " ")
			p.Source = name
			if hasVer {
				p.SourceVersion = strings.Trim(strings.TrimSpace(ver), "()")
			}
			if p.Source == "" {
				p.Source = p.Package
			}
			if p.SourceVersion == "" {
				p.SourceVersion = vulndb.SourceVersion(p.Version)
			}
			out = append(out, p)
		}
		clear(fields)
	}
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			continue // continuation (Description, Conffiles): not needed
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields[k] = strings.TrimSpace(v)
	}
	flush()
	if err := sc.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Package != out[j].Package {
			return out[i].Package < out[j].Package
		}
		return out[i].Arch < out[j].Arch
	})
	return out, nil
}

// OSRelease is the part of /etc/os-release the appliance page uses.
type OSRelease struct {
	ID              string
	IDLike          string
	Name            string
	PrettyName      string
	VersionID       string
	VersionCodename string
}

// ParseOSRelease reads an os-release file.
func ParseOSRelease(r io.Reader) (OSRelease, error) {
	var o OSRelease
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		v = clean(strings.ReplaceAll(v, `\"`, `"`))
		switch k {
		case "ID":
			o.ID = v
		case "ID_LIKE":
			o.IDLike = v
		case "NAME":
			o.Name = v
		case "PRETTY_NAME":
			o.PrettyName = v
		case "VERSION_ID":
			o.VersionID = v
		case "VERSION_CODENAME":
			o.VersionCodename = v
		}
	}
	return o, sc.Err()
}

// Release is the Debian codename (trixie), or "" for other systems.
func (o OSRelease) Release() string {
	if o.ID != "debian" {
		return ""
	}
	if o.VersionCodename != "" {
		return o.VersionCodename
	}
	return vulndb.DebianRelease(o.PrettyName, o.VersionID)
}
