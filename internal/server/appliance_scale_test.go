package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rhisijmuiden/fleetwarden/internal/appliance"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// writeScaleDpkgStatus writes a dpkg status file like a full Debian server:
// n installed binary packages from n/2.5 source packages, with the long
// Description and Conffiles blocks dpkg keeps (about 1.5 MB for 2000).
func writeScaleDpkgStatus(t testing.TB, dir string, n int) string {
	t.Helper()
	var b strings.Builder
	for i := range n {
		src := i * 2 / 5
		fmt.Fprintf(&b, "Package: pkg%04d\nStatus: install ok installed\nPriority: optional\nSection: libs\nInstalled-Size: %d\n", i, 100+i)
		fmt.Fprintf(&b, "Maintainer: Debian Maintainers <maint%d@lists.debian.org>\nArchitecture: amd64\nMulti-Arch: same\n", src)
		if i%5 != 0 {
			fmt.Fprintf(&b, "Source: src%04d (1.%d-1)\n", src, src%7)
		}
		fmt.Fprintf(&b, "Version: 1.%d-1+b1\nDepends: libc6 (>= 2.34), zlib1g (>= 1:1.2.0)\n", src%7)
		fmt.Fprintf(&b, "Description: package number %d\n", i)
		for l := range 8 {
			fmt.Fprintf(&b, " This is line %d of the long description of a package that dpkg keeps in its status file.\n", l)
		}
		b.WriteString("Conffiles:\n /etc/pkg/a.conf 0123456789abcdef0123456789abcdef\n /etc/pkg/b.conf 0123456789abcdef0123456789abcdef\n\n")
	}
	path := filepath.Join(dir, "dpkg-status")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestApplianceScale logs what GET /appliance and /appliance/cves cost on a
// server with 2000 packages and a realistic tracker table, and checks that
// polling during a run does not redo the CVE matching
// (go test -run TestApplianceScale -v ./internal/server).
func TestApplianceScale(t *testing.T) {
	e := applianceEnv(t)
	ctx := context.Background()
	admin, _ := e.signedInAdmin()
	e.srv.cfg.DpkgStatusPath = writeScaleDpkgStatus(t, t.TempDir(), 2000)

	// 800 source packages with 4 tracker entries each in trixie (half of
	// them fixed in a newer version), plus another release.
	var deb []store.VulnDebian
	var nvd []store.VulnCVE
	for s := range 800 {
		for k := range 4 {
			id := fmt.Sprintf("CVE-2025-%05d", s*4+k)
			e := store.VulnDebian{Release: "trixie", Package: fmt.Sprintf("src%04d", s), CVE: id, Status: "resolved", FixedVersion: "1.9-1", Urgency: "medium"}
			if k%2 == 1 {
				e.FixedVersion = "0.1-1" // already fixed
			}
			if k == 3 {
				e.Status, e.FixedVersion = "open", ""
			}
			deb = append(deb, e, store.VulnDebian{Release: "bookworm", Package: e.Package, CVE: id, Status: "open"})
			nvd = append(nvd, store.VulnCVE{ID: id, Summary: "a problem in " + e.Package, Score: float64(k*2 + 1), Severity: "medium"})
		}
	}
	if err := e.st.SaveDebian(ctx, deb, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SaveNVD(ctx, nvd); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetVulnSourceOK(ctx, vulnSourceDebian, len(deb), nil); err != nil {
		t.Fatal(err)
	}
	var up []appliance.Upgradable
	for i := range 40 {
		up = append(up, appliance.Upgradable{Package: fmt.Sprintf("pkg%04d", i), Installed: "1.0-1", Candidate: "1.9-1", Security: i%2 == 0})
	}
	writeApplianceFile(t, e, "state.json", appliance.State{CheckedAt: time.Now(), Release: "trixie", Upgradable: up})
	writeApplianceFile(t, e, "status.json", appliance.Status{ID: "run-1", Action: "upgrade", Mode: "all", State: "upgrading", UpdatedAt: time.Now()})

	cfg, err := pgxpool.ParseConfig(os.Getenv("FW_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	qc := &queryCounter{}
	cfg.ConnConfig.Tracer = qc
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	e.srv.st = store.New(pool)

	var first applianceView
	admin.do("GET", "/api/v1/appliance", nil, &first)
	if first.Packages != 2000 || first.Summary.CVEs == 0 {
		t.Fatalf("view: %d packages, %+v", first.Packages, first.Summary)
	}
	measure := func(name string, runs int, f func()) (ms, statements float64) {
		qc.n.Store(0)
		start := time.Now()
		for range runs {
			f()
		}
		ms = float64(time.Since(start).Microseconds()) / 1000 / float64(runs)
		statements = float64(qc.n.Load()) / float64(runs)
		t.Logf("%-40s %8.3f ms  %5.1f statements", name, ms, statements)
		return ms, statements
	}
	_, polls := measure("GET /appliance (poll, unchanged)", 50, func() { admin.do("GET", "/api/v1/appliance", nil, nil) })
	measure("GET /appliance/cves?q=src01 (unchanged)", 50, func() { admin.do("GET", "/api/v1/appliance/cves?q=src01", nil, nil) })
	measure("applianceView directly (unchanged)", 50, func() {
		if _, err := e.srv.applianceView(ctx); err != nil {
			t.Fatal(err)
		}
	})
	measure("applianceView, new check result", 10, func() {
		up[0].Candidate += "+1" // another candidate: matched again
		writeApplianceFile(t, e, "state.json", appliance.State{CheckedAt: time.Now(), Release: "trixie", Upgradable: up})
		if _, err := e.srv.applianceView(ctx); err != nil {
			t.Fatal(err)
		}
	})
	// Session lookup plus the settings and the vuln source stamps; no
	// tracker or CVE queries while nothing changed.
	if polls > 6 {
		t.Errorf("a poll costs %.1f statements", polls)
	}
	var after applianceView
	admin.do("GET", "/api/v1/appliance", nil, &after)
	if after.Summary != first.Summary || after.Packages != first.Packages {
		t.Errorf("cached view differs: %+v vs %+v", after.Summary, first.Summary)
	}
}
