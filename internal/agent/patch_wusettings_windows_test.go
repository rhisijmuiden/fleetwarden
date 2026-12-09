//go:build windows

package agent

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// TestWUATakeoverSettings applies the takeover settings on a real Windows
// machine and checks that turning them off puts everything back.
func TestWUATakeoverSettings(t *testing.T) {
	reg := winReg{}
	before := map[string]wuSaved{}
	all := wuSettingValues(agentproto.PatchConfig{Managed: true, HideCheckForUpdates: true, PinVersion: "24H2",
		OverrideConflicts: true, PausedUntil: time.Now().Add(time.Hour)}, time.Now())
	for _, v := range all {
		before[v.id()] = reg.Get(v.Key, v.Name)
	}
	muBefore := muRegistered(t)

	cfg := agentproto.PatchConfig{Managed: true, HideCheckForUpdates: true, PinVersion: "24H2", MicrosoftUpdate: true,
		PausedUntil: time.Now().Add(time.Hour)}
	if err := (wuaBackend{}).Configure(cfg); err != nil {
		t.Fatalf("configure: %v", err)
	}
	if v := reg.Get(wuPolicyPath, "SetDisableUXWUAccess"); v.DWord != 1 {
		t.Errorf("SetDisableUXWUAccess = %+v", v)
	}
	if v := reg.Get(wuPolicyPath, "TargetReleaseVersionInfo"); v.Str != "24H2" {
		t.Errorf("TargetReleaseVersionInfo = %+v", v)
	}
	if v := reg.Get(wuUXSettingsPath, "PauseUpdatesExpiryTime"); v.Str == "" {
		t.Errorf("PauseUpdatesExpiryTime = %+v", v)
	}
	if !muRegistered(t) {
		t.Errorf("Microsoft Update not registered")
	} else if src := wuaSource(true); src != "microsoft-update" && src != "wsus" {
		t.Errorf("source = %q", src)
	}

	if err := (wuaBackend{}).Configure(agentproto.PatchConfig{}); err != nil {
		t.Fatalf("release: %v", err)
	}
	for _, v := range all {
		if got := reg.Get(v.Key, v.Name); got != before[v.id()] {
			t.Errorf("%s after release = %+v, want %+v", v.id(), got, before[v.id()])
		}
	}
	if muRegistered(t) != muBefore {
		t.Errorf("Microsoft Update registration not restored (was %v)", muBefore)
	}

	build, version := windowsBuild()
	t.Logf("build %s, version %q, conflicts %v", build, version, wuConflicts(reg, mdmUpdatePolicies()))
	if !regexp.MustCompile(`^10\.0\.\d{5}(\.\d+)?$`).MatchString(build) {
		t.Errorf("build = %q", build)
	}
}

func muRegistered(t *testing.T) bool {
	t.Helper()
	var on bool
	err := withCOM(context.Background(), func() error {
		sm, err := createDispatch("Microsoft.Update.ServiceManager")
		if err != nil {
			return err
		}
		defer sm.Release()
		on = microsoftUpdateRegistered(sm)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return on
}
