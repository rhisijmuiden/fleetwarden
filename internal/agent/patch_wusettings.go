package agent

// The registry values behind the Windows Update takeover settings. Working
// them out is plain Go so it is tested on every platform; patch_windows.go
// applies them, remembers the values they replaced and puts those back when
// a setting goes off.

import (
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

const (
	wuPolicyPath = `SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate`
	wuAUPath     = wuPolicyPath + `\AU`
	// The keys Settings > Windows Update itself uses for "Pause updates".
	wuUXSettingsPath = `SOFTWARE\Microsoft\WindowsUpdate\UX\Settings`
	// Intune (MDM) writes its update policies here.
	wuMDMPath = `SOFTWARE\Microsoft\PolicyManager\current\device\Update`
	// wuPauseLayout is the time format of the pause values.
	wuPauseLayout = "2006-01-02T15:04:05Z"
)

// wuRegValue is one value under HKEY_LOCAL_MACHINE.
type wuRegValue struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	IsStr  bool   `json:"isStr,omitempty"`
	Str    string `json:"str,omitempty"`
	DWord  uint32 `json:"dword,omitempty"`
	Delete bool   `json:"delete,omitempty"` // the value must be gone
}

func (v wuRegValue) id() string { return v.Key + `\` + v.Name }

func wuDWord(key, name string, n uint32) wuRegValue {
	return wuRegValue{Key: key, Name: name, DWord: n}
}
func wuStr(key, name, s string) wuRegValue {
	return wuRegValue{Key: key, Name: name, IsStr: true, Str: s}
}
func wuGone(key, name string) wuRegValue { return wuRegValue{Key: key, Name: name, Delete: true} }

// wuDeferralValues are the Windows Update for Business policies that hold
// updates back; overriding conflicts removes them.
var wuDeferralValues = []string{"DeferQualityUpdates", "DeferQualityUpdatesPeriodInDays", "DeferFeatureUpdates",
	"DeferFeatureUpdatesPeriodInDays", "PauseQualityUpdates", "PauseFeatureUpdates", "PauseQualityUpdatesStartTime",
	"PauseFeatureUpdatesStartTime", "BranchReadinessLevel"}

// wuSettingValues lists the values the settings in cfg need.
func wuSettingValues(cfg agentproto.PatchConfig, now time.Time) []wuRegValue {
	var out []wuRegValue
	if cfg.Managed {
		if cfg.HideCheckForUpdates {
			out = append(out, wuDWord(wuPolicyPath, "SetDisableUXWUAccess", 1))
		}
		if cfg.PinVersion != "" {
			product := cfg.PinProduct
			if product == "" {
				product = "Windows 11"
			}
			out = append(out, wuDWord(wuPolicyPath, "TargetReleaseVersion", 1),
				wuStr(wuPolicyPath, "ProductVersion", product),
				wuStr(wuPolicyPath, "TargetReleaseVersionInfo", cfg.PinVersion))
		}
		if cfg.OverrideConflicts {
			out = append(out, wuDWord(wuAUPath, "UseWUServer", 0))
			for _, n := range wuDeferralValues {
				out = append(out, wuGone(wuPolicyPath, n))
			}
		}
	}
	if now.Before(cfg.PausedUntil) {
		// The emergency stop also pauses Windows' own updates, for devices
		// FleetWarden does not take over. The start is fixed so the values do
		// not change on every pass.
		until := cfg.PausedUntil.UTC()
		start := until.AddDate(0, 0, -7).Format(wuPauseLayout)
		end := until.Format(wuPauseLayout)
		out = append(out, wuStr(wuUXSettingsPath, "PauseUpdatesExpiryTime", end),
			wuStr(wuUXSettingsPath, "PauseQualityUpdatesStartTime", start),
			wuStr(wuUXSettingsPath, "PauseQualityUpdatesEndTime", end),
			wuStr(wuUXSettingsPath, "PauseFeatureUpdatesStartTime", start),
			wuStr(wuUXSettingsPath, "PauseFeatureUpdatesEndTime", end))
	}
	return out
}

// wuSaved is the value FleetWarden replaced.
type wuSaved struct {
	Exists bool   `json:"exists"`
	IsStr  bool   `json:"isStr,omitempty"`
	Str    string `json:"str,omitempty"`
	DWord  uint32 `json:"dword,omitempty"`
}

// wuRegistry is the part of the registry the settings touch; a fake in tests.
type wuRegistry interface {
	Get(key, name string) wuSaved
	Set(v wuRegValue) error
	Restore(key, name string, old wuSaved) error
}

// applyWUSettings sets the wanted values and restores the ones that are no
// longer wanted. owned maps each changed value to what it replaced; it is
// updated in place and persisted by the caller.
func applyWUSettings(reg wuRegistry, owned map[string]wuOwned, want []wuRegValue) error {
	var firstErr error
	keep := map[string]bool{}
	for _, v := range want {
		keep[v.id()] = true
	}
	for id, o := range owned {
		if keep[id] {
			continue
		}
		if err := reg.Restore(o.Key, o.Name, o.Old); err != nil && firstErr == nil {
			firstErr = err
			continue
		}
		delete(owned, id)
	}
	for _, v := range want {
		if _, ok := owned[v.id()]; !ok {
			owned[v.id()] = wuOwned{Key: v.Key, Name: v.Name, Old: reg.Get(v.Key, v.Name)}
		}
		if err := reg.Set(v); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// wuOwned is one value FleetWarden changed.
type wuOwned struct {
	Key  string  `json:"key"`
	Name string  `json:"name"`
	Old  wuSaved `json:"old"`
}

// wuConflicts names what else manages Windows Update, from the values found.
func wuConflicts(reg wuRegistry, mdmPolicies bool) []string {
	var out []string
	if reg.Get(wuAUPath, "UseWUServer").DWord == 1 && reg.Get(wuPolicyPath, "WUServer").Str != "" {
		out = append(out, agentproto.ConflictWSUS)
	}
	if mdmPolicies {
		out = append(out, agentproto.ConflictIntune)
	}
	for _, n := range wuDeferralValues {
		if v := reg.Get(wuPolicyPath, n); v.Exists && (v.IsStr || v.DWord != 0) {
			out = append(out, agentproto.ConflictDeferral)
			break
		}
	}
	if reg.Get(wuAUPath, "AUOptions").Exists && reg.Get(wuAUPath, "NoAutoUpdate").DWord != 1 {
		out = append(out, agentproto.ConflictNoAuto)
	}
	return out
}
