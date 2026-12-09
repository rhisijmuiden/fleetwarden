package server

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Checks of the configuration types that Endpoint Management added.

func validDeviceControl(d *agentproto.DeviceControlSettings, platform string) string {
	levels := agentproto.DeviceAccessLevels[platform]
	for kind, v := range map[string]string{"removableStorage": d.RemovableStorage, "phones": d.Phones, "optical": d.Optical} {
		if v != "" && !slices.Contains(levels[kind], v) {
			return "invalid_device_access"
		}
	}
	if platform != "windows" {
		d.BlockExecute, d.DisableAutorun = false, false
	}
	if *d == (agentproto.DeviceControlSettings{}) {
		return "nothing_configured"
	}
	return ""
}

func validWorkstation(w *agentproto.WorkstationSettings) string {
	switch {
	case !slices.Contains([]string{"", agentproto.ThemeLight, agentproto.ThemeDark}, w.Theme):
		return "invalid_theme"
	case !slices.Contains([]string{"", agentproto.TaskbarLeft, agentproto.TaskbarCenter}, w.TaskbarAlign):
		return "invalid_taskbar"
	case !slices.Contains([]string{"", agentproto.SearchHidden, agentproto.SearchIcon, agentproto.SearchBox}, w.Search):
		return "invalid_search"
	}
	if len(w.Shortcuts) > maxShortcuts {
		return "too_many_shortcuts"
	}
	seen := map[string]bool{}
	for i := range w.Shortcuts {
		sc := &w.Shortcuts[i]
		sc.Name, sc.Target = strings.TrimSpace(sc.Name), strings.TrimSpace(sc.Target)
		sc.Arguments, sc.Icon = strings.TrimSpace(sc.Arguments), strings.TrimSpace(sc.Icon)
		if bad := validShortcut(sc); bad != "" {
			return bad
		}
		if seen[strings.ToLower(sc.Name)] {
			return "duplicate_shortcut"
		}
		seen[strings.ToLower(sc.Name)] = true
	}
	i := w.Icons
	empty := w.Theme == "" && w.TaskbarAlign == "" && w.Search == "" && !w.HideTaskView && !w.HideWidgets &&
		!w.DisableCopilot && !w.ShowExtensions && len(w.Shortcuts) == 0
	if empty && i.ThisPC == nil && i.RecycleBin == nil && i.UserFiles == nil && i.Network == nil && i.ControlPanel == nil {
		return "nothing_configured"
	}
	return ""
}

const maxShortcuts = 30

// shortcutNameRE is a Windows file name without extension.
var shortcutNameRE = regexp.MustCompile(`^[^\\/:*?"<>|\x00-\x1f]{1,80}$`)

// programPathRE is a full path: a drive letter, a network share or an
// environment variable such as %ProgramFiles%.
var programPathRE = regexp.MustCompile(`^([A-Za-z]:\\|\\\\|%[A-Za-z_()]+%\\)`)

func validShortcut(sc *agentproto.Shortcut) string {
	if !shortcutNameRE.MatchString(sc.Name) || strings.HasSuffix(sc.Name, ".") || strings.HasSuffix(sc.Name, " ") {
		return "invalid_shortcut_name"
	}
	if len(sc.Target) > 2000 || len(sc.Arguments) > 1000 || len(sc.Icon) > 500 || strings.ContainsAny(sc.Target+sc.Arguments+sc.Icon, "\r\n\x00") {
		return "invalid_shortcut_target"
	}
	if strings.HasPrefix(strings.ToLower(sc.Target), "http://") || strings.HasPrefix(strings.ToLower(sc.Target), "https://") {
		u, err := url.Parse(sc.Target)
		if err != nil || u.Host == "" {
			return "invalid_shortcut_target"
		}
		sc.Arguments = "" // a web shortcut has no arguments
		return ""
	}
	if !programPathRE.MatchString(sc.Target) {
		return "invalid_shortcut_target"
	}
	return ""
}

func validBitLocker(b *agentproto.BitLockerSettings) string {
	if !slices.Contains([]string{"", agentproto.BitLockerXTS128, agentproto.BitLockerXTS256}, b.Method) {
		return "invalid_bitlocker_method"
	}
	if b.Method == "" {
		b.Method = agentproto.BitLockerXTS256
	}
	if !b.EncryptOS {
		// Fixed drives unlock with the key of the system drive.
		return "bitlocker_needs_os"
	}
	return ""
}
