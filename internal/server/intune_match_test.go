package server

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rhisijmuiden/fleetwarden/internal/intune"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// TestIntuneMatchBothWays checks on random data that the Intune match is
// the same seen from the rows (list, counts, scope: intuneMatchOf and
// intuneHasDevice) and from the devices (device list, device page:
// intuneOfDevice), and that both follow the rule written out in Go here:
// the serial first (most recently seen device, then lowest id), the Entra
// device ID only for rows no device has the serial of.
func TestIntuneMatchBothWays(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, e.cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var g1, g2 int64
	if err := conn.QueryRow(ctx, "INSERT INTO device_groups (name) VALUES ('M1') RETURNING id").Scan(&g1); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(ctx, "INSERT INTO device_groups (name) VALUES ('M2') RETURNING id").Scan(&g2); err != nil {
		t.Fatal(err)
	}
	// Devices store the Entra device ID in lower case; Graph may send it in
	// upper case (the rows below).
	guid := func(k int) string { return fmt.Sprintf("abcdef00-0000-0000-0000-%012d", k) }
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	for round := range 25 {
		rng := rand.New(rand.NewPCG(uint64(round), 7))
		for _, q := range []string{"DELETE FROM intune_devices", "DELETE FROM device_autopilot", "DELETE FROM devices"} {
			if _, err := conn.Exec(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		type dev struct {
			id, key, entra string
			seen           time.Time
			group          int64
		}
		var devs []dev
		serials := []string{"S1", "s1 ", "S2", "S3", "S4", "", "0", "To be filled by O.E.M."}
		for k := range 30 {
			d := dev{seen: base.Add(time.Duration(rng.IntN(4)) * time.Second), group: []int64{g1, g2}[rng.IntN(2)]}
			serial := fmt.Sprintf("LOCAL-%d", k)
			if rng.IntN(3) > 0 {
				serial = serials[rng.IntN(len(serials))]
			}
			d.key = intune.NormalSerial(serial)
			if err := conn.QueryRow(ctx, `INSERT INTO devices (id, group_id, public_key, hostname, platform, arch, serial, last_seen_at)
				VALUES (gen_random_uuid(), $1, $2, $3, 'windows', 'amd64', $4, $5) RETURNING id::text`,
				d.group, []byte{byte(k)}, fmt.Sprintf("m-%d", k), serial, d.seen).Scan(&d.id); err != nil {
				t.Fatal(err)
			}
			switch rng.IntN(4) {
			case 0: // no reading
			case 1: // a reading, not joined to Entra
				if _, err := conn.Exec(ctx, "INSERT INTO device_autopilot (device_id) VALUES ($1)", d.id); err != nil {
					t.Fatal(err)
				}
			default:
				d.entra = guid(rng.IntN(6))
				if _, err := conn.Exec(ctx, "INSERT INTO device_autopilot (device_id, entra_device_id) VALUES ($1, $2)", d.id, d.entra); err != nil {
					t.Fatal(err)
				}
			}
			devs = append(devs, d)
		}
		type row struct {
			id       int64
			key, aad string
		}
		var rows []row
		for k := range 12 {
			r := row{key: fmt.Sprintf("intune:%d", k)}
			if k < 7 {
				r.key = []string{"S1", "S2", "S3", "S4", "S5", "S6", "S7"}[k]
			}
			if rng.IntN(3) > 0 {
				r.aad = guid(rng.IntN(8))
			}
			if err := conn.QueryRow(ctx, `INSERT INTO intune_devices (serial_key, serial, azure_ad_device_id, device_name)
				VALUES ($1, $1, upper($2), $3) RETURNING id`, r.key, r.aad, fmt.Sprintf("r-%02d", k)).Scan(&r.id); err != nil {
				t.Fatal(err)
			}
			rows = append(rows, r)
		}

		// The rule in Go.
		better := func(a, b dev) bool { return a.seen.After(b.seen) || (a.seen.Equal(b.seen) && a.id < b.id) }
		best := func(ok func(dev) bool) *dev {
			var w *dev
			for i := range devs {
				if ok(devs[i]) && (w == nil || better(devs[i], *w)) {
					w = &devs[i]
				}
			}
			return w
		}
		want := map[int64]*dev{}
		for _, r := range rows {
			w := best(func(d dev) bool { return d.key != "" && d.key == r.key })
			if w == nil && r.aad != "" {
				w = best(func(d dev) bool { return d.entra != "" && d.entra == r.aad }) // r.aad is the lower-case guid
			}
			want[r.id] = w
		}

		// From the rows.
		list, total, err := e.st.ListIntuneDevices(ctx, store.IntuneQuery{Scope: store.Scope{All: true}, Filter: store.IntuneAll})
		if err != nil || total != len(rows) {
			t.Fatalf("round %d: list %d %v", round, total, err)
		}
		matched := 0
		for _, got := range list {
			w := want[got.ID]
			exp := ""
			if w != nil {
				exp = w.id
				matched++
			}
			if got.FleetDeviceID != exp {
				t.Errorf("round %d: row %s (aad %s) matched %q, want %q", round, got.Key, got.AzureADDeviceID, got.FleetDeviceID, exp)
			}
		}
		counts, err := e.st.IntuneCounts(ctx, store.Scope{All: true})
		if err != nil || counts.Matched != matched || counts.IntuneOnly != len(rows)-matched {
			t.Errorf("round %d: counts %+v %v, want matched %d", round, counts, err, matched)
		}
		if _, n, _ := e.st.ListIntuneDevices(ctx, store.IntuneQuery{Scope: store.Scope{All: true}, Filter: store.IntuneMatched}); n != matched {
			t.Errorf("round %d: matched filter %d, want %d", round, n, matched)
		}
		inG1 := 0
		for _, w := range want {
			if w != nil && w.group == g1 {
				inG1++
			}
		}
		if _, n, _ := e.st.ListIntuneDevices(ctx, store.IntuneQuery{Scope: store.Scope{Groups: []int64{g1}}, Filter: store.IntuneAll}); n != inG1 {
			t.Errorf("round %d: scoped list %d, want %d", round, n, inG1)
		}

		// From the devices.
		ids := make([]string, len(devs))
		for i, d := range devs {
			ids[i] = d.id
		}
		sums, err := e.st.IntuneSummaries(ctx, ids)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range devs {
			var mine []row
			for _, r := range rows {
				if w := want[r.id]; w != nil && w.id == d.id {
					mine = append(mine, r)
				}
			}
			// Shown: the row won by serial, then the lowest id.
			slices.SortFunc(mine, func(a, b row) int {
				if (a.key == d.key) != (b.key == d.key) {
					if a.key == d.key {
						return -1
					}
					return 1
				}
				return int(a.id - b.id)
			})
			got, err := e.st.IntuneDeviceByFleetID(ctx, d.id)
			_, inSums := sums[d.id]
			switch {
			case len(mine) == 0:
				if !errors.Is(err, store.ErrNotFound) || inSums {
					t.Errorf("round %d: device %s has no row, got %+v %v (summary %v)", round, d.id, got.Key, err, inSums)
				}
			case err != nil || got.ID != mine[0].id || got.FleetDeviceID != d.id || !inSums:
				t.Errorf("round %d: device %s (key %q entra %q) got row %d %v, want %d (summary %v)", round, d.id, d.key, d.entra,
					got.ID, err, mine[0].id, inSums)
			}
		}
		if len(sums) > len(devs) {
			t.Errorf("round %d: %d summaries for %d devices", round, len(sums), len(devs))
		}
	}
	if _, err := e.st.IntuneDeviceByFleetID(ctx, "not-a-uuid"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("bad id: %v", err)
	}
}
