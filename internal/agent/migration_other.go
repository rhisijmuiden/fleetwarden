//go:build !windows

package agent

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Profile migration is Windows only. The walk and stream code still runs
// here (tests); these are the platform parts.

var errMigrationWindowsOnly = errors.New("profile migration works only on Windows")

type otherMigration struct{}

func platformMigration() migrationPlatform { return otherMigration{} }

func (otherMigration) Profiles(context.Context) ([]agentproto.MigrationProfile, error) {
	return nil, errors.New("unsupported: profile migration works only on Windows")
}

func (otherMigration) Snapshot(context.Context, string) (string, func(), error) {
	return "", nil, errMigrationWindowsOnly
}

func (otherMigration) PrepareRestore(context.Context, agentproto.MigrationRestore) (restoreTarget, string, error) {
	return restoreTarget{}, "", errMigrationWindowsOnly
}

func (otherMigration) FinishRestore(context.Context, restoreTarget) error { return nil }

// migrationAttrs has no Windows attributes to give here.
func migrationAttrs(fs.FileInfo) uint32 { return 0 }

// migrationIsLink reports a symbolic link or other non-regular entry.
func migrationIsLink(fi fs.FileInfo) bool { return fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 }

// migrationKind: folders and regular files; links and devices are left out.
func migrationKind(_ string, fi fs.FileInfo) migKind {
	switch {
	case migrationIsLink(fi):
		return migKindSkip
	case fi.IsDir():
		return migKindDir
	case fi.Mode().IsRegular():
		return migKindFile
	}
	return migKindSkip
}

func migrationSetAttrs(string, uint32) error { return nil }

var migrationCapturePrivileges, migrationRestorePrivileges []string

// withMigrationPrivileges just runs f: there are no privileges to enable.
func withMigrationPrivileges(_ []string, f func() error) error { return f() }

func migrationOpener(string, bool) func(string) (migFile, error) {
	return func(p string) (migFile, error) { return os.Open(p) }
}

func migrationCreate(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
}
