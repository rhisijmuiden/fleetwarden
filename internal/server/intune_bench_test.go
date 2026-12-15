package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// intuneQueryCounter counts the statements the server sends to PostgreSQL.
type intuneQueryCounter struct{ n atomic.Int64 }

func (q *intuneQueryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	q.n.Add(1)
	return ctx
}
func (q *intuneQueryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
func (q *intuneQueryCounter) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	return ctx
}
func (q *intuneQueryCounter) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {
	q.n.Add(1)
}
func (q *intuneQueryCounter) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData) {}

// TestIntuneScale measures the Intune sync, the Intune device list and the
// device list at 2,000 devices. It only runs with FW_INTUNE_BENCH=1:
//
//	FW_INTUNE_BENCH=1 go test ./internal/server -run TestIntuneScale -v
func TestIntuneScale(t *testing.T) {
	if os.Getenv("FW_INTUNE_BENCH") == "" {
		t.Skip("FW_INTUNE_BENCH not set")
	}
	const n = 2000
	// Graph with n managed devices and n Autopilot identities, 1,000 a page.
	var managed, pilot strings.Builder
	page := func(b *strings.Builder, from, to int, f func(i int) string, next string) string {
		b.Reset()
		b.WriteString(`{"value":[`)
		for i := from; i < to; i++ {
			if i > from {
				b.WriteByte(',')
			}
			b.WriteString(f(i))
		}
		b.WriteString(`]`)
		if next != "" {
			b.WriteString(`,"@odata.nextLink":"` + next + `"`)
		}
		b.WriteString(`}`)
		return b.String()
	}
	mux := http.NewServeMux()
	var ts *httptest.Server
	mux.HandleFunc("POST /login/"+testTenant+"/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3599}`)
	})
	mux.HandleFunc("GET /graph/deviceManagement/managedDevices", func(w http.ResponseWriter, r *http.Request) {
		from, next := 0, ts.URL+"/graph/deviceManagement/managedDevices?skip=1000"
		if r.URL.Query().Get("skip") != "" {
			from, next = 1000, ""
		}
		fmt.Fprint(w, page(&managed, from, from+n/2, func(i int) string {
			return fmt.Sprintf(`{"id":"m%d","serialNumber":"SER-%d","deviceName":"PC-%04d","complianceState":"compliant","lastSyncDateTime":"2026-12-01T10:00:00Z","azureADDeviceId":"00000000-0000-0000-0000-%012d"}`, i, i, i, i)
		}, next))
	})
	mux.HandleFunc("GET /graph/deviceManagement/windowsAutopilotDeviceIdentities", func(w http.ResponseWriter, r *http.Request) {
		from, next := 0, ts.URL+"/graph/deviceManagement/windowsAutopilotDeviceIdentities?skip=1000"
		if r.URL.Query().Get("skip") != "" {
			from, next = 1000, ""
		}
		fmt.Fprint(w, page(&pilot, from, from+n/2, func(i int) string {
			return fmt.Sprintf(`{"id":"a%d","serialNumber":"ser-%d","groupTag":"Sales","enrollmentState":"enrolled"}`, i+n/4, i+n/4)
		}, next))
	})
	ts = httptest.NewServer(mux)
	defer ts.Close()
	oldLogin, oldGraph := intuneLoginURL, intuneGraphURL
	intuneLoginURL, intuneGraphURL = ts.URL+"/login", ts.URL+"/graph"
	defer func() { intuneLoginURL, intuneGraphURL = oldLogin, oldGraph }()

	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	admin.do("PUT", "/api/v1/modules", map[string]any{"modules": map[string]bool{"intune": true}}, nil)
	req := intuneSettingsReq{Enabled: true, TenantID: testTenant, ClientID: testClient, ClientSecret: "s3cret-value", SyncIntervalMinutes: 15}
	if code := admin.do("PUT", "/api/v1/intune/settings", req, nil); code != 200 {
		t.Fatal(code)
	}
	// n FleetWarden devices. Devices 0..n-201 have an Intune serial; the
	// last 200 have a serial Intune does not know and match rows SER-0..199
	// on their Entra device ID only (part 2). Every device reports an Entra
	// device ID, so both sides of the match are exercised.
	execSQL(t, `INSERT INTO devices (id, group_id, public_key, hostname, platform, arch, serial, last_seen_at)
		SELECT gen_random_uuid(), 1, decode(md5(i::text), 'hex'), 'host-' || i, 'windows', 'amd64',
			CASE WHEN i < $1 - 200 THEN 'SER-' || (i + 500) ELSE 'LOCAL-' || i END, now() - i * interval '1 second'
		FROM generate_series(0, $1 - 1) i`, n)
	execSQL(t, `INSERT INTO device_autopilot (device_id, hardware_hash, entra_device_id, hash_collected_at)
		SELECT d.id, 'AAAA', '00000000-0000-0000-0000-' || lpad(CASE WHEN k < $1 - 200 THEN k + 500 ELSE k - ($1 - 200) END::text, 12, '0'), now()
		FROM devices d, LATERAL (SELECT substr(d.hostname, 6)::int AS k) x`, n)
	execSQL(t, "ANALYZE")

	// A pool that counts statements, used for the store of a second server
	// on the same database and secret key.
	cfg, err := pgxpool.ParseConfig(os.Getenv("FW_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	qc := &intuneQueryCounter{}
	cfg.ConnConfig.Tracer = qc
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	srv := e.srv
	measure := func(name string, runs int, f func()) {
		f() // warm up
		qc.n.Store(0)
		start := time.Now()
		for range runs {
			f()
		}
		el := time.Since(start) / time.Duration(runs)
		t.Logf("%-34s %8.2f ms  %6.1f statements", name, float64(el.Microseconds())/1000, float64(qc.n.Load())/float64(runs))
	}
	srv.st = store.New(pool)
	measure("sync (2x2000 rows)", 5, func() {
		if _, err := srv.syncIntune(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
	srv.intune.tried = time.Now()
	measure("intuneTick (not due)", 50, func() { srv.intuneTick(t.Context()) })
	var v intuneSettingsView
	admin.do("GET", "/api/v1/intune/settings", nil, &v)
	t.Logf("rows %d matched %d", v.DeviceCount, v.MatchedCount)
	var size int
	measure("GET /intune/devices (all)", 20, func() {
		res, err := admin.c.Get(e.ts.URL + "/api/v1/intune/devices")
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 32<<10)
		size = 0
		for {
			k, err := res.Body.Read(buf)
			size += k
			if err != nil {
				break
			}
		}
		res.Body.Close()
	})
	t.Logf("intune list response %d bytes", size)
	measure("GET /intune/devices?limit=100", 20, func() { admin.do("GET", "/api/v1/intune/devices?limit=100&offset=500", nil, nil) })
	measure("GET /devices?limit=100", 20, func() { admin.do("GET", "/api/v1/devices?limit=100", nil, nil) })
	measure("GET /devices?limit=2000", 5, func() { admin.do("GET", "/api/v1/devices?limit=2000", nil, nil) })
	measure("GET /settings", 20, func() { admin.do("GET", "/api/v1/intune/settings", nil, nil) })
	var id string
	queryRow(t, "SELECT id::text FROM devices ORDER BY hostname LIMIT 1", nil, &id)
	measure("GET /devices/{id}/intune", 20, func() {
		admin.do("GET", "/api/v1/devices/"+id+"/intune", nil, nil)
	})
}
