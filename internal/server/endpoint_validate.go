package server

import (
	"slices"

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
	i := w.Icons
	if *w == (agentproto.WorkstationSettings{Icons: i}) && i.ThisPC == nil && i.RecycleBin == nil && i.UserFiles == nil && i.Network == nil && i.ControlPanel == nil {
		return "nothing_configured"
	}
	return ""
}
