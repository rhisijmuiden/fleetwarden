package agent

// Policy ownership (Intune part 3). The server names in the agent config the
// policy areas Microsoft Intune enforces on this device (IntuneOwned, only
// for MDM-enrolled devices). The agent then pauses its own enforcement of
// those areas: it neither sets nor removes their settings, so the values
// FleetWarden set stay until Intune changes them, and it keeps reporting.
// intuneOwns is the one check every enforcement asks.

import (
	"slices"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// defenderPolicyKey is where the Defender settings of FleetWarden's
// configurations go (HKLM), see internal/epm.
const defenderPolicyKey = `software\policies\microsoft\windows defender`

// intuneOwns reports whether Intune enforces a policy area on this device.
// Never while the module intune is off.
func (a *Agent) intuneOwns(area string) bool {
	c := a.modules.Load()
	return c != nil && a.intuneOn() && slices.Contains(c.IntuneOwned, area)
}

// intuneOwnedSet returns the owned areas as a set (empty: none).
func (a *Agent) intuneOwnedSet() map[string]bool {
	out := map[string]bool{}
	for _, area := range agentproto.IntuneAreas {
		if a.intuneOwns(area) {
			out[area] = true
		}
	}
	return out
}

// configTypeArea is the policy area of a configuration type. Registry
// values under the Defender policy key are split off per value
// (isDefenderValue).
func configTypeArea(typ string) string {
	switch typ {
	case agentproto.ConfigBrowser:
		return agentproto.AreaBrowsers
	case agentproto.ConfigBitLocker:
		return agentproto.AreaBitLocker
	case agentproto.ConfigFirewall:
		return agentproto.AreaFirewall
	}
	return agentproto.AreaConfigurations
}

func isDefenderValue(v agentproto.RegistryValue) bool {
	if v.Hive == agentproto.HiveUser {
		return false
	}
	k := strings.ToLower(strings.TrimLeft(v.Key, `\`))
	return k == defenderPolicyKey || strings.HasPrefix(k, defenderPolicyKey+`\`)
}

// intuneSplit is what splitIntuneOwned returns.
type intuneSplit struct {
	items []agentproto.ConfigItem // what the agent still applies
	// paused maps a configuration left out whole to its area; partial a
	// registry configuration of which only the Defender values are left out.
	paused, partial map[int64]string
	// keepRegistry holds "hive|name" of the registry values of paused
	// settings: the registry store forgets them instead of removing them.
	keepRegistry map[string]bool
}

// splitIntuneOwned leaves out the configurations, and the Defender values of
// registry configurations, of the areas Intune owns.
func splitIntuneOwned(items []agentproto.ConfigItem, owned map[string]bool) intuneSplit {
	out := intuneSplit{paused: map[int64]string{}, partial: map[int64]string{}, keepRegistry: map[string]bool{}}
	if len(owned) == 0 {
		out.items = items
		return out
	}
	keepValues := func(vs []agentproto.RegistryValue) {
		for _, v := range vs {
			out.keepRegistry[v.Hive+"|"+regName(v)] = true
		}
	}
	for _, it := range items {
		if area := configTypeArea(it.Type); owned[area] {
			out.paused[it.ID] = area
			values, _ := itemRegistryValues(it)
			keepValues(values)
			continue
		}
		if it.Type == agentproto.ConfigRegistry && it.Registry != nil && owned[agentproto.AreaDefender] {
			var keep, drop []agentproto.RegistryValue
			for _, v := range it.Registry.Values {
				if isDefenderValue(v) {
					drop = append(drop, v)
				} else {
					keep = append(keep, v)
				}
			}
			if len(drop) > 0 {
				keepValues(drop)
				if len(keep) == 0 {
					out.paused[it.ID] = agentproto.AreaDefender
					continue
				}
				reg := *it.Registry
				reg.Values = keep
				it.Registry = &reg
				out.partial[it.ID] = agentproto.AreaDefender
			}
		}
		out.items = append(out.items, it)
	}
	return out
}

// storePaused reports whether the configuration store key belongs to an
// area Intune owns. The registry stores are never paused whole: they hold
// values of several areas (see intuneSplit.keepRegistry).
func storePaused(key string, owned map[string]bool) bool {
	switch {
	case len(owned) == 0:
		return false
	case strings.HasPrefix(key, "registry:") || key == keepKey:
		return false
	case strings.HasPrefix(key, "browser"):
		return owned[agentproto.AreaBrowsers]
	case key == SystemBitLocker:
		return owned[agentproto.AreaBitLocker]
	case key == SystemFirewall:
		return owned[agentproto.AreaFirewall]
	}
	return owned[agentproto.AreaConfigurations]
}

// enforcedAreas lists the areas FleetWarden configures on this device,
// whether or not they are paused: the configurations and, with a patch
// policy, Windows Update.
func enforcedAreas(items []agentproto.ConfigItem, patchManaged bool) []string {
	has := map[string]bool{agentproto.AreaWindowsUpdate: patchManaged}
	for _, it := range items {
		if it.Type == agentproto.ConfigRegistry && it.Registry != nil {
			for _, v := range it.Registry.Values {
				if isDefenderValue(v) {
					has[agentproto.AreaDefender] = true
				} else {
					has[agentproto.AreaConfigurations] = true
				}
			}
			continue
		}
		has[configTypeArea(it.Type)] = true
	}
	var out []string
	for _, area := range agentproto.IntuneAreas {
		if has[area] {
			out = append(out, area)
		}
	}
	return out
}

// intuneAreaLabel names an area in a status message.
func intuneAreaLabel(area string) string {
	switch area {
	case agentproto.AreaWindowsUpdate:
		return "Windows Update"
	case agentproto.AreaBitLocker:
		return "BitLocker"
	case agentproto.AreaDefender:
		return "Microsoft Defender"
	case agentproto.AreaFirewall:
		return "the firewall"
	case agentproto.AreaBrowsers:
		return "browser policies"
	}
	return "configurations"
}

// intunePausedNote is the status message of a paused configuration.
func intunePausedNote(area string) string {
	return "paused: Microsoft Intune manages " + intuneAreaLabel(area) + " on this device"
}
