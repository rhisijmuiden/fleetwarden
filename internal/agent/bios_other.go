//go:build !windows

package agent

import (
	"context"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Linux reads and changes the BIOS through /sys/class/firmware-attributes
// in a later step; until then there is no management interface here.
func collectBIOS(ctx context.Context) (agentproto.BIOSReport, error) {
	return agentproto.BIOSReport{Settings: []agentproto.BIOSSetting{}}, nil
}

func runBIOSAction(ctx context.Context, act agentproto.BIOSAction) BIOSResult {
	return BIOSResult{Code: agentproto.BIOSCodeNoInterface, Message: "No supported BIOS management interface"}
}
