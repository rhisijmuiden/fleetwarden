package agent

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	mrand "math/rand/v2"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// TestMigrationThroughput measures a capture and a restore of about 500 MB
// of mixed data through a fake server. It only runs with
// FW_MIGRATION_BENCH=1 (FW_MIGRATION_BENCH_MB sets the size):
//
//	FW_MIGRATION_BENCH=1 go test ./internal/agent/ -run MigrationThroughput -v -count=1
func TestMigrationThroughput(t *testing.T) {
	if os.Getenv("FW_MIGRATION_BENCH") == "" {
		t.Skip("set FW_MIGRATION_BENCH=1 to measure")
	}
	totalMB := 500
	if v, err := strconv.Atoi(os.Getenv("FW_MIGRATION_BENCH_MB")); err == nil && v > 0 {
		totalMB = v
	}
	profile := t.TempDir()
	raw := genBenchProfile(t, profile, int64(totalMB)<<20)

	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	srv := &fakeMigrationServer{t: t, pub: pub, id: 1, noFail: true, data: make([]byte, 0, raw)}
	hs := httptest.NewServer(srv)
	defer hs.Close()
	a := &Agent{StateDir: t.TempDir()}
	a.init()
	a.cfg = Config{Server: hs.URL, DeviceID: "dev-1", PrivateKey: key.Seed()}

	ctx := context.Background()
	var err error
	start := time.Now()
	prog := newMigProgress()
	if prog.files, err = countProfile(ctx, profile, agentproto.MigrationOptions{}); err != nil {
		t.Fatal(err)
	}
	size, sum, err := a.captureStream(ctx, 1, profile, agentproto.MigrationOptions{}, migrationOpener(profile, false),
		agentproto.MaxMigrationSize, prog)
	if err != nil {
		t.Fatal(err)
	}
	capDur := time.Since(start)

	target := t.TempDir()
	start = time.Now()
	r := agentproto.MigrationRestore{ID: 1, Size: size, SHA256: sum}
	if err := a.restoreStream(ctx, r, restoreTarget{Path: target, SameSID: true}, newMigProgress()); err != nil {
		t.Fatal(err)
	}
	resDur := time.Since(start)
	mb := float64(raw) / (1 << 20)
	t.Logf("profile %.0f MB (%d files), stream %.0f MB (%.0f%%)", mb, prog.filesDone, float64(size)/(1<<20), 100*float64(size)/float64(raw))
	t.Logf("capture %.2fs = %.0f MB/s, restore %.2fs = %.0f MB/s", capDur.Seconds(), mb/capDur.Seconds(), resDur.Seconds(), mb/resDur.Seconds())
}

// genBenchProfile fills a folder with a mix like a real profile: a few
// large incompressible files (photos, archives), text-like documents and
// many small files (AppData). It returns the bytes written.
func genBenchProfile(t *testing.T, root string, total int64) int64 {
	t.Helper()
	rng := mrand.New(mrand.NewPCG(1, 2))
	words := []string{"the", "profile", "migration", "server", "agent", "chunk", "Windows", "document", "report", "invoice",
		"meeting", "<div>", "</div>", "{\"id\":", "\"name\":", "0.25", "2026-12-15", "user", "settings", "cache", "\n", "\t"}
	text := func(n int) []byte {
		b := make([]byte, 0, n+16)
		for len(b) < n {
			b = append(b, words[rng.IntN(len(words))]...)
			b = append(b, ' ')
			if rng.IntN(8) == 0 {
				b = strconv.AppendUint(b, rng.Uint64()%100000, 10)
			}
		}
		return b[:n]
	}
	random := func(n int) []byte {
		b := make([]byte, n)
		for i := 0; i+8 <= n; i += 8 {
			v := rng.Uint64()
			b[i], b[i+1], b[i+2], b[i+3], b[i+4], b[i+5], b[i+6], b[i+7] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24),
				byte(v>>32), byte(v>>40), byte(v>>48), byte(v>>56)
		}
		return b
	}
	var written int64
	put := func(rel string, b []byte) {
		writeTestFile(t, root, rel, string(b))
		written += int64(len(b))
	}
	// 45% incompressible in 20 MB files.
	for i := 0; written < total*45/100; i++ {
		put("Pictures/img"+strconv.Itoa(i)+".jpg", random(20<<20))
	}
	// 40% documents of 64 KB to 4 MB.
	for i := 0; written < total*85/100; i++ {
		put("Documents/d"+strconv.Itoa(i/50)+"/doc"+strconv.Itoa(i)+".txt", text(64<<10+rng.IntN(4<<20)))
	}
	// The rest in small files of 1 to 16 KB.
	for i := 0; written < total; i++ {
		put("AppData/Roaming/App"+strconv.Itoa(i/200)+"/f"+strconv.Itoa(i)+".dat", text(1<<10+rng.IntN(15<<10)))
	}
	return written
}
