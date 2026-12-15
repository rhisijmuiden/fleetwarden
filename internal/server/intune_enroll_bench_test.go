package server

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// TestIntuneEnrollScale measures Intune part 3 at 2,000 devices: the MDM
// report of an inventory, the agent config (intuneOwned), the conflict list,
// the device tab and the 5-minute enrollment job check. It only runs with
// FW_INTUNE_BENCH=1:
//
//	FW_INTUNE_BENCH=1 go test ./internal/server -run TestIntuneEnrollScale -v
func TestIntuneEnrollScale(t *testing.T) {
	if os.Getenv("FW_INTUNE_BENCH") == "" {
		t.Skip("FW_INTUNE_BENCH not set")
	}
	const n = 2000
	newFakeActionGraph(t) // a Graph, so the settings can be saved
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"intune": true}}, nil)
	req := intuneSettingsReq{Enabled: true, TenantID: testTenant, ClientID: testClient, ClientSecret: "s3cret-value",
		Enrollment: true, Ownership: map[string]string{"bitlocker": "intune", "windowsUpdate": "fleetwarden"}}
	if code := admin.do("PUT", "/api/v1/intune/settings", req, nil); code != 200 {
		t.Fatal(code)
	}
	// n devices, every one MDM-enrolled with MDM policies; a quarter has a
	// conflict (defender enforced and present). 4 jobs per device: 3 done,
	// and for 50 devices one open.
	execSQL(t, `INSERT INTO devices (id, group_id, public_key, hostname, platform, arch, serial, last_seen_at)
		SELECT gen_random_uuid(), 1, decode(md5(i::text), 'hex'), 'host-' || lpad(i::text, 4, '0'), 'windows', 'amd64', 'SER-' || i, now()
		FROM generate_series(0, $1 - 1) i`, n)
	execSQL(t, `INSERT INTO device_mdm (device_id, enrolled, provider, policy_areas, enforced_areas)
		SELECT id, true, 'MS DM Server', '{bitlocker,update}'::text[] || CASE WHEN substr(hostname, 6)::int % 4 = 0 THEN '{defender}'::text[] ELSE '{}' END,
			'{windowsUpdate,defender,configurations}'
		FROM devices`)
	execSQL(t, `INSERT INTO intune_enroll_jobs (device_id, method, status, created_at)
		SELECT d.id, 'mdm', 'error', now() - k * interval '2 days' FROM devices d, generate_series(1, 3) k`)
	execSQL(t, `INSERT INTO intune_enroll_jobs (device_id, method, status, created_at)
		SELECT d.id, CASE WHEN substr(hostname, 6)::int % 2 = 0 THEN 'mdm' ELSE 'reinstall' END, 'running', now() - interval '1 hour'
		FROM devices d WHERE substr(hostname, 6)::int < 50`)
	// The 50 devices with an open job are not enrolled yet; Intune knows
	// the other devices (1,950 rows).
	execSQL(t, `UPDATE device_mdm m SET enrolled = false, policy_areas = '{}' FROM devices d
		WHERE d.id = m.device_id AND substr(d.hostname, 6)::int < 50`)
	execSQL(t, `INSERT INTO intune_devices (serial_key, serial, intune_id, device_name)
		SELECT intune_serial_key(serial), serial, 'm-' || hostname, hostname FROM devices WHERE substr(hostname, 6)::int >= 50`)
	execSQL(t, `UPDATE device_mdm SET overlap_areas = ARRAY(SELECT unnest(policy_areas) INTERSECT SELECT unnest(enforced_areas))`)
	execSQL(t, "ANALYZE")

	cfg, err := pgxpool.ParseConfig(os.Getenv("FW_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	qc := &queryCounter{}
	cfg.ConnConfig.Tracer = qc
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	srv := e.srv
	srv.st = store.New(pool)
	measure := func(name string, runs int, f func()) {
		f() // warm up
		qc.n.Store(0)
		start := time.Now()
		for range runs {
			f()
		}
		el := time.Since(start) / time.Duration(runs)
		t.Logf("%-38s %8.3f ms  %6.1f statements", name, float64(el.Microseconds())/1000, float64(qc.n.Load())/float64(runs))
	}
	var ids []string
	rows, err := pool.Query(t.Context(), "SELECT id::text FROM devices ORDER BY hostname")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	// A device without an open job reports its unchanged MDM state.
	reading := agentproto.MDMInfo{Enrolled: true, Provider: "MS DM Server", PolicyAreas: []string{"bitlocker", "configurations"},
		Enforced: []string{"windowsUpdate", "defender", "configurations"}}
	i := 100
	measure("inventory MDM report (enrolled)", 50, func() {
		i++
		if err := srv.saveMDMReading(t.Context(), ids[i%len(ids)], reading); err != nil {
			t.Fatal(err)
		}
	})
	measure("agent config x2000 (intuneOwned)", 3, func() {
		for _, id := range ids {
			srv.intuneOwnedFor(id)
		}
	})
	measure("after a sync: MDM managed set reload", 10, func() { srv.refreshIntuneManaged(t.Context()) })
	measure("GET /intune/conflicts?limit=100", 20, func() { admin.do("GET", "/api/v1/intune/conflicts?limit=100&offset=200", nil, nil) })
	var cl struct{ Total int }
	measure("GET /intune/conflicts (all)", 10, func() { admin.do("GET", "/api/v1/intune/conflicts", nil, &cl) })
	t.Logf("conflicts %d", cl.Total)
	measure("GET /devices/{id}/intune", 20, func() { admin.do("GET", "/api/v1/devices/"+ids[0]+"/intune", nil, nil) })
	measure("GET /intune/enroll/jobs?limit=100", 20, func() { admin.do("GET", "/api/v1/intune/enroll/jobs?limit=100", nil, nil) })
	measure("enroll job check (5 min)", 20, func() { srv.intuneEnrollProgress(t.Context(), true) })

	explain := func(name, q string, args ...any) {
		var b strings.Builder
		rows, err := pool.Query(t.Context(), "EXPLAIN (ANALYZE, BUFFERS) "+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var line string
			rows.Scan(&line)
			b.WriteString("\n    " + line)
		}
		rows.Close()
		t.Logf("EXPLAIN %s:%s", name, b.String())
	}
	areas := []string{"windowsUpdate", "defender", "firewall", "configurations", "browsers"}
	owners := []string{"fleetwarden", "report", "report", "report", "report"}
	explain("conflicts page", `WITH c AS MATERIALIZED (SELECT m.device_id, a.area, o.owner FROM device_mdm m
			CROSS JOIN LATERAL unnest(m.overlap_areas) a(area)
			JOIN unnest($1::text[], $2::text[]) o(area, owner) ON o.area = a.area
			WHERE m.overlap_areas <> '{}')
		SELECT d.id::text, d.hostname, c.area, c.owner, count(*) OVER () FROM c JOIN devices d ON d.id = c.device_id
		ORDER BY lower(d.hostname), d.id, c.area LIMIT 100 OFFSET 200`, areas, owners)
	explain("conflicts page (before: unnest of every device)", `SELECT d.id::text, d.hostname, a.area, o.owner FROM device_mdm m JOIN devices d ON d.id = m.device_id
		CROSS JOIN LATERAL unnest(m.policy_areas) a(area)
		JOIN unnest($1::text[], $2::text[]) o(area, owner) ON o.area = a.area
		WHERE a.area = ANY(m.enforced_areas) ORDER BY lower(d.hostname), d.id, a.area LIMIT 100 OFFSET 200`, areas, owners)
	explain("job finish (one device)", `SELECT j.id FROM intune_enroll_jobs j WHERE j.status IN ('queued', 'running') AND j.device_id = $1::uuid`, ids[0])
	explain("job list page", `SELECT j.id FROM intune_enroll_jobs j JOIN devices d ON d.id = j.device_id ORDER BY j.created_at DESC, j.id DESC LIMIT 100`)
	explain("timeout check", `SELECT id FROM intune_enroll_jobs WHERE status IN ('queued', 'running') AND created_at < $1
		AND (method <> 'reinstall' OR created_at < $2)`, time.Now().Add(-24*time.Hour), time.Now().Add(-7*24*time.Hour))
}
