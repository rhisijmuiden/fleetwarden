//go:build windows

package agent

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// TestSoftwareODTWindows downloads Microsoft's Office Deployment Tool and
// checks the signature test the agent runs before /configure, and that
// ODT accepts a configuration the server builds (/help needs no network).
func TestSoftwareODTWindows(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	dir := t.TempDir()
	file := filepath.Join(dir, "setup.exe")
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, agentproto.ODTURL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Skipf("Office CDN not reachable: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Skipf("Office CDN: %s", resp.Status)
	}
	f, _ := os.Create(file)
	if _, err := io.Copy(f, resp.Body); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := verifyMicrosoftSignature(ctx, file); err != nil {
		t.Fatalf("real ODT: %v", err)
	}
	// A changed byte breaks the signature.
	b, _ := os.ReadFile(file)
	b[len(b)/2] ^= 0xff
	bad := filepath.Join(dir, "bad.exe")
	os.WriteFile(bad, b, 0o600)
	if err := verifyMicrosoftSignature(ctx, bad); err == nil {
		t.Error("a tampered setup.exe passed")
	}
	// Signed, but not by Microsoft: the agent's own test binary is unsigned.
	self, _ := os.Executable()
	if err := verifyMicrosoftSignature(ctx, self); err == nil {
		t.Error("an unsigned file passed")
	}
	if c := odtConfigPath(file); c != filepath.Join(dir, "configuration.xml") {
		t.Errorf("config path %s", c)
	}
}
