//go:build windows

package agent

import (
	"context"
	"testing"

	"golang.org/x/sys/windows/registry"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// TestConfigWindowsDeviceControl applies a device control configuration to a
// test key below HKCU, then removes it: the USB storage driver start type
// goes back to 3 instead of being deleted.
func TestConfigWindowsDeviceControl(t *testing.T) {
	root := `Software\FleetWardenTestDC`
	t.Cleanup(func() { _ = deleteKeyTree(registry.CURRENT_USER, root) })
	_ = deleteKeyTree(registry.CURRENT_USER, root)
	be := NewWindowsTestConfigBackend(root, t.TempDir())
	a := testConfigAgent(t, be)
	machine := root + `\Policies\Machine\`
	pol := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{
		{ID: 1, Revision: 1, Type: agentproto.ConfigDeviceControl, DeviceControl: &agentproto.DeviceControlSettings{
			RemovableStorage: agentproto.AccessBlock, Phones: agentproto.AccessReadOnly, DisableAutorun: true}},
		{ID: 2, Revision: 1, Type: agentproto.ConfigWorkstation, Workstation: &agentproto.WorkstationSettings{HideWidgets: true}},
	}}
	ctx := context.Background()
	a.applyConfig(ctx, pol, be.Users(), nil)
	for _, it := range lastStatus(t, a).Items {
		if it.State != agentproto.ConfigApplied {
			t.Errorf("item %d: %+v", it.ID, it)
		}
	}
	get := func(key, name string) (uint64, bool) {
		k, err := registry.OpenKey(registry.CURRENT_USER, machine+key, registry.READ)
		if err != nil {
			return 0, false
		}
		defer k.Close()
		v, _, err := k.GetIntegerValue(name)
		return v, err == nil
	}
	for _, c := range []struct {
		key, name string
		want      uint64
	}{
		{removableStorageKey + classRemovableDisk, "Deny_Read", 1},
		{removableStorageKey + classWPD1, "Deny_Write", 1},
		{usbStorServiceKey, "Start", 4},
		{explorerPolicyKey, "NoAutorun", 1},
		{widgetsPolicyKey, "AllowNewsAndInterests", 0},
	} {
		if v, ok := get(c.key, c.name); !ok || v != c.want {
			t.Errorf(`%s\%s = %d (%v), want %d`, c.key, c.name, v, ok, c.want)
		}
	}

	a.applyConfig(ctx, agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{}}, be.Users(), nil)
	if v, ok := get(usbStorServiceKey, "Start"); !ok || v != 3 {
		t.Errorf("USBSTOR Start after removal = %d (%v), want 3", v, ok)
	}
	if _, ok := get(removableStorageKey+classRemovableDisk, "Deny_Read"); ok {
		t.Error("Deny_Read still set after removal")
	}
}
