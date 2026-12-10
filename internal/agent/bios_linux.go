//go:build linux

package agent

import (
	"context"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Linux reads and changes the BIOS through /sys/class/firmware-attributes
// (kernel drivers dell-wmi-sysman, thinklmi and hp-bioscfg).
func collectBIOS(ctx context.Context) (agentproto.BIOSReport, error) {
	rep, ok := collectSysfsBIOS()
	if !ok {
		return agentproto.BIOSReport{Settings: []agentproto.BIOSSetting{}}, nil
	}
	return rep, nil
}

func runBIOSAction(ctx context.Context, act agentproto.BIOSAction) BIOSResult {
	return runSysfsBIOS(act)
}
