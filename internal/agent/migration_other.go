//go:build !windows

package agent

import (
	"context"
	"errors"
	"io/fs"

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

func migrationSetAttrs(string, uint32) error { return nil }
