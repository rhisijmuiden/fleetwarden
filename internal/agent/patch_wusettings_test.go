package agent

import (
	"slices"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

type fakeWUReg map[string]wuSaved

func (f fakeWUReg) Get(key, name string) wuSaved { return f[key+`\`+name] }
func (f fakeWUReg) Set(v wuRegValue) error {
	if v.Delete {
		delete(f, v.id())
	} else {
		f[v.id()] = wuSaved{Exists: true, IsStr: v.IsStr, Str: v.Str, DWord: v.DWord}
	}
	return nil
}
func (f fakeWUReg) Restore(key, name string, old wuSaved) error {
	if !old.Exists {
		delete(f, key+`\`+name)
	} else {
		f[key+`\`+name] = old
	}
	return nil
}

func TestWUSettingValues(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	if v := wuSettingValues(agentproto.PatchConfig{HideCheckForUpdates: true, PinVersion: "24H2"}, now); len(v) != 0 {
		t.Fatalf("unmanaged device got %v", v)
	}
	v := wuSettingValues(agentproto.PatchConfig{Managed: true, HideCheckForUpdates: true, PinVersion: "24H2"}, now)
	got := map[string]wuRegValue{}
	for _, x := range v {
		got[x.id()] = x
	}
	if got[wuPolicyPath+`\SetDisableUXWUAccess`].DWord != 1 || got[wuPolicyPath+`\TargetReleaseVersionInfo`].Str != "24H2" ||
		got[wuPolicyPath+`\ProductVersion`].Str != "Windows 11" {
		t.Fatalf("values %v", v)
	}
	// The emergency stop applies to unmanaged devices too, until it ends.
	until := now.Add(7 * 24 * time.Hour)
	p := wuSettingValues(agentproto.PatchConfig{PausedUntil: until}, now)
	if len(p) != 5 || p[0].Str != until.Format(wuPauseLayout) {
		t.Fatalf("pause %v", p)
	}
	if p := wuSettingValues(agentproto.PatchConfig{PausedUntil: until}, until.Add(time.Second)); len(p) != 0 {
		t.Fatalf("ended pause %v", p)
	}
}

func TestApplyWUSettingsRestores(t *testing.T) {
	reg := fakeWUReg{
		wuAUPath + `\UseWUServer`:             {Exists: true, DWord: 1},
		wuPolicyPath + `\WUServer`:            {Exists: true, IsStr: true, Str: "http://wsus:8530"},
		wuPolicyPath + `\DeferQualityUpdates`: {Exists: true, DWord: 1},
	}
	if c := wuConflicts(reg, true); !slices.Equal(c, []string{agentproto.ConflictWSUS, agentproto.ConflictIntune, agentproto.ConflictDeferral}) {
		t.Fatalf("conflicts %v", c)
	}
	owned := map[string]wuOwned{}
	cfg := agentproto.PatchConfig{Managed: true, OverrideConflicts: true, HideCheckForUpdates: true}
	if err := applyWUSettings(reg, owned, wuSettingValues(cfg, time.Now())); err != nil {
		t.Fatal(err)
	}
	if c := wuConflicts(reg, false); len(c) != 0 {
		t.Fatalf("conflicts after override %v", c)
	}
	// Applying twice keeps the first saved values.
	if err := applyWUSettings(reg, owned, wuSettingValues(cfg, time.Now())); err != nil {
		t.Fatal(err)
	}
	if owned[wuAUPath+`\UseWUServer`].Old.DWord != 1 {
		t.Fatalf("saved %v", owned[wuAUPath+`\UseWUServer`])
	}
	// Off again: everything is as it was.
	if err := applyWUSettings(reg, owned, nil); err != nil {
		t.Fatal(err)
	}
	if len(owned) != 0 || reg.Get(wuAUPath, "UseWUServer").DWord != 1 || !reg.Get(wuPolicyPath, "DeferQualityUpdates").Exists ||
		reg.Get(wuPolicyPath, "SetDisableUXWUAccess").Exists {
		t.Fatalf("not restored: %v owned %v", reg, owned)
	}
}
