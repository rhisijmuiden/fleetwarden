//go:build !windows && !linux

package agent

import (
	"context"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Other platforms have no BIOS management interface.
func collectBIOS(ctx context.Context) (agentproto.BIOSReport, error) {
	return agentproto.BIOSReport{Settings: []agentproto.BIOSSetting{}}, nil
}

func runBIOSAction(ctx context.Context, act agentproto.BIOSAction) BIOSResult {
	return BIOSResult{Code: agentproto.BIOSCodeNoInterface, Message: "No supported BIOS management interface"}
}
