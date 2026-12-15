//go:build !windows

package agent

import (
	"context"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// The Autopilot hardware hash exists on Windows only.
func collectAutopilot(context.Context) agentproto.AutopilotInfo {
	return agentproto.AutopilotInfo{Error: "only available on Windows"}
}
