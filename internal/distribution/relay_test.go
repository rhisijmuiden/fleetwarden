package distribution

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/distproto"
)

func TestPacerShared(t *testing.T) {
	var rate atomic.Int64
	p := &pacer{rate: &rate}
	now := time.Now()
	if d := p.delay(1<<20, now); d != 0 {
		t.Fatalf("unlimited: %v", d)
	}
	rate.Store(8000) // 1,000,000 bytes a second
	// Two downloads at the same moment share the rate: the second waits
	// for the first one's bytes too.
	first, second := p.delay(500_000, now), p.delay(500_000, now)
	if first != 250*time.Millisecond || second != 750*time.Millisecond {
		t.Fatalf("shared: %v %v", first, second)
	}
	// Idle time is not saved up beyond the burst.
	if d := p.delay(500_000, now.Add(10*time.Second)); d != 250*time.Millisecond {
		t.Fatalf("after idle: %v", d)
	}
}

// testSatellite is a distribution server whose management server is ts.
func testSatellite(t *testing.T, content []byte, delay time.Duration) (*Server, *atomic.Int64, distproto.File) {
	t.Helper()
	sum := sha256.Sum256(content)
	f := distproto.File{SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	hits := &atomic.Int64{}
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != distproto.PathContent+f.SHA256 {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		time.Sleep(delay)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
	}))
	t.Cleanup(ts.Close)
	_, key, _ := ed25519.GenerateKey(nil)
	s := &Server{cfg: Config{Server: ts.URL, ContentDir: t.TempDir()}, log: slog.New(slog.NewTextHandler(io.Discard, nil)), key: key,
		id: Identity{ID: distproto.IDPrefix + "1"}, client: ts.Client(), now: time.Now, kick: make(chan struct{}, 1), have: map[string]bool{},
		enabled: true}
	s.init()
	return s, hits, f
}

// Agents asking at the same time for a file the satellite does not hold
// yet get it from one download.
func TestFetchSharedOnce(t *testing.T) {
	content := bytes.Repeat([]byte("fleetwarden"), 10_000)
	s, hits, f := testSatellite(t, content, 200*time.Millisecond)
	var wg sync.WaitGroup
	recs := make([]*httptest.ResponseRecorder, 8)
	for i := range recs {
		recs[i] = httptest.NewRecorder()
		wg.Go(func() {
			r := httptest.NewRequest(http.MethodGet, distproto.PathContent+f.SHA256, nil)
			s.serveFetched(recs[i], r, distproto.AuthorizeReply{SHA256: f.SHA256, Size: f.Size}, "dev")
		})
	}
	// The sync loop asking for it meanwhile joins the same download.
	if err := s.fetchShared(context.Background(), f).wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if n := hits.Load(); n != 1 {
		t.Errorf("downloads from the management server: %d", n)
	}
	for i, rec := range recs {
		if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), content) || rec.Header().Get("Content-Length") != "110000" {
			t.Errorf("agent %d: %d %d bytes", i, rec.Code, rec.Body.Len())
		}
	}
	if !s.stored(f.SHA256, f.Size) || s.served.Load() != int64(len(recs)) {
		t.Errorf("stored %v, served %d", s.stored(f.SHA256, f.Size), s.served.Load())
	}
}

// The bandwidth limit holds for a file fetched for agents too.
func TestFetchThroughBandwidth(t *testing.T) {
	content := bytes.Repeat([]byte{7}, 100_000)
	s, hits, f := testSatellite(t, content, 0)
	s.bandwidth.Store(800) // 100,000 bytes a second
	start := time.Now()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			s.serveFetched(rec, httptest.NewRequest(http.MethodGet, distproto.PathContent+f.SHA256, nil),
				distproto.AuthorizeReply{SHA256: f.SHA256, Size: f.Size}, "dev")
			if rec.Body.Len() != len(content) {
				t.Errorf("got %d bytes", rec.Body.Len())
			}
		})
	}
	wg.Wait()
	took := time.Since(start)
	// One second at the limit (less the burst), not four, and not instantly.
	if took < 600*time.Millisecond || took > 3*time.Second || hits.Load() != 1 {
		t.Errorf("took %v with %d downloads", took, hits.Load())
	}
	t.Logf("4 agents, 100 kB at 800 kbit/s: %v, %d download", took.Round(time.Millisecond), hits.Load())
}

func TestInManifest(t *testing.T) {
	s := &Server{manifestIdx: map[string]bool{"abc": true, "fleetwarden-agent.msi": true}}
	for p, want := range map[string]bool{"/agent/v1/software/abc": true, "/agent/v1/files/fleetwarden-agent.msi": true, "/agent/v1/files/x": false} {
		if s.inManifest(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
}
