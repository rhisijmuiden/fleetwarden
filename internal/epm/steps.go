package epm

import (
	"encoding/json"
	"slices"
	"strconv"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// The built-in steps.

var (
	windows     = []string{"windows"}
	windowsLinx = []string{"windows", "linux"}
)

func init() {
	Register(Step{Key: "deviceControl", Label: "Device control", Module: ModuleEndpoint, Platforms: windowsLinx, Order: 10, Compile: compileDeviceControl})
	Register(Step{Key: "securityBaseline", Label: "Security baseline", Module: ModuleSecurity, Platforms: windows, Order: 20, Compile: compileSecurityBaseline})
	Register(Step{Key: "bitlocker", Label: "BitLocker", Module: ModuleSecurity, Platforms: windows, Order: 25, Compile: passThrough[agentproto.BitLockerSettings](agentproto.ConfigBitLocker)})
	Register(Step{Key: "workstation", Label: "Desktop", Labels: map[string]string{"look": "Desktop look"}, Module: ModuleEndpoint, Platforms: windows, Order: 30, Compile: compileWorkstation})
	Register(Step{Key: "power", Label: "Power", Module: ModuleEndpoint, Platforms: windows, Order: 40, Compile: passThrough[agentproto.PowerSettings](agentproto.ConfigPower)})
	Register(Step{Key: "browser", Label: "Browser", Module: ModuleBrowsers, Platforms: windowsLinx, Order: 50, Compile: passThrough[agentproto.BrowserPolicy](agentproto.ConfigBrowser)})
	Register(Step{Key: "drives", Label: "Network drives", Module: ModuleEndpoint, Platforms: windows, Order: 60, Compile: passThrough[agentproto.DriveSettings](agentproto.ConfigDrives)})
	Register(Step{Key: "printers", Label: "Printers", Module: ModuleEndpoint, Platforms: windows, Order: 70, Compile: passThrough[agentproto.PrinterSettings](agentproto.ConfigPrinters)})
	Register(Step{Key: "admins", Label: "Local administrators", Module: ModuleEndpoint, Platforms: windows, Order: 80, Compile: passThrough[agentproto.AdminSettings](agentproto.ConfigAdmins)})
}

// passThrough is a step whose answers are the settings of one configuration
// type; the server validates them.
func passThrough[T any](typ string) func(string, json.RawMessage) ([]Output, error) {
	return func(_ string, raw json.RawMessage) ([]Output, error) {
		var v T
		if err := decode(raw, &v); err != nil {
			return nil, err
		}
		return []Output{{Type: typ, Settings: v}}, nil
	}
}

func compileDeviceControl(platform string, raw json.RawMessage) ([]Output, error) {
	var d agentproto.DeviceControlSettings
	if err := decode(raw, &d); err != nil {
		return nil, err
	}
	levels := agentproto.DeviceAccessLevels[platform]
	check := func(kind, v string) error {
		if v == "" {
			return nil
		}
		if !slices.Contains(levels[kind], v) {
			return invalid("%s cannot be %q on %s", kind, v, platform)
		}
		return nil
	}
	for kind, v := range map[string]string{"removableStorage": d.RemovableStorage, "phones": d.Phones, "optical": d.Optical} {
		if err := check(kind, v); err != nil {
			return nil, err
		}
	}
	if platform != "windows" {
		d.BlockExecute, d.DisableAutorun = false, false
	}
	if d == (agentproto.DeviceControlSettings{}) {
		return nil, invalid("choose at least one restriction")
	}
	return []Output{{Type: agentproto.ConfigDeviceControl, Settings: d}}, nil
}

// SecurityBaseline is the answers of the security baseline step: Windows
// security settings as policies, so users cannot turn them off.
type SecurityBaseline struct {
	DefenderRealtime bool `json:"defenderRealtime,omitempty"` // real-time protection always on
	PUAProtection    bool `json:"puaProtection,omitempty"`    // block potentially unwanted apps
	CloudProtection  bool `json:"cloudProtection,omitempty"`  // cloud-delivered protection and sample submission
	SmartScreen      bool `json:"smartScreen,omitempty"`      // SmartScreen for apps and files
	FirewallOn       bool `json:"firewallOn,omitempty"`       // firewall on for every network profile
	DisableLLMNR     bool `json:"disableLlmnr,omitempty"`     // no multicast name resolution (LLMNR)
	DisableSMB1      bool `json:"disableSmb1,omitempty"`      // SMBv1 server off
}

const (
	defenderKey  = `SOFTWARE\Policies\Microsoft\Windows Defender`
	firewallKey  = `SOFTWARE\Policies\Microsoft\WindowsFirewall\`
	systemPolKey = `SOFTWARE\Policies\Microsoft\Windows\System`
)

func regDWord(key, name string, v int) agentproto.RegistryValue {
	return agentproto.RegistryValue{Hive: agentproto.HiveMachine, Key: key, Name: name, Type: agentproto.RegDWord, Value: strconv.Itoa(v)}
}

// SecurityBaselineValues returns the registry values of a baseline.
func SecurityBaselineValues(b SecurityBaseline) []agentproto.RegistryValue {
	var v []agentproto.RegistryValue
	if b.DefenderRealtime {
		v = append(v, regDWord(defenderKey, "DisableAntiSpyware", 0),
			regDWord(defenderKey+`\Real-Time Protection`, "DisableRealtimeMonitoring", 0),
			regDWord(defenderKey+`\Real-Time Protection`, "DisableBehaviorMonitoring", 0),
			regDWord(defenderKey+`\Real-Time Protection`, "DisableOnAccessProtection", 0))
	}
	if b.PUAProtection {
		v = append(v, regDWord(defenderKey, "PUAProtection", 1))
	}
	if b.CloudProtection {
		v = append(v, regDWord(defenderKey+`\Spynet`, "SpynetReporting", 2), regDWord(defenderKey+`\Spynet`, "SubmitSamplesConsent", 1))
	}
	if b.SmartScreen {
		v = append(v, regDWord(systemPolKey, "EnableSmartScreen", 1),
			agentproto.RegistryValue{Hive: agentproto.HiveMachine, Key: systemPolKey, Name: "ShellSmartScreenLevel", Type: agentproto.RegString, Value: "Warn"})
	}
	if b.FirewallOn {
		for _, p := range []string{"DomainProfile", "StandardProfile", "PublicProfile"} {
			v = append(v, regDWord(firewallKey+p, "EnableFirewall", 1))
		}
	}
	if b.DisableLLMNR {
		v = append(v, regDWord(`SOFTWARE\Policies\Microsoft\Windows NT\DNSClient`, "EnableMulticast", 0))
	}
	if b.DisableSMB1 {
		v = append(v, regDWord(`SYSTEM\CurrentControlSet\Services\LanmanServer\Parameters`, "SMB1", 0))
	}
	return v
}

func compileSecurityBaseline(_ string, raw json.RawMessage) ([]Output, error) {
	var b SecurityBaseline
	if err := decode(raw, &b); err != nil {
		return nil, err
	}
	values := SecurityBaselineValues(b)
	if len(values) == 0 {
		return nil, invalid("choose at least one setting")
	}
	return []Output{{Type: agentproto.ConfigRegistry, Settings: agentproto.RegistrySettings{Values: values}}}, nil
}

// Workstation is the answers of the standard workstation step.
type Workstation struct {
	agentproto.DesktopSettings
	Look agentproto.WorkstationSettings `json:"look"`
}

func compileWorkstation(_ string, raw json.RawMessage) ([]Output, error) {
	var w Workstation
	if err := decode(raw, &w); err != nil {
		return nil, err
	}
	var out []Output
	if w.DesktopSettings != (agentproto.DesktopSettings{}) {
		out = append(out, Output{Type: agentproto.ConfigDesktop, Settings: w.DesktopSettings})
	}
	if lookSet(w.Look) {
		out = append(out, Output{Part: "look", Type: agentproto.ConfigWorkstation, Settings: w.Look})
	}
	if len(out) == 0 {
		return nil, invalid("choose at least one setting")
	}
	return out, nil
}

func lookSet(w agentproto.WorkstationSettings) bool {
	raw, _ := json.Marshal(w)
	return string(raw) != "{}"
}
