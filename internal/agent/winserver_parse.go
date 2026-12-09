package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Parsing and script building for Windows Server, kept apart from the
// Windows-only code so they are tested everywhere.

type psServer struct {
	Errors   []string `json:"errors"`
	Pending  []string `json:"pending"`
	Features []struct {
		Name    string `json:"name"`
		Display string `json:"display"`
		Type    string `json:"type"`
		Parent  string `json:"parent"`
		Depth   int    `json:"depth"`
		State   string `json:"state"`
	} `json:"features"`
}

func parseServerReport(out []byte) (agentproto.ServerReport, error) {
	var ps psServer
	if err := json.Unmarshal(out, &ps); err != nil {
		return agentproto.ServerReport{}, fmt.Errorf("server status: %w", err)
	}
	rep := agentproto.ServerReport{Errors: ps.Errors, PendingReasons: ps.Pending, PendingReboot: len(ps.Pending) > 0,
		Features: make([]agentproto.ServerFeature, 0, len(ps.Features))}
	for _, f := range ps.Features {
		rep.Features = append(rep.Features, agentproto.ServerFeature{Name: f.Name, DisplayName: f.Display, Type: featureType(f.Type),
			Parent: f.Parent, Depth: f.Depth, State: featureState(f.State)})
	}
	return rep, nil
}

func featureType(t string) string {
	switch strings.ToLower(strings.ReplaceAll(t, " ", "")) {
	case "role":
		return "role"
	case "roleservice":
		return "role-service"
	}
	return "feature"
}

func featureState(s string) string {
	switch strings.ToLower(s) {
	case "installed":
		return "installed"
	case "installpending":
		return "install-pending"
	case "uninstallpending":
		return "uninstall-pending"
	case "removed":
		return "removed"
	}
	return "available"
}

// serverActionScript builds the Install- or Uninstall-WindowsFeature call.
// The names were checked with ValidFeatureName, so quoting them is safe.
func serverActionScript(act agentproto.ServerAction) string {
	names := make([]string, len(act.Names))
	for i, n := range act.Names {
		names[i] = "'" + n + "'"
	}
	cmd := "Install-WindowsFeature"
	if act.Action == agentproto.ServerRemoveFeatures {
		cmd = "Uninstall-WindowsFeature"
	}
	args := " -Name " + strings.Join(names, ",")
	if act.ManagementTools {
		args += " -IncludeManagementTools"
	}
	if act.Restart {
		args += " -Restart"
	}
	return `$ErrorActionPreference='Stop'
$o=try {
  Import-Module ServerManager
  $x=` + cmd + args + ` -WarningAction SilentlyContinue
  [pscustomobject]@{ success=[bool]$x.Success; restart=[string]$x.RestartNeeded; exit=[string]$x.ExitCode
    changed=@($x.FeatureResult | ForEach-Object { [string]$_.Name }) }
} catch { [pscustomobject]@{ success=$false; error=$_.Exception.Message } }
$o | ConvertTo-Json -Compress`
}
