package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// TestOSDMigrationThroughput measures the server's data path: about 512 MB
// posted in TransferChunk pieces, the check at the end, reading it back, and
// the hash when hash.json is lost. It only runs with FW_MIGRATION_BENCH=1
// (FW_MIGRATION_BENCH_MB sets the size):
//
//	FW_MIGRATION_BENCH=1 FW_TEST_DATABASE_URL=... go test ./internal/server/ -run OSDMigrationThroughput -v -count=1
func TestOSDMigrationThroughput(t *testing.T) {
	if os.Getenv("FW_MIGRATION_BENCH") == "" {
		t.Skip("set FW_MIGRATION_BENCH=1 to measure")
	}
	totalMB := 512
	if v, err := strconv.Atoi(os.Getenv("FW_MIGRATION_BENCH_MB")); err == nil && v > 0 {
		totalMB = v
	}
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	prof := migProfile(t, e, admin)
	_, info := e.createToken(admin, 1)
	src := migEnroll(t, e, info.Token, "PC-BENCH", "SN-BENCH-1")
	tgt := migEnroll(t, e, info.Token, "PC-BENCH-NEW", "SN-BENCH-2")
	sc := migConn(t, e, src)
	var m store.OSDMigration
	if code := admin.do("POST", "/api/v1/osdeploy/migrations", osdMigrationReq{DeviceID: src.id, ProfileID: prof.ID,
		Options: &agentproto.MigrationOptions{LimitGB: 100}}, &m); code != 201 {
		t.Fatalf("create: %d", code)
	}
	chunks := [][]byte{randBytes(agentproto.TransferChunk), randBytes(agentproto.TransferChunk)}
	n := totalMB << 20 / agentproto.TransferChunk
	h := sha256.New()
	start := time.Now()
	for i := range n {
		c := chunks[i%2]
		if code, body := migData(t, e, src, m.ID, int64(i)*agentproto.TransferChunk, c); code != 204 {
			t.Fatalf("chunk %d: %d %s", i, code, body)
		}
		h.Write(c)
	}
	postDur := time.Since(start)
	size := int64(n) * agentproto.TransferChunk
	start = time.Now()
	migSend(t, e, sc, agentproto.TypeMigrationStatus, "", agentproto.MigrationStatus{ID: m.ID, Phase: agentproto.MigrationPhaseCapture,
		State: agentproto.MigrationCompleted, Size: size, SHA256: hex.EncodeToString(h.Sum(nil))})
	finishDur := time.Since(start)
	if m = migGet(t, e, m.ID); m.State != store.MigCaptured {
		t.Fatalf("not captured: %+v", m)
	}
	if code := admin.do("POST", "/api/v1/osdeploy/migrations/"+itoa(m.ID)+"/restore", map[string]string{"deviceId": tgt.id}, nil); code != 200 {
		t.Fatalf("restore: %d", code)
	}
	start = time.Now()
	for off := int64(0); off < size; off += agentproto.TransferChunk {
		if code, _ := migData(t, e, tgt, m.ID, off, nil); code != 200 {
			t.Fatalf("get %d: %d", off, code)
		}
	}
	getDur := time.Since(start)
	m = migGet(t, e, m.ID)
	if err := os.Remove(e.srv.osdHashPath(m.ID)); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if _, err := e.srv.osdStreamHash(context.Background(), m, size); err != nil {
		t.Fatal(err)
	}
	rehashDur := time.Since(start)
	mb := float64(size) / (1 << 20)
	t.Logf("%0.f MB: post %.2fs = %.0f MB/s, finish %.2fs, get %.2fs = %.0f MB/s, hash without hash.json %.2fs = %.0f MB/s",
		mb, postDur.Seconds(), mb/postDur.Seconds(), finishDur.Seconds(), getDur.Seconds(), mb/getDur.Seconds(),
		rehashDur.Seconds(), mb/rehashDur.Seconds())
}
