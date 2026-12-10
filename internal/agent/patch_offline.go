package agent

// Offline scanning: the agent keeps Microsoft's offline scan catalog
// (wsusscn2.cab) from the server cache and tells the update backend to scan
// with it, for devices that can't reach Microsoft.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// OfflineScanner is a PatchBackend that can scan with the offline catalog.
type OfflineScanner interface {
	// SetOfflineScan sets the mode ("", fallback or always) and the
	// catalog file ("" when there is none).
	SetOfflineScan(mode, cabPath string)
}

// errNoScanCab: the server has no offline catalog yet.
var errNoScanCab = errors.New("the server has no offline scan catalog yet")

const (
	scanCabFile = "wsusscn2.cab"
	// maxScanCabSize caps the catalog (about 700 MB in 2026).
	maxScanCabSize = 4 << 30
)

// prepareOfflineScan fetches the catalog the server names when it changed,
// and hands mode and file to the backend.
func (a *Agent) prepareOfflineScan(ctx context.Context, be PatchBackend) {
	sc, ok := be.(OfflineScanner)
	if !ok {
		return
	}
	cfg := a.patchConfig()
	mode := cfg.OfflineScan
	if mode != agentproto.OfflineScanFallback && mode != agentproto.OfflineScanAlways {
		sc.SetOfflineScan("", "")
		a.removeScanCab()
		return
	}
	path, err := a.fetchScanCab(ctx, cfg.ScanCab)
	if err != nil {
		a.Log.Warn("offline scan catalog", "err", err)
	}
	sc.SetOfflineScan(mode, path)
}

// fetchScanCab keeps the catalog in the state folder; a sidecar file holds
// its SHA-256 so it is only fetched when the server has a new one.
func (a *Agent) fetchScanCab(ctx context.Context, cab *agentproto.ScanCab) (string, error) {
	a.patch.cabMu.Lock()
	defer a.patch.cabMu.Unlock()
	dst := filepath.Join(a.stateDir(), scanCabFile)
	if cab == nil || !sha256HexRE.MatchString(strings.ToLower(cab.SHA256)) || cab.Size <= 0 || cab.Size > maxScanCabSize {
		return "", errNoScanCab
	}
	sum := strings.ToLower(cab.SHA256)
	if held, err := readFileString(dst + ".sha256"); err == nil && held == sum {
		if st, err := statSize(dst); err == nil && st == cab.Size {
			return dst, nil
		}
	}
	tmp := dst + ".download"
	_ = os.Remove(tmp)
	if err := a.downloadSigned(ctx, agentproto.PathWUCache+sum, sum, cab.Size, tmp); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	_ = os.Remove(dst + ".sha256")
	if err := os.Rename(tmp, dst); err != nil {
		return "", err
	}
	if err := os.WriteFile(dst+".sha256", []byte(sum), 0o600); err != nil {
		return "", err
	}
	a.Log.Info("offline scan catalog fetched", "sha256", sum, "bytes", cab.Size)
	return dst, nil
}

// removeScanCab deletes the catalog when offline scanning is off.
func (a *Agent) removeScanCab() {
	a.patch.cabMu.Lock()
	defer a.patch.cabMu.Unlock()
	dst := filepath.Join(a.stateDir(), scanCabFile)
	for _, p := range []string{dst, dst + ".sha256", dst + ".download"} {
		_ = os.Remove(p)
	}
}

func readFileString(p string) (string, error) {
	b, err := os.ReadFile(p)
	return strings.TrimSpace(string(b)), err
}

func statSize(p string) (int64, error) {
	st, err := os.Stat(p)
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}
