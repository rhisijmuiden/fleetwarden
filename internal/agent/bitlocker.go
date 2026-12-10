package agent

// BitLocker enforcement and desktop shortcuts of Endpoint Management
// policies. Both are system stores (see applySystem): BitLocker turns
// encryption on and is never undone; shortcuts are files on the public
// desktop that the agent removes again when they are no longer configured.

import (
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// More system store kinds.
const (
	SystemBitLocker = "bitlocker"
	SystemShortcuts = "shortcuts"
)

// BitLocker settings in the bitlocker store.
const (
	BitLockerOS    = "os"
	BitLockerFixed = "fixed"
)

// BitLockerValue is what the bitlocker store gets for a drive kind.
type BitLockerValue struct {
	Method        string `json:"method"` // XtsAes128 or XtsAes256
	UsedSpaceOnly bool   `json:"usedSpaceOnly,omitempty"`
}

// bitLockerMethod is the PowerShell name and the FVE policy code of a method.
func bitLockerMethod(m string) (string, string) {
	if m == agentproto.BitLockerXTS128 {
		return "XtsAes128", "6"
	}
	return "XtsAes256", "7"
}

// bitLockerValues returns the encryption method policies, so drives
// encrypted by hand or by Windows get the same method.
func bitLockerValues(b agentproto.BitLockerSettings) []agentproto.RegistryValue {
	_, code := bitLockerMethod(b.Method)
	m := agentproto.HiveMachine
	var out []agentproto.RegistryValue
	if b.EncryptOS {
		out = append(out, dword(m, fveKey, "EncryptionMethodWithXtsOs", code))
	}
	if b.EncryptFixed {
		out = append(out, dword(m, fveKey, "EncryptionMethodWithXtsFdv", code))
	}
	return out
}

// bitLockerWant returns the bitlocker store settings of the configurations.
func bitLockerWant(b agentproto.BitLockerSettings, want map[string]any) {
	method, _ := bitLockerMethod(b.Method)
	v := BitLockerValue{Method: method, UsedSpaceOnly: b.UsedSpaceOnly}
	if b.EncryptOS {
		want[BitLockerOS] = v
	}
	if b.EncryptOS && b.EncryptFixed {
		want[BitLockerFixed] = v
	}
}

// shortcutName is the setting name of a desktop shortcut.
func shortcutName(s agentproto.Shortcut) string { return "shortcut:" + strings.ToLower(s.Name) }

// IsWebShortcut reports whether a shortcut opens a web address (an .url
// file) rather than a program (an .lnk file).
func IsWebShortcut(target string) bool {
	t := strings.ToLower(target)
	return strings.HasPrefix(t, "https://") || strings.HasPrefix(t, "http://")
}

// ShortcutMarker is in every shortcut the agent makes, so it only ever
// removes its own.
const ShortcutMarker = "FleetWarden"

// URLShortcut returns the content of an .url file.
func URLShortcut(s agentproto.Shortcut) string {
	var b strings.Builder
	b.WriteString("[InternetShortcut]\r\nURL=" + s.Target + "\r\n")
	if s.Icon != "" {
		file, index, _ := strings.Cut(s.Icon, ",")
		if index == "" {
			index = "0"
		}
		b.WriteString("IconFile=" + file + "\r\nIconIndex=" + index + "\r\n")
	}
	b.WriteString("[" + ShortcutMarker + "]\r\nManaged=1\r\n")
	return b.String()
}

// shortcutsWant adds the shortcuts of a workstation configuration.
func shortcutsWant(w agentproto.WorkstationSettings, want map[string]any) {
	for _, s := range w.Shortcuts {
		want[shortcutName(s)] = s
	}
}
