//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
	"github.com/rhisijmuiden/fleetwarden/internal/peclient"
	"github.com/rhisijmuiden/fleetwarden/internal/version"
)

const updatedEnv = "FW_PE_UPDATED"

func platformRun(ctx context.Context, cfg osdproto.Config) int {
	peclient.EnableVT()
	exe, _ := os.Executable()
	base := filepath.Dir(exe)
	logf, _ := os.OpenFile(filepath.Join(os.TempDir(), "fleetwarden-pe.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	lang := cfg.Language
	if lang == "" {
		lang = "nl"
	}
	ui := peclient.NewConsole(os.Stdin, os.Stdout, lang, cfg.Accent)
	ui.Shell = cfg.AllowShell
	sys := &peclient.WinPE{DriverDir: filepath.Join(base, "drivers"), Work: os.TempDir(), Log: logf}
	cl := peclient.NewClient(cfg)
	r := &peclient.Runner{Cfg: cfg, Client: cl, Sys: sys, UI: ui, SelfUpdate: func(ctx context.Context, sha string) error {
		return selfUpdate(ctx, cl, exe, sha)
	}}
	err := r.Run(ctx)
	if err != nil && !errors.Is(err, peclient.ErrCanceled) {
		fmt.Fprintf(os.Stdout, "\n  %v\n", err)
	}
	_ = sys.Reboot()
	return 0
}

// selfUpdate runs the server's client instead of the one on the medium when
// they differ, so an old stick keeps working after a server update. The new
// client runs once (FW_PE_UPDATED) and this process exits with its code.
func selfUpdate(ctx context.Context, cl *peclient.Client, exe, sha string) error {
	if os.Getenv(updatedEnv) != "" {
		return nil
	}
	cur, err := peclient.FileSHA256(exe)
	if err != nil || strings.EqualFold(cur, sha) {
		return err
	}
	dst := filepath.Join(os.TempDir(), "fleetwarden-pe-"+version.Version+"-new.exe")
	os.Remove(dst)
	if err := cl.Download(ctx, osdproto.File{Name: "fleetwarden-pe.exe", URL: osdproto.PathFiles + "client.exe", SHA256: sha}, dst, nil); err != nil {
		return err
	}
	cmd := exec.Command(dst, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), updatedEnv+"=1")
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			os.Exit(ee.ExitCode())
		}
		return err
	}
	os.Exit(0)
	return nil
}

func platformShell() int {
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	_ = cmd.Run()
	return 1
}
