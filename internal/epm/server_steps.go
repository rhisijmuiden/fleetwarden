package epm

import (
	"encoding/json"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Steps of the Windows Server module: only for policies that target servers.

func init() {
	Register(Step{Key: "serverHardening", Label: "Server hardening", Module: ModuleServer, Platforms: windows, Kinds: []string{KindServer}, Order: 22,
		Compile: compileServerHardening})
}

// ServerHardening is the answers of the server hardening step: protocol
// settings that Microsoft's security baselines for Windows Server set.
type ServerHardening struct {
	SMBSigning        bool `json:"smbSigning,omitempty"`        // SMB signing required, server and client
	NTLMv2Only        bool `json:"ntlmv2Only,omitempty"`        // only NTLMv2, refuse LM and NTLM; no LM hashes
	RestrictAnonymous bool `json:"restrictAnonymous,omitempty"` // no anonymous listing of accounts and shares
	LegacyTLSOff      bool `json:"legacyTlsOff,omitempty"`      // SSL 3.0, TLS 1.0 and 1.1 off (needs a restart)
	RDPNLA            bool `json:"rdpNla,omitempty"`            // Remote Desktop only with Network Level Authentication over TLS
	SpoolerOff        bool `json:"spoolerOff,omitempty"`        // Print Spooler disabled (servers that do not share printers)
}

const (
	lsaKey      = `SYSTEM\CurrentControlSet\Control\Lsa`
	lanmanSrv   = `SYSTEM\CurrentControlSet\Services\LanmanServer\Parameters`
	lanmanWks   = `SYSTEM\CurrentControlSet\Services\LanmanWorkstation\Parameters`
	schannelKey = `SYSTEM\CurrentControlSet\Control\SecurityProviders\SCHANNEL\Protocols\`
	rdpPolKey   = `SOFTWARE\Policies\Microsoft\Windows NT\Terminal Services`
)

// ServerHardeningValues returns the registry values of a hardening step.
func ServerHardeningValues(h ServerHardening) []agentproto.RegistryValue {
	var v []agentproto.RegistryValue
	if h.SMBSigning {
		v = append(v, regDWord(lanmanSrv, "RequireSecuritySignature", 1), regDWord(lanmanSrv, "EnableSecuritySignature", 1),
			regDWord(lanmanWks, "RequireSecuritySignature", 1), regDWord(lanmanWks, "EnableSecuritySignature", 1))
	}
	if h.NTLMv2Only {
		v = append(v, regDWord(lsaKey, "LmCompatibilityLevel", 5), regDWord(lsaKey, "NoLMHash", 1))
	}
	if h.RestrictAnonymous {
		v = append(v, regDWord(lsaKey, "RestrictAnonymous", 1), regDWord(lsaKey, "RestrictAnonymousSAM", 1),
			regDWord(lsaKey, "EveryoneIncludesAnonymous", 0), regDWord(lanmanSrv, "RestrictNullSessAccess", 1))
	}
	if h.LegacyTLSOff {
		for _, proto := range []string{"SSL 3.0", "TLS 1.0", "TLS 1.1"} {
			for _, side := range []string{"Server", "Client"} {
				key := schannelKey + proto + `\` + side
				v = append(v, regDWord(key, "Enabled", 0), regDWord(key, "DisabledByDefault", 1))
			}
		}
	}
	if h.RDPNLA {
		v = append(v, regDWord(rdpPolKey, "UserAuthentication", 1), regDWord(rdpPolKey, "SecurityLayer", 2), regDWord(rdpPolKey, "MinEncryptionLevel", 3))
	}
	if h.SpoolerOff {
		v = append(v, regDWord(`SYSTEM\CurrentControlSet\Services\Spooler`, "Start", 4))
	}
	return v
}

func compileServerHardening(_ string, raw json.RawMessage) ([]Output, error) {
	var h ServerHardening
	if err := decode(raw, &h); err != nil {
		return nil, err
	}
	values := ServerHardeningValues(h)
	if len(values) == 0 {
		return nil, invalid("choose at least one setting")
	}
	return []Output{{Type: agentproto.ConfigRegistry, Settings: agentproto.RegistrySettings{Values: values}}}, nil
}
