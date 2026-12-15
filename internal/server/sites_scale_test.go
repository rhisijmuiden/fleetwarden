package server

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// queryCounter counts the queries a store runs.
type queryCounter struct{ n atomic.Int64 }

func (q *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	q.n.Add(1)
	return ctx
}

func (q *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

const scaleDevices = 2000 // the product's scale per server

// seedScale adds scaleDevices devices spread over 10.0-7.x.y and connects
// them all to the hub (a real session each, nothing on the wire).
func seedScale(t *testing.T, e *env, pool *pgxpool.Pool) []store.DeviceAddr {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO devices (id, group_id, public_key, hostname, platform, local_ips, remote_ip)
		SELECT gen_random_uuid(), 1, '\x00', 'pc-' || i, 'windows',
			ARRAY['10.' || (i % 8) || '.' || (i / 250) || '.' || (i % 250 + 1)], '203.0.113.1'
		FROM generate_series(1, $1) i`, scaleDevices); err != nil {
		t.Fatal(err)
	}
	devs, err := e.st.DeviceAddrs(ctx)
	if err != nil || len(devs) != scaleDevices {
		t.Fatalf("seed: %d %v", len(devs), err)
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	for _, d := range devs {
		c := &agentConn{deviceID: d.ID, groupID: 1, sess: agentproto.NewSession(make([]byte, 32), key, pub, agentproto.ToAgent),
			out: make(chan *agentproto.Envelope, 32), cancel: func() {}, since: time.Now()}
		e.srv.hub.add(c)
	}
	return devs
}

func drainHub(e *env) {
	e.srv.hub.mu.RLock()
	defer e.srv.hub.mu.RUnlock()
	for _, c := range e.srv.hub.conns {
		for len(c.out) > 0 {
			<-c.out
		}
	}
}

// TestSitesScale checks that site matching, the endpoint broadcast and the
// site list do not cost a query per device, and logs the timings at the
// product's scale (go test -run TestSitesScale -v ./internal/server).
func TestSitesScale(t *testing.T) {
	qc := &queryCounter{}
	testTracer = qc
	e := newEnv(t)
	testTracer = nil
	t.Cleanup(e.srv.bgCancel)
	admin, _ := e.signedInAdmin()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, os.Getenv("FW_TEST_DATABASE_URL")) // not counted
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	devs := seedScale(t, e, pool)
	for k := range 8 {
		if _, err := e.st.CreateSite(ctx, store.Site{Name: fmt.Sprintf("Site %d", k), Subnets: []string{fmt.Sprintf("10.%d.0.0/16", k)}}); err != nil {
			t.Fatal(err)
		}
	}
	measure := func(what string, f func()) int64 {
		before := qc.n.Load()
		start := time.Now()
		f()
		n := qc.n.Load() - before
		t.Logf("%-40s %4d queries %10s", what, n, time.Since(start).Round(10*time.Microsecond))
		return n
	}

	// Every device moves to a site: a handful of queries, not one per device.
	if n := measure("recompute, 2000 devices move", func() {
		if err := e.srv.recomputeSites(ctx); err != nil {
			t.Fatal(err)
		}
	}); n > 5 {
		t.Errorf("recompute with moves: %d queries", n)
	}
	var unassigned int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM devices WHERE site_id IS NULL").Scan(&unassigned)
	if unassigned != 0 {
		t.Fatalf("after recompute %d devices without a site", unassigned)
	}
	if n := measure("recompute, nothing changes", func() {
		if err := e.srv.recomputeSites(ctx); err != nil {
			t.Fatal(err)
		}
	}); n > 5 {
		t.Errorf("recompute without moves: %d queries", n)
	}

	// A heartbeat of a device that stays at its site writes nothing.
	d := devs[0]
	hb := measure("heartbeat x2000, site unchanged", func() {
		for _, d := range devs {
			e.srv.updateDeviceSite(ctx, d.ID, d.LocalIPs, d.RemoteIP)
		}
	})
	if hb > 0 {
		t.Errorf("heartbeats without a site change: %d queries", hb)
	}
	// A device that moved is written (and only that one).
	if !e.srv.updateDeviceSite(ctx, d.ID, []string{"192.0.2.1"}, "198.51.100.1") {
		t.Error("move not reported")
	}
	if got, _ := e.st.DeviceByID(ctx, d.ID); got.SiteID != nil {
		t.Errorf("moved device keeps its site: %v", *got.SiteID)
	}
	if e.srv.updateDeviceSite(ctx, d.ID, []string{"192.0.2.1"}, "198.51.100.1") {
		t.Error("second report of the same move")
	}

	// The endpoint broadcast: the message once, no query per agent.
	drainHub(e)
	if n := measure("broadcast endpoints, first (2000 sent)", func() { e.srv.broadcastEndpoints(ctx) }); n > 5 {
		t.Errorf("broadcast: %d queries", n)
	}
	drainHub(e)
	if n := measure("broadcast endpoints, unchanged", func() { e.srv.broadcastEndpoints(ctx) }); n > 5 {
		t.Errorf("broadcast: %d queries", n)
	}
	res := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			e.srv.broadcastEndpoints(ctx)
		}
	})
	t.Logf("broadcast endpoints, unchanged (bench)   %s %s", res.String(), res.MemString())

	var list siteListView
	if n := measure("GET /sites", func() { admin.do("GET", "/api/v1/sites", nil, &list) }); n > 6 {
		t.Errorf("GET /sites: %d queries", n)
	}
	total := list.UnassignedDevices
	for _, s := range list.Sites {
		total += s.Devices
	}
	if total != scaleDevices {
		t.Errorf("site counts add up to %d", total)
	}
	var dl deviceList
	measure("GET /devices?limit=50", func() { admin.do("GET", "/api/v1/devices?limit=50", nil, &dl) })
	measure("GET /devices?site=1&limit=50", func() { admin.do("GET", "/api/v1/devices?site=1&limit=50", nil, &dl) })
	if dl.Total != scaleDevices/8 {
		t.Errorf("site filter: %d", dl.Total)
	}

	// A user scoped to one group counts only that group's devices, per site
	// and without a site, the same devices GET /devices shows them.
	var other store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Servers"}, &other)
	if _, err := pool.Exec(ctx, `UPDATE devices SET group_id = $1 WHERE hostname IN ('pc-1', 'pc-2', 'pc-9', 'pc-17')`, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE devices SET site_id = NULL WHERE hostname = 'pc-17'`); err != nil {
		t.Fatal(err)
	}
	var created userWithPassword
	if code := admin.do("POST", "/api/v1/users", createUserReq{Username: "tech", Role: "technician", Password: "blue-kettle-orbit-91",
		Scoped: true, ScopeGroups: []int64{other.ID}}, &created); code != 201 {
		t.Fatalf("create scoped user: %d", code)
	}
	tech := e.client()
	tech.login("tech", "blue-kettle-orbit-91")
	tech.do("POST", "/api/v1/me/password", map[string]string{"current": "blue-kettle-orbit-91", "new": "green-lantern-pivot-37"}, nil)
	if code := tech.do("GET", "/api/v1/sites", nil, &list); code != 200 || list.UnassignedDevices != 2 { // pc-1 (moved away above) and pc-17
		t.Fatalf("scoped sites: %d %+v", code, list)
	}
	for _, st := range list.Sites {
		var want deviceList
		tech.do("GET", fmt.Sprintf("/api/v1/devices?site=%d", st.ID), nil, &want)
		if st.Devices != want.Total {
			t.Errorf("scoped count of %s: %d, device list %d", st.Name, st.Devices, want.Total)
		}
	}
	var none deviceList
	if tech.do("GET", "/api/v1/devices?site=none", nil, &none); none.Total != list.UnassignedDevices {
		t.Errorf("scoped unknown site: %d, device list %d", list.UnassignedDevices, none.Total)
	}
	var created2 store.Site
	if code := admin.do("POST", "/api/v1/sites", siteReq{Name: "Lab", Subnets: []string{"10.1.0.0/24"}}, &created2); code != 201 {
		t.Fatalf("create site: %d", code)
	}
	var lab deviceList
	if admin.do("GET", fmt.Sprintf("/api/v1/devices?site=%d", created2.ID), nil, &lab); created2.Devices != lab.Total || lab.Total == 0 {
		t.Errorf("created site count: %d, device list %d", created2.Devices, lab.Total)
	}
}
