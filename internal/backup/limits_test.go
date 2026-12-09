package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A location that claims huge Argon2 parameters must be refused before the
// key derivation runs.
func TestOpenRepoRejectsHostileKDF(t *testing.T) {
	_, dir := newLocalRepo(t, "secret passphrase")
	path := filepath.Join(dir, configName)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(c *repoConfig)
	}{
		{"memory", func(c *repoConfig) { c.KDF.Memory = 1<<32 - 1 }},
		{"time", func(c *repoConfig) { c.KDF.Time = 1 << 30 }},
		{"threads", func(c *repoConfig) { c.KDF.Threads = 255 }},
		{"zero time", func(c *repoConfig) { c.KDF.Time = 0 }},
		{"short salt", func(c *repoConfig) { c.KDF.Salt = []byte{1} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cfg repoConfig
			if err := json.Unmarshal(raw, &cfg); err != nil {
				t.Fatal(err)
			}
			tc.edit(&cfg)
			b, _ := json.Marshal(cfg)
			if err := os.WriteFile(path, b, 0o600); err != nil {
				t.Fatal(err)
			}
			be, err := openLocal(dir)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := OpenRepo(context.Background(), be, "secret passphrase", false); err == nil ||
				!strings.Contains(err.Error(), "key derivation") {
				t.Fatalf("hostile KDF accepted: %v", err)
			}
		})
	}
	// The default parameters stay accepted.
	var cfg repoConfig
	cfg.KDF.Time, cfg.KDF.Memory, cfg.KDF.Threads, cfg.KDF.Salt = 3, 64*1024, 4, make([]byte, 16)
	if err := checkKDF(cfg); err != nil {
		t.Fatalf("default parameters refused: %v", err)
	}
}

func TestReadObjectLimit(t *testing.T) {
	if _, err := readObject("x", bytes.NewReader(make([]byte, 1024))); err != nil {
		t.Fatal(err)
	}
	if _, err := readObject("x", &hugeReader{n: MaxObjectSize + 10}); err == nil {
		t.Fatal("oversized object accepted")
	}
}

type hugeReader struct{ n int }

func (z *hugeReader) Read(p []byte) (int, error) {
	if z.n <= 0 {
		return 0, io.EOF
	}
	if len(p) > z.n {
		p = p[:z.n]
	}
	clear(p)
	z.n -= len(p)
	return len(p), nil
}
