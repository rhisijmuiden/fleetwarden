package agent

// Endpoint Management settings: device control (removable storage, phones,
// CD/DVD) and the look of the Windows workstation. On Windows both are
// registry values, applied with the other registry settings. On Linux device
// control is a modprobe file and a udev rule, kept by applyFiles.

import (
	"runtime"
	"sort"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// configGOOS is the platform the settings are built for (tests change it).
var configGOOS = runtime.GOOS

// Device classes of the Windows "Removable Storage Access" policies.
const (
	classRemovableDisk = "{53f5630d-b6bf-11d0-94f2-00a0c91efb8b}"
	classOptical       = "{53f56308-b6bf-11d0-94f2-00a0c91efb8b}"
	classWPD1          = "{6AC27878-A6FA-4155-BA85-F98F491D4F33}"
	classWPD2          = "{F33FDC04-D1AC-4E8E-9A30-19BBD4B108AE}"

	removableStorageKey = `SOFTWARE\Policies\Microsoft\Windows\RemovableStorageDevices\`
	fveKey              = `SYSTEM\CurrentControlSet\Policies\Microsoft\FVE`
	explorerPolicyKey   = `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\Explorer`
	usbStorServiceKey   = `SYSTEM\CurrentControlSet\Services\USBSTOR`
	uaspServiceKey      = `SYSTEM\CurrentControlSet\Services\UASPStor`
)

// registryRestore holds registry values that must not be removed when no
// configuration sets them any more: they are put back to their Windows
// default instead (key\\value in lower case -> DWORD).
var registryRestore = map[string]uint32{
	strings.ToLower(usbStorServiceKey + `\\Start`): 3,
	strings.ToLower(uaspServiceKey + `\\Start`):    3,
}

// RegistryRestoreValue returns the default a value goes back to instead of
// being removed, for the values in registryRestore.
func RegistryRestoreValue(name string) (uint32, bool) {
	v, ok := registryRestore[strings.ToLower(strings.TrimLeft(name, `\`))]
	return v, ok
}

func dword(hive, key, name string, v string) agentproto.RegistryValue {
	return agentproto.RegistryValue{Hive: hive, Key: key, Name: name, Type: agentproto.RegDWord, Value: v}
}

// deviceControlValues returns the Windows registry values of a device control
// configuration. Only storage classes are named, so mice, keyboards and
// other USB devices are never affected.
func deviceControlValues(d agentproto.DeviceControlSettings) []agentproto.RegistryValue {
	var out []agentproto.RegistryValue
	m := agentproto.HiveMachine
	deny := func(class, level string, execute bool) {
		key := removableStorageKey + class
		switch level {
		case agentproto.AccessReadOnly, agentproto.AccessEncrypted:
			if level == agentproto.AccessReadOnly {
				out = append(out, dword(m, key, "Deny_Write", "1"))
			}
		case agentproto.AccessBlock:
			out = append(out, dword(m, key, "Deny_Read", "1"), dword(m, key, "Deny_Write", "1"))
			if execute {
				out = append(out, dword(m, key, "Deny_Execute", "1"))
			}
		}
	}
	deny(classRemovableDisk, d.RemovableStorage, true)
	switch d.RemovableStorage {
	case agentproto.AccessBlock:
		// The storage policy above is enforced by a filter driver; turning
		// off the USB storage drivers as well makes the block hold even when
		// that policy does not apply (it broke after some updates in 2025).
		out = append(out, dword(m, usbStorServiceKey, "Start", "4"), dword(m, uaspServiceKey, "Start", "4"))
	case agentproto.AccessEncrypted:
		// "Deny write access to removable drives not protected by
		// BitLocker", and let users turn on BitLocker To Go themselves.
		out = append(out,
			dword(m, fveKey, "RDVDenyWriteAccess", "1"),
			dword(m, fveKey, "RDVDenyCrossOrg", "0"),
			dword(m, fveKey, "RDVConfigureBDE", "1"),
			dword(m, fveKey, "RDVAllowBDE", "1"),
			dword(m, fveKey, "RDVDisableBDE", "0"))
	}
	if d.BlockExecute && d.RemovableStorage != agentproto.AccessBlock {
		out = append(out, dword(m, removableStorageKey+classRemovableDisk, "Deny_Execute", "1"))
	}
	for _, c := range []string{classWPD1, classWPD2} {
		deny(c, d.Phones, false)
	}
	deny(classOptical, d.Optical, true)
	if d.DisableAutorun {
		out = append(out, dword(m, explorerPolicyKey, "NoDriveTypeAutoRun", "255"), dword(m, explorerPolicyKey, "NoAutorun", "1"))
	}
	return out
}

// Desktop icon IDs below HideDesktopIcons\NewStartPanel.
var desktopIconIDs = []struct {
	id  string
	get func(agentproto.DesktopIcons) *bool
}{
	{"{20D04FE0-3AEA-1069-A2D8-08002B30309D}", func(i agentproto.DesktopIcons) *bool { return i.ThisPC }},
	{"{645FF040-5081-101B-9F08-00AA002F954E}", func(i agentproto.DesktopIcons) *bool { return i.RecycleBin }},
	{"{59031a47-3f72-44a7-89c5-5595fe6b30ee}", func(i agentproto.DesktopIcons) *bool { return i.UserFiles }},
	{"{F02C1A0D-BE21-4350-88B0-7367FC96EF3C}", func(i agentproto.DesktopIcons) *bool { return i.Network }},
	{"{5399E694-6CE5-4D6C-8FCE-1D8870FDCBA0}", func(i agentproto.DesktopIcons) *bool { return i.ControlPanel }},
}

const (
	explorerAdvancedKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced`
	personalizeKey      = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	searchKey           = `Software\Microsoft\Windows\CurrentVersion\Search`
	desktopIconsKey     = `Software\Microsoft\Windows\CurrentVersion\Explorer\HideDesktopIcons\NewStartPanel`
	copilotPolicyKey    = `Software\Policies\Microsoft\Windows\WindowsCopilot`
	windowsAIPolicyKey  = `Software\Policies\Microsoft\Windows\WindowsAI`
	widgetsPolicyKey    = `SOFTWARE\Policies\Microsoft\Dsh`
)

// workstationValues returns the registry values of a workstation
// configuration.
func workstationValues(w agentproto.WorkstationSettings) []agentproto.RegistryValue {
	var out []agentproto.RegistryValue
	u := agentproto.HiveUser
	switch w.Theme {
	case agentproto.ThemeLight, agentproto.ThemeDark:
		v := "1"
		if w.Theme == agentproto.ThemeDark {
			v = "0"
		}
		out = append(out, dword(u, personalizeKey, "AppsUseLightTheme", v), dword(u, personalizeKey, "SystemUsesLightTheme", v))
	}
	switch w.TaskbarAlign {
	case agentproto.TaskbarLeft:
		out = append(out, dword(u, explorerAdvancedKey, "TaskbarAl", "0"))
	case agentproto.TaskbarCenter:
		out = append(out, dword(u, explorerAdvancedKey, "TaskbarAl", "1"))
	}
	if mode, ok := map[string]string{agentproto.SearchHidden: "0", agentproto.SearchIcon: "1", agentproto.SearchBox: "2"}[w.Search]; ok {
		out = append(out, dword(u, searchKey, "SearchboxTaskbarMode", mode))
	}
	if w.HideTaskView {
		out = append(out, dword(u, explorerAdvancedKey, "ShowTaskViewButton", "0"))
	}
	if w.ShowExtensions {
		out = append(out, dword(u, explorerAdvancedKey, "HideFileExt", "0"))
	}
	if w.HideWidgets {
		out = append(out, dword(agentproto.HiveMachine, widgetsPolicyKey, "AllowNewsAndInterests", "0"))
	}
	if w.DisableCopilot {
		out = append(out, dword(u, copilotPolicyKey, "TurnOffWindowsCopilot", "1"), dword(u, windowsAIPolicyKey, "RemoveMicrosoftCopilotApp", "1"))
	}
	for _, ic := range desktopIconIDs {
		if show := ic.get(w.Icons); show != nil {
			v := "1"
			if *show {
				v = "0"
			}
			out = append(out, dword(u, desktopIconsKey, ic.id, v))
		}
	}
	return out
}

// Files FleetWarden writes for device control on Linux.
const (
	deviceModprobeFile = "/etc/modprobe.d/fleetwarden-devicecontrol.conf"
	deviceUdevFile     = "/etc/udev/rules.d/80-fleetwarden-devicecontrol.rules"
)

// deviceControlFiles returns the files of the device control configurations
// on Linux: path -> content. Blocked storage gets its kernel modules
// disabled; read-only USB storage is set read-only by udev when it appears,
// before the desktop mounts it.
func deviceControlFiles(items []agentproto.ConfigItem) map[string]string {
	var storage, optical string
	for _, it := range items {
		if it.Type != agentproto.ConfigDeviceControl || it.DeviceControl == nil {
			continue
		}
		// A later configuration wins, as everywhere else.
		storage, optical = it.DeviceControl.RemovableStorage, it.DeviceControl.Optical
	}
	var mods []string
	if storage == agentproto.AccessBlock {
		mods = append(mods, "usb_storage", "uas")
	}
	if optical == agentproto.AccessBlock {
		mods = append(mods, "sr_mod")
	}
	out := map[string]string{}
	if len(mods) > 0 {
		sort.Strings(mods)
		var b strings.Builder
		b.WriteString("# Managed by FleetWarden (device control). Changes are put back.\n")
		for _, m := range mods {
			b.WriteString("blacklist " + m + "\ninstall " + m + " /bin/false\n")
		}
		out[deviceModprobeFile] = b.String()
	}
	if storage == agentproto.AccessReadOnly {
		out[deviceUdevFile] = "# Managed by FleetWarden (device control). Changes are put back.\n" +
			`ACTION=="add|change", SUBSYSTEM=="block", ENV{ID_BUS}=="usb", RUN+="/usr/sbin/blockdev --setro $env{DEVNAME}"` + "\n"
	}
	return out
}

// SystemFiles is the system store kind of whole files (Linux): names are
// "file:<path>", values the content.
const SystemFiles = "files"

// applyFiles keeps the device control files on Linux.
func (a *Agent) applyFiles(be ConfigBackend, st *configState, items []agentproto.ConfigItem, res map[int64]*itemResult) {
	if configGOOS == "windows" {
		return
	}
	want := map[string]any{}
	var ids []int64
	for _, it := range items {
		if it.Type == agentproto.ConfigDeviceControl && it.DeviceControl != nil {
			ids = appendOnce(ids, it.ID)
			if it.DeviceControl.Phones != "" {
				res[it.ID].note("phones and cameras cannot be limited on Linux")
			}
		}
	}
	for path, content := range deviceControlFiles(items) {
		want["file:"+path] = content
	}
	if len(ids) > 0 && len(want) == 0 && len(st.Managed[SystemFiles]) == 0 {
		return
	}
	syncFor(st, SystemFiles, func() (PolicyStore, error) { return be.SystemStore(SystemFiles) }, want, ids, res, "device control settings")
}
