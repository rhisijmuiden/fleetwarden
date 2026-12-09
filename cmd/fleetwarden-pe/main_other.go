//go:build !windows

package main

import (
	"context"
	"fmt"
	"os"

	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
)

func platformRun(context.Context, osdproto.Config) int {
	fmt.Fprintln(os.Stderr, "fleetwarden-pe only runs in WinPE")
	return 1
}

func platformShell() int { return 1 }
