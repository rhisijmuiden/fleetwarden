// Command fleetwarden-pe is the FleetWarden OS deployment client. It runs in
// WinPE from a FleetWarden boot medium (winpeshl.ini starts it) and installs
// Windows from the plan the server gives. See docs/osdeploy.md.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
	"github.com/rhisijmuiden/fleetwarden/internal/version"
)

func main() {
	cfgPath := flag.String("config", osdproto.ConfigPath, "boot medium configuration")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.Version)
		return
	}
	os.Exit(run(*cfgPath))
}

func run(cfgPath string) int {
	raw, err := os.ReadFile(cfgPath)
	var cfg osdproto.Config
	if err == nil {
		err = json.Unmarshal(raw, &cfg)
	}
	if err != nil || cfg.Server == "" || cfg.BootKey == "" {
		fmt.Fprintf(os.Stderr, "FleetWarden: cannot read %s: %v\n", cfgPath, err)
		return platformShell()
	}
	return platformRun(context.Background(), cfg)
}
