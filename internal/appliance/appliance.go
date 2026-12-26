// Package appliance keeps the Debian system the FleetWarden server runs on
// up to date. The server writes request files for the privileged helper
// (fleetwarden-os-update.service) and reads back its status, the last check
// result and the run history. It also reads the dpkg database to match the
// server's own packages against the Debian security tracker.
//
// See docs/appliance-contract.md for the file formats.
package appliance

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Actions and modes the helper accepts.
const (
	ActionCheck   = "check"
	ActionUpgrade = "upgrade"
	ActionReboot  = "reboot"

	ModeAll      = "all"
	ModeSecurity = "security"
)

// States the helper reports.
const (
	StateChecking  = "checking"
	StateUpgrading = "upgrading"
	StateRebooting = "rebooting"
	StateCompleted = "completed"
	StateFailed    = "failed"
)

// staleAfter is how long a busy status may go without an update before the
// helper is assumed dead.
// It is longer than the service timeout (TimeoutStartSec=2h), because the
// helper only writes its status between phases.
const staleAfter = 150 * time.Minute

var idRE = regexp.MustCompile(`^[0-9A-Za-z-]{1,40}$`)

// ValidID reports whether id is a run id the helper accepts.
func ValidID(id string) bool { return idRE.MatchString(id) }

// ValidAction reports whether a is a known action.
func ValidAction(a string) bool { return a == ActionCheck || a == ActionUpgrade || a == ActionReboot }

// ValidMode reports whether m is a known upgrade mode.
func ValidMode(m string) bool { return m == ModeAll || m == ModeSecurity }

// NewID returns a run id like 20261226T120000Z-ab12.
func NewID(now time.Time) string {
	b := make([]byte, 2)
	_, _ = rand.Read(b)
	return now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b)
}

// Request is the file the server writes for the helper.
type Request struct {
	ID          string    `json:"id"`
	Action      string    `json:"action"`
	Mode        string    `json:"mode"`
	RequestedBy string    `json:"requestedBy"`
	RequestedAt time.Time `json:"requestedAt"`
}

// Status is written by the helper while it works.
type Status struct {
	ID          string    `json:"id"`
	Action      string    `json:"action"`
	Mode        string    `json:"mode"`
	State       string    `json:"state"`
	Message     string    `json:"message"`
	RequestedBy string    `json:"requestedBy"`
	StartedAt   time.Time `json:"startedAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	Upgraded    int       `json:"upgraded"`
}

// Busy reports whether s is a busy state (it may be stale).
func (s Status) Busy() bool {
	return s.State == StateChecking || s.State == StateUpgrading || s.State == StateRebooting
}

// RunningAt reports whether the helper is still busy at now. A busy status
// that has not changed for 150 minutes is stale (the helper died).
func (s Status) RunningAt(now time.Time) bool {
	return s.Busy() && now.Sub(s.UpdatedAt) < staleAfter
}

// Settle turns a "rebooting" status into "completed" once the system booted
// after it was written: the helper cannot report the end of a reboot itself.
func (s Status) Settle(bootTime time.Time) Status {
	if s.State == StateRebooting && !bootTime.IsZero() && bootTime.After(s.UpdatedAt) {
		s.State = StateCompleted
	}
	return s
}

// Upgradable is a package with a newer version on offer.
type Upgradable struct {
	Package   string `json:"package"`
	Installed string `json:"installed"`
	Candidate string `json:"candidate"`
	Origin    string `json:"origin"`
	Security  bool   `json:"security"`
}

// State is the result of the last check (state.json).
type State struct {
	CheckedAt      time.Time    `json:"checkedAt"`
	Release        string       `json:"release"`
	Virtualization string       `json:"virtualization"`
	Container      bool         `json:"container"`
	RebootRequired bool         `json:"rebootRequired"`
	RebootPackages []string     `json:"rebootPackages"`
	Upgradable     []Upgradable `json:"upgradable"`
	Error          string       `json:"error"`
}

// Settings are the automatic update settings (setting key "appliance").
type Settings struct {
	AutoSecurity bool       `json:"autoSecurity"`
	AutoTime     string     `json:"autoTime"` // HH:MM, server local time
	AutoReboot   bool       `json:"autoReboot"`
	LastAutoRun  *time.Time `json:"lastAutoRun"`
}

// DefaultAutoTime is the time of the automatic security run.
const DefaultAutoTime = "03:30"

var timeRE = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// ValidTime reports whether v is an HH:MM time.
func ValidTime(v string) bool { return timeRE.MatchString(v) }

// ErrBusy is returned when a run is already pending or running.
var ErrBusy = errors.New("an appliance run is already in progress")

// RequestRun writes the request for the helper, which a systemd path unit
// starts when the file appears.
func RequestRun(dir string, r Request, status Status, now time.Time) error {
	if !ValidID(r.ID) || !ValidAction(r.Action) {
		return fmt.Errorf("invalid request %q/%q", r.ID, r.Action)
	}
	if r.Action == ActionUpgrade && !ValidMode(r.Mode) {
		return fmt.Errorf("invalid mode %q", r.Mode)
	}
	if r.Mode == "" {
		r.Mode = ModeAll
	}
	if status.RunningAt(now) {
		return ErrBusy
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	path := filepath.Join(dir, "request.json")
	if _, err := os.Lstat(path); err == nil {
		return ErrBusy
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".request-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o640); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Link fails when a request already exists, so two admins clicking at
	// the same moment cannot overwrite each other's request.
	if err := os.Link(tmp.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ErrBusy
		}
		return err
	}
	return nil
}

// Pending reports whether a request is waiting for the helper.
func Pending(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, "request.json"))
	return err == nil
}

// maxFile bounds the helper's JSON files.
const maxFile = 4 << 20

func readJSON(path string, v any) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return false, err
	}
	if fi.Size() > maxFile {
		return false, fmt.Errorf("%s is too large", path)
	}
	if err := json.NewDecoder(f).Decode(v); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}

// ReadStatus reads status.json; a missing file gives an empty status.
func ReadStatus(dir string) (Status, error) {
	var s Status
	_, err := readJSON(filepath.Join(dir, "status.json"), &s)
	return s, err
}

// ReadState reads state.json; nil when no check ran yet.
func ReadState(dir string) (*State, error) {
	var s State
	ok, err := readJSON(filepath.Join(dir, "state.json"), &s)
	if !ok || err != nil {
		return nil, err
	}
	if s.Upgradable == nil {
		s.Upgradable = []Upgradable{}
	}
	if s.RebootPackages == nil {
		s.RebootPackages = []string{}
	}
	return &s, nil
}

// maxHistory is how many runs history.json keeps.
const maxHistory = 20

// ReadHistory reads history.json, newest first.
func ReadHistory(dir string) ([]Status, error) {
	var h []Status
	if _, err := readJSON(filepath.Join(dir, "history.json"), &h); err != nil {
		return []Status{}, err
	}
	if h == nil {
		h = []Status{}
	}
	if len(h) > maxHistory {
		h = h[:maxHistory]
	}
	return h, nil
}

// LogPath is the apt log of a run; "" for an invalid id.
func LogPath(dir, id string) string {
	if !ValidID(id) {
		return ""
	}
	return filepath.Join(dir, "logs", id+".log")
}

// clean trims and drops control characters from text read from the helper.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
}
