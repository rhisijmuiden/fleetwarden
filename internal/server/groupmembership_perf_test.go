package server

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rhisijmuiden/fleetwarden/internal/grouprules"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// queryCounter counts the statements a pool sends.
type queryCounter struct{ n atomic.Int64 }

func (q *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	q.n.Add(1)
	return ctx
}
func (q *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// countingStore is a store on the test database whose statements are counted.
func countingStore(t *testing.T) (*store.Store, *queryCounter, *pgxpool.Pool) {
	t.Helper()
	testDB(t) // fresh schema
	cfg, err := pgxpool.ParseConfig(os.Getenv("FW_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	qc := &queryCounter{}
	cfg.ConnConfig.Tracer = qc
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return store.New(pool), qc, pool
}

// A heartbeat that changes nothing rules test costs one statement (the same
// UPDATE as before dynamic groups) and queues no recompute; a changed
// address queues the device.
func TestTouchDeviceQueries(t *testing.T) {
	st, qc, _ := countingStore(t)
	ctx := context.Background()
	g, err := st.CreateGroup(ctx, store.DeviceGroup{Name: "Office"})
	if err != nil {
		t.Fatal(err)
	}
	id := insertTestDevice(t, g.ID, "pc-01")
	s := &Server{st: st}
	ips := []string{"10.1.2.3"}
	if err := s.touchDevice(ctx, id, "203.0.113.5", "1.2.0", "alice", ips, nil); err != nil {
		t.Fatal(err)
	}
	if _, queued := s.groupEval.pending[id]; !queued {
		t.Fatal("a first heartbeat with new addresses must queue the device")
	}
	s.groupEval.pending = nil
	before := qc.n.Load()
	for range 5 {
		if err := s.touchDevice(ctx, id, "203.0.113.5", "1.2.0", "alice", ips, nil); err != nil {
			t.Fatal(err)
		}
	}
	if n := qc.n.Load() - before; n != 5 {
		t.Errorf("5 unchanged heartbeats: %d statements, want 5", n)
	}
	if len(s.groupEval.pending) != 0 {
		t.Errorf("unchanged heartbeats queued %v", s.groupEval.pending)
	}
	// An empty agent version keeps the stored one: no change either.
	if err := s.touchDevice(ctx, id, "203.0.113.5", "", "alice", ips, nil); err != nil || len(s.groupEval.pending) != 0 {
		t.Errorf("empty agent version: %v %v", err, s.groupEval.pending)
	}
	if err := s.touchDevice(ctx, id, "203.0.113.5", "1.2.0", "alice", []string{"10.1.3.3"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, queued := s.groupEval.pending[id]; !queued {
		t.Error("a new local address must queue the device")
	}
	// Unknown device: no error, nothing queued.
	s.groupEval.pending = nil
	if err := s.touchDevice(ctx, "00000000-0000-0000-0000-000000000000", "1.2.3.4", "", "", nil, nil); err != nil || len(s.groupEval.pending) != 0 {
		t.Errorf("unknown device: %v %v", err, s.groupEval.pending)
	}
}

// TestMembershipPerformance measures the dynamic group evaluator and the
// endpoint list on a synthetic fleet. It only runs with FW_PERF=1:
//
//	FW_PERF=1 go test ./internal/server -run TestMembershipPerformance -v
func TestMembershipPerformance(t *testing.T) {
	if os.Getenv("FW_PERF") == "" {
		t.Skip("FW_PERF not set")
	}
	const devices, dynGroups = 3000, 20
	st, qc, pool := countingStore(t)
	ctx := context.Background()
	office, err := st.CreateGroup(ctx, store.DeviceGroup{Name: "Office"})
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, `INSERT INTO devices (id, group_id, public_key, hostname, platform, arch, kind, os_name, os_version, os_build, manufacturer, model,
		agent_version, logged_in_user, domain, domain_joined, remote_ip, local_ips)
		SELECT gen_random_uuid(), $1, ('key-' || i)::bytea, 'pc-' || lpad(i::text, 5, '0'),
			CASE WHEN i % 10 = 0 THEN 'linux' ELSE 'windows' END, 'amd64',
			CASE WHEN i % 20 = 0 THEN 'server' ELSE 'workstation' END,
			CASE WHEN i % 3 = 0 THEN 'Windows 10 Pro' ELSE 'Windows 11 Pro' END,
			CASE WHEN i % 3 = 0 THEN '10.0.19045' ELSE '10.0.22631' END,
			CASE WHEN i % 3 = 0 THEN '19045.' ELSE '22631.' END || (4000 + i % 500),
			(ARRAY['Dell Inc.', 'HP', 'LENOVO'])[1 + i % 3], 'Model ' || (i % 15), '1.' || (i % 5) || '.0', 'user' || i,
			'corp.example', i % 4 <> 0, '203.0.113.' || (i % 250),
			ARRAY['10.' || (i % 8) || '.' || (i % 250) || '.' || (10 + i % 200), 'fe80::' || i || '%eth0']
		FROM generate_series(1, $2::int) i`, office.ID, devices)

	cond := func(field, op, value string) grouprules.Condition {
		return grouprules.Condition{Field: field, Op: op, Value: value}
	}
	sets := [][]grouprules.Condition{
		{cond("subnet", "in", "10.1.0.0/16")},
		{cond("subnet", "in", "10.2.0.0/16, 10.3.0.0/16")},
		{cond("localIp", "notIn", "10.0.0.0/16")},
		{cond("osBuild", "versionGte", "22631.4200")},
		{cond("osBuild", "versionLt", "22000")},
		{cond("osName", "contains", "Windows 11"), cond("kind", "eq", "workstation")},
		{cond("platform", "eq", "linux")},
		{cond("kind", "eq", "server")},
		{cond("manufacturer", "eq", "dell inc.")},
		{cond("model", "startsWith", "Model 1")},
		{cond("hostname", "regex", `^pc-0[0-4]\d{3}$`)},
		{cond("agentVersion", "versionLt", "1.3")},
		{cond("domainJoined", "eq", "false")},
		{cond("loggedInUser", "endsWith", "7")},
		{cond("remoteIp", "in", "203.0.113.0/26")},
		{cond("osVersion", "versionEq", "10.0.22631"), cond("subnet", "in", "10.4.0.0/16")},
		{cond("hostname", "contains", "-01"), cond("manufacturer", "ne", "HP")},
		{cond("subnet", "in", "10.5.0.0/16"), cond("osBuild", "versionGte", "22631")},
		{cond("domain", "eq", "corp.example"), cond("kind", "ne", "server")},
		{cond("model", "eq", "Model 3")},
	}
	for i := range dynGroups {
		r := grouprules.Rules{Match: grouprules.MatchAll, Conditions: sets[i%len(sets)]}.Normalize()
		if _, err := grouprules.Compile(r); err != nil {
			t.Fatalf("rules %d: %v", i, err)
		}
		if _, err := st.CreateGroup(ctx, store.DeviceGroup{Name: fmt.Sprintf("Dynamic %02d", i), Rules: &r, RulePriority: 100}); err != nil {
			t.Fatal(err)
		}
	}
	mods := &modules.State{}
	mods.Set(map[string]bool{modules.Configurations: false})
	s := &Server{st: st, log: slog.New(slog.NewTextHandler(io.Discard, nil)), mods: mods}

	measure := func(name string, fn func()) time.Duration {
		q := qc.n.Load()
		start := time.Now()
		fn()
		d := time.Since(start)
		t.Logf("%-48s %9.2f ms  %4d statements", name, float64(d.Microseconds())/1000, qc.n.Load()-q)
		return d
	}
	var changes []store.MembershipChange
	measure("full sweep, first (all devices change)", func() {
		if changes, err = s.recomputeMemberships(ctx, nil); err != nil {
			t.Fatal(err)
		}
	})
	t.Logf("devices whose groups changed: %d", len(changes))
	measure("full sweep, nothing changed", func() {
		if changes, err = s.recomputeMemberships(ctx, nil); err != nil || len(changes) != 0 {
			t.Fatal(err, len(changes))
		}
	})
	facts, err := st.DeviceGroupFacts(ctx, store.Scope{All: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := s.compiledDynamicGroups(ctx)
	if err != nil {
		t.Fatal(err)
	}
	measure("rule evaluation only (Go, all devices)", func() {
		for _, f := range facts {
			membershipFor(groups, f)
		}
	})
	const single = 200
	d := measure(fmt.Sprintf("per-device recompute x%d", single), func() {
		for i := range single {
			if _, err := s.recomputeMemberships(ctx, []string{facts[i].ID}); err != nil {
				t.Fatal(err)
			}
		}
	})
	t.Logf("per-device recompute: %.3f ms each", float64(d.Microseconds())/1000/single)
	ids := make([]string, 0, 100)
	for i := range 100 {
		ids = append(ids, facts[i*7].ID)
	}
	measure("queued recompute of 100 devices", func() {
		if _, err := s.recomputeMemberships(ctx, ids); err != nil {
			t.Fatal(err)
		}
	})
	const beats = 2000
	d = measure(fmt.Sprintf("%d unchanged heartbeats", beats), func() {
		for i := range beats {
			f := facts[i%len(facts)]
			if err := s.touchDevice(ctx, f.ID, f.Facts.RemoteIP, f.Facts.AgentVersion, f.Facts.LoggedInUser, f.Facts.LocalIPs, nil); err != nil {
				t.Fatal(err)
			}
		}
	})
	t.Logf("heartbeat: %.3f ms each; queued: %d", float64(d.Microseconds())/1000/beats, len(s.groupEval.pending))

	// The endpoint list with sorts and filters.
	online := make([]string, 0, 500)
	for i := range 500 {
		online = append(online, facts[i*3].ID)
	}
	for _, q := range []store.DeviceQuery{
		{},
		{Sort: "osBuild", Desc: true},
		{Sort: "ip"},
		{Sort: "status", OnlineIDs: online},
		{Sort: "patchMissing", Desc: true},
		{Sort: "agentVersion"},
		{Subnet: "10.1.0.0/16"},
		{OSName: "windows 11 pro", OSBuild: "22631.44"},
		{GroupID: groups[0].ID},
		{Search: "pc-01"},
		{Manufacturer: "dell inc.", Model: "model 3"},
	} {
		q.Scope, q.Limit = store.Scope{All: true}, 100
		var total int
		measure(fmt.Sprintf("list sort=%s desc=%v filter=%s", q.Sort, q.Desc, queryFilters(q)), func() {
			if _, total, err = st.ListDevices(ctx, q); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("  total %d", total)
	}
	measure("facets", func() {
		if _, err := st.Facets(ctx, store.Scope{All: true}); err != nil {
			t.Fatal(err)
		}
	})
	explain := func(q string, args ...any) {
		rows, err := pool.Query(ctx, "EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF, SUMMARY ON) "+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var l string
			_ = rows.Scan(&l)
			lines = append(lines, l)
		}
		t.Logf("EXPLAIN %s\n%s", q, strings.Join(lines, "\n"))
	}
	explain("SELECT group_ids FROM devices WHERE id::text = $1", facts[5].ID)
	explain("SELECT count(*) FROM devices d WHERE d.group_ids @> ARRAY[$1::bigint]", groups[0].ID)
	explain(`SELECT d.id FROM devices d WHERE fw_try_inet(d.remote_ip) <<= '10.1.0.0/16'::cidr
		OR EXISTS (SELECT 1 FROM unnest(d.local_ips) ip WHERE fw_try_inet(ip) <<= '10.1.0.0/16'::cidr)`)
	explain("SELECT d.id FROM devices d ORDER BY fw_version_key(d.os_build) DESC NULLS LAST, lower(d.hostname), d.id LIMIT 100")
}

func queryFilters(q store.DeviceQuery) string {
	var f []string
	if q.Subnet != "" {
		f = append(f, "subnet")
	}
	if q.OSName != "" || q.OSBuild != "" {
		f = append(f, "os")
	}
	if q.GroupID != 0 {
		f = append(f, "dynamicGroup")
	}
	if q.Search != "" {
		f = append(f, "search")
	}
	if q.Manufacturer != "" {
		f = append(f, "model")
	}
	return strings.Join(f, ",")
}
