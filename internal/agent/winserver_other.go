//go:build !windows

package agent

import (
	"context"
	"errors"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

var errNotWindowsServer = errors.New("roles and features need Windows Server")

func collectServer(context.Context) (agentproto.ServerReport, error) {
	return agentproto.ServerReport{}, errNotWindowsServer
}

func runServerAction(context.Context, agentproto.ServerAction) (bool, string, error) {
	return false, "", errNotWindowsServer
}
