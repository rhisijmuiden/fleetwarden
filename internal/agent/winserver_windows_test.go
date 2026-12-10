//go:build windows

package agent

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// The GitHub windows-latest runner is a Windows Server, so these run the
// real Get-WindowsFeature and Install-WindowsFeature.

func stateOf(t *testing.T, name string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	rep, err := collectServer(ctx)
	if err != nil {
		t.Skipf("not a Windows Server: %v", err)
	}
	if len(rep.Errors) > 0 {
		t.Fatalf("errors: %v", rep.Errors)
	}
	if len(rep.Features) < 50 {
		t.Fatalf("only %d features", len(rep.Features))
	}
	i := slices.IndexFunc(rep.Features, func(f agentproto.ServerFeature) bool { return f.Name == name })
	if i < 0 {
		t.Fatalf("%s not listed", name)
	}
	return rep.Features[i].State
}

func TestWinServerCollect(t *testing.T) {
	if s := stateOf(t, "Web-Server"); s == "" {
		t.Fatal("no state")
	}
}

func TestWinServerInstallRemove(t *testing.T) {
	const name = "Telnet-Client"
	if stateOf(t, name) == "installed" {
		t.Skip(name + " is already installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	restart, msg, err := runServerAction(ctx, agentproto.ServerAction{Action: agentproto.ServerInstallFeatures, Names: []string{name}})
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	t.Logf("install: %s (restart %v)", msg, restart)
	if s := stateOf(t, name); s != "installed" {
		t.Fatalf("after install: %s", s)
	}
	if _, msg, err = runServerAction(ctx, agentproto.ServerAction{Action: agentproto.ServerRemoveFeatures, Names: []string{name}}); err != nil {
		t.Fatalf("remove: %v", err)
	}
	t.Logf("remove: %s", msg)
	if s := stateOf(t, name); s == "installed" {
		t.Fatalf("still installed")
	}
	// A feature that does not exist is an error, not a success.
	if _, _, err := runServerAction(ctx, agentproto.ServerAction{Action: agentproto.ServerInstallFeatures, Names: []string{"No-Such-Feature-FW"}}); err == nil {
		t.Error("unknown feature installed")
	}
}
