package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

func regMap(vals []agentproto.RegistryValue) map[string]string {
	out := map[string]string{}
	for _, v := range vals {
		out[v.Hive+`\`+v.Key+`\`+v.Name] = v.Value
	}
	return out
}

func TestDeviceControlValues(t *testing.T) {
	m := regMap(deviceControlValues(agentproto.DeviceControlSettings{RemovableStorage: agentproto.AccessBlock, Phones: agentproto.AccessReadOnly, Optical: agentproto.AccessBlock, DisableAutorun: true}))
	want := map[string]string{
		`HKLM\` + removableStorageKey + classRemovableDisk + `\Deny_Read`:    "1",
		`HKLM\` + removableStorageKey + classRemovableDisk + `\Deny_Write`:   "1",
		`HKLM\` + removableStorageKey + classRemovableDisk + `\Deny_Execute`: "1",
		`HKLM\` + usbStorServiceKey + `\Start`:                               "4",
		`HKLM\` + removableStorageKey + classWPD1 + `\Deny_Write`:            "1",
		`HKLM\` + removableStorageKey + classWPD2 + `\Deny_Write`:            "1",
		`HKLM\` + removableStorageKey + classOptical + `\Deny_Read`:          "1",
		`HKLM\` + explorerPolicyKey + `\NoDriveTypeAutoRun`:                  "255",
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q", k, m[k], v)
		}
	}
	if _, ok := m[`HKLM\`+removableStorageKey+classWPD1+`\Deny_Read`]; ok {
		t.Error("read-only phones must stay readable")
	}
	for k := range m {
		// Nothing outside storage classes: mice and keyboards keep working.
		if strings.Contains(k, "{4d36e96f") || strings.Contains(k, "{4d36e96b") || strings.Contains(k, "{745a17a0") {
			t.Errorf("touches an input device class: %s", k)
		}
	}

	enc := regMap(deviceControlValues(agentproto.DeviceControlSettings{RemovableStorage: agentproto.AccessEncrypted, BlockExecute: true}))
	if enc[`HKLM\`+fveKey+`\RDVDenyWriteAccess`] != "1" || enc[`HKLM\`+removableStorageKey+classRemovableDisk+`\Deny_Execute`] != "1" {
		t.Errorf("BitLocker To Go: %v", enc)
	}
	if _, ok := enc[`HKLM\`+removableStorageKey+classRemovableDisk+`\Deny_Write`]; ok {
		t.Error("encrypted mode must leave writing to BitLocker")
	}
	if _, ok := enc[`HKLM\`+usbStorServiceKey+`\Start`]; ok {
		t.Error("encrypted mode must keep the USB storage driver")
	}
	if len(deviceControlValues(agentproto.DeviceControlSettings{})) != 0 {
		t.Error("nothing configured must set nothing")
	}
	if v, ok := RegistryRestoreValue(usbStorServiceKey + `\\Start`); !ok || v != 3 {
		t.Errorf("USBSTOR start must be restored to 3: %v %v", v, ok)
	}
}

func TestWorkstationValues(t *testing.T) {
	yes, no := true, false
	m := regMap(workstationValues(agentproto.WorkstationSettings{Theme: agentproto.ThemeDark, TaskbarAlign: agentproto.TaskbarLeft, Search: agentproto.SearchIcon,
		HideTaskView: true, HideWidgets: true, DisableCopilot: true, ShowExtensions: true, Icons: agentproto.DesktopIcons{ThisPC: &yes, Network: &no}}))
	want := map[string]string{
		`HKCU\` + personalizeKey + `\AppsUseLightTheme`:                       "0",
		`HKCU\` + explorerAdvancedKey + `\TaskbarAl`:                          "0",
		`HKCU\` + searchKey + `\SearchboxTaskbarMode`:                         "1",
		`HKCU\` + explorerAdvancedKey + `\ShowTaskViewButton`:                 "0",
		`HKLM\` + widgetsPolicyKey + `\AllowNewsAndInterests`:                 "0",
		`HKCU\` + copilotPolicyKey + `\TurnOffWindowsCopilot`:                 "1",
		`HKCU\` + explorerAdvancedKey + `\HideFileExt`:                        "0",
		`HKCU\` + desktopIconsKey + `\{20D04FE0-3AEA-1069-A2D8-08002B30309D}`: "0",
		`HKCU\` + desktopIconsKey + `\{F02C1A0D-BE21-4350-88B0-7367FC96EF3C}`: "1",
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q", k, m[k], v)
		}
	}
	if len(m) != len(want)+2 { // SystemUsesLightTheme, RemoveMicrosoftCopilotApp
		t.Errorf("%d values: %v", len(m), m)
	}
}

func TestDeviceControlFiles(t *testing.T) {
	item := func(id int64, d agentproto.DeviceControlSettings) agentproto.ConfigItem {
		return agentproto.ConfigItem{ID: id, Type: agentproto.ConfigDeviceControl, DeviceControl: &d}
	}
	f := deviceControlFiles([]agentproto.ConfigItem{item(1, agentproto.DeviceControlSettings{RemovableStorage: agentproto.AccessReadOnly}),
		item(2, agentproto.DeviceControlSettings{RemovableStorage: agentproto.AccessBlock})})
	if !strings.Contains(f[deviceModprobeFile], "install uas /bin/false") || f[deviceUdevFile] != "" {
		t.Errorf("the later configuration must win: %v", f)
	}
	f = deviceControlFiles([]agentproto.ConfigItem{item(1, agentproto.DeviceControlSettings{RemovableStorage: agentproto.AccessReadOnly})})
	if f[deviceModprobeFile] != "" || !strings.Contains(f[deviceUdevFile], `ENV{ID_BUS}=="usb"`) {
		t.Errorf("read-only: %v", f)
	}
	if len(deviceControlFiles(nil)) != 0 {
		t.Error("no configuration, no files")
	}
}

func TestConfigBitLockerAndShortcuts(t *testing.T) {
	be := newFakeConfig()
	a := testConfigAgent(t, be)
	reported := make(chan struct{}, 4)
	a.Security = func(context.Context) (agentproto.SecurityReport, error) {
		reported <- struct{}{}
		return agentproto.SecurityReport{}, nil
	}
	pol := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{
		{ID: 1, Revision: 1, Type: agentproto.ConfigBitLocker, BitLocker: &agentproto.BitLockerSettings{EncryptOS: true, EncryptFixed: true, Method: agentproto.BitLockerXTS128, UsedSpaceOnly: true}},
		{ID: 2, Revision: 1, Type: agentproto.ConfigWorkstation, Workstation: &agentproto.WorkstationSettings{Shortcuts: []agentproto.Shortcut{
			{Name: "Intranet", Target: "https://intra.example"}}}},
	}}
	ctx := context.Background()
	a.applyConfig(ctx, pol, nil, nil)
	st := lastStatus(t, a)
	for id := int64(1); id <= 2; id++ {
		if s := itemState(st, id); s.State != "applied" {
			t.Errorf("item %d: %+v", id, s)
		}
	}
	if v, _ := be.get("system:bitlocker", BitLockerOS); v != `{"method":"XtsAes128","usedSpaceOnly":true}` {
		t.Errorf("os: %q", v)
	}
	if _, ok := be.get("system:bitlocker", BitLockerFixed); !ok {
		t.Error("fixed drives not managed")
	}
	if v, _ := be.get("HKLM:", fveKey+`\\EncryptionMethodWithXtsOs`); !strings.Contains(v, `"Value":"6"`) {
		t.Errorf("method policy: %q", v)
	}
	if v, _ := be.get("system:shortcuts", "shortcut:intranet"); !strings.Contains(v, "intra.example") {
		t.Errorf("shortcut: %q", v)
	}
	select {
	case <-reported:
	case <-time.After(5 * time.Second):
		t.Error("no security report after turning BitLocker on")
	}

	// Applying again changes nothing, so no extra report.
	a.applyConfig(ctx, pol, nil, nil)
	select {
	case <-reported:
		t.Error("report without a change")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestURLShortcut(t *testing.T) {
	got := URLShortcut(agentproto.Shortcut{Name: "Intranet", Target: "https://intra.example", Icon: `C:\icons\i.ico`})
	want := "[InternetShortcut]\r\nURL=https://intra.example\r\nIconFile=C:\\icons\\i.ico\r\nIconIndex=0\r\n[FleetWarden]\r\nManaged=1\r\n"
	if got != want {
		t.Errorf("got %q", got)
	}
	if !IsWebShortcut("HTTPS://x") || IsWebShortcut(`C:\x.exe`) {
		t.Error("IsWebShortcut")
	}
}
