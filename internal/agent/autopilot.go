package agent

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
)

// Windows Autopilot hardware hash (Intune part 2). The agent reads it at most
// once a day while the module intune is on, or at once when the server sends
// the message autopilot.request, and sends it with the next inventory. The
// time of the last reading is kept in the state folder, so a restart (an
// agent update, a reboot) does not read it again: the WMI query behind it
// takes seconds of CPU. The hash itself is never stored or logged by the
// agent; the server keeps the last one it got.

const (
	autopilotEvery     = 24 * time.Hour
	autopilotTimeout   = 2 * time.Minute
	autopilotStateFile = "autopilot-state.json"
)

type autopilotState struct {
	mu     sync.Mutex
	loaded bool      // last was read from autopilotStateFile
	last   time.Time // last reading (also a failed one)
	force  bool      // the server asked for a reading
}

// autopilotStateDisk is the content of autopilotStateFile.
type autopilotStateDisk struct {
	LastReading time.Time `json:"lastReading"`
}

// intuneOn reports whether the server switched the module intune on. Unlike
// moduleOn it is false without a module list: intune is off by default, and
// an older server never asks for the hash.
func (a *Agent) intuneOn() bool {
	c := a.modules.Load()
	return c != nil && c.Modules != nil && c.ModuleOn(modules.Intune)
}

// handleAutopilotHash answers the message autopilot.request: a new reading in an
// inventory sent now.
func (a *Agent) handleAutopilotHash() {
	a.autopilot.mu.Lock()
	a.autopilot.force = true
	a.autopilot.mu.Unlock()
	a.requestInventory()
}

// autopilotReading returns a new reading for the inventory when one is due,
// else nil.
func (a *Agent) autopilotReading(ctx context.Context, inv agentproto.Inventory) *agentproto.AutopilotInfo {
	collect := a.Autopilot
	if collect == nil {
		if runtime.GOOS != "windows" {
			return nil
		}
		collect = collectAutopilot
	}
	// Autopilot is for Windows 10/11 clients, not for servers.
	if !a.intuneOn() || inv.OS.Kind == "server" || inv.OS.Kind == "hypervisor" {
		return nil
	}
	now := time.Now()
	path := filepath.Join(a.stateDir(), autopilotStateFile)
	a.autopilot.mu.Lock()
	if !a.autopilot.loaded {
		a.autopilot.loaded = true
		var disk autopilotStateDisk
		if readJSONFile(path, &disk) {
			a.autopilot.last = disk.LastReading
		}
	}
	// A last reading in the future (the clock was set back) counts as none.
	last := a.autopilot.last
	due := a.autopilot.force || last.IsZero() || last.After(now) || now.Sub(last) >= autopilotEvery
	if due {
		a.autopilot.force, a.autopilot.last = false, now
	}
	a.autopilot.mu.Unlock()
	if !due {
		return nil
	}
	// Written before the reading, so a reading that hangs or crashes the
	// agent is not retried at once after a restart either. A failed write
	// only costs a reading after the next restart.
	err := os.MkdirAll(a.stateDir(), 0o700)
	if err == nil {
		err = writeJSONFile(path, autopilotStateDisk{LastReading: now.UTC()})
	}
	if err != nil {
		a.Log.Debug("saving the autopilot state", "err", err)
	}
	cctx, cancel := context.WithTimeout(ctx, autopilotTimeout)
	defer cancel()
	info := collect(cctx)
	if info.Hash == "" && errors.Is(cctx.Err(), context.DeadlineExceeded) {
		info.Error = "reading the hardware hash took too long"
	}
	if info.Hash == "" && info.Error == "" {
		info.Error = "Windows returned no hardware hash"
		if inv.Hardware.Virtual {
			info.Error = "not available on a virtual machine"
		}
	}
	info.CollectedAt = now.UTC()
	if info.Error != "" {
		a.Log.Info("autopilot hardware hash not read", "reason", info.Error)
	} else {
		a.Log.Info("autopilot hardware hash read")
	}
	return &info
}

// autopilotPlainError turns a WMI or PowerShell error into plain words.
func autopilotPlainError(raw string) string {
	l := strings.ToLower(raw)
	switch {
	case strings.Contains(l, "access denied") || strings.Contains(l, "0x80041003") || strings.Contains(l, "0x80070005"):
		return "access denied: the agent must run as SYSTEM to read the hardware hash"
	case strings.Contains(l, "invalid namespace") || strings.Contains(l, "invalid class") ||
		strings.Contains(l, "0x8004100e") || strings.Contains(l, "0x80041010") || strings.Contains(l, "not found"):
		return "MDM bridge unavailable: this Windows edition or version does not offer the hardware hash"
	case strings.Contains(l, "generic failure") || strings.Contains(l, "0x80041001"):
		return "Windows could not compute the hardware hash (WMI generic failure); a restart often helps"
	case strings.Contains(l, "not supported") || strings.Contains(l, "0x8004100c"):
		return "not available on this device"
	}
	raw = strings.TrimSpace(raw)
	if len(raw) > 200 {
		raw = raw[:200]
	}
	return "could not read the hardware hash: " + raw
}

var guidLineRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// parseDsregDeviceID reads the DeviceId line of "dsregcmd /status"; empty
// when the device is not joined to Entra.
func parseDsregDeviceID(out string) string {
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok || strings.TrimSpace(k) != "DeviceId" {
			continue
		}
		if v = strings.TrimSpace(v); guidLineRE.MatchString(v) {
			return strings.ToLower(v)
		}
	}
	return ""
}
