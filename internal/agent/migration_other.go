//go:build !windows

package agent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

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

// migrationRealPath is the path of the restore's profile folder with all
// links resolved.
func migrationRealPath(p string) (string, error) {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	return filepath.Abs(r)
}

// fdPath is where an open file is (Linux); "" when that cannot be known.
func fdPath(f *os.File) string {
	p, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
	if err != nil {
		return ""
	}
	return p
}

// leadsTo reports whether p, links resolved, is want.
func leadsTo(p, want string) bool {
	r, err := filepath.EvalSymlinks(p)
	return err == nil && r == want
}

// migrationCreate opens a restored file for writing, empty, and checks that
// it is the file at want (no link in the path). Restores run on Windows
// only; this keeps the platform-neutral code testable.
func migrationCreate(p, want string) (*os.File, error) {
	created := true
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if errors.Is(err, fs.ErrExist) {
		created = false
		f, err = os.OpenFile(p, os.O_WRONLY|syscall.O_NOFOLLOW, 0)
	}
	if err != nil {
		return nil, err
	}
	if got := fdPath(f); got != "" && got != want {
		f.Close()
		if created {
			_ = os.Remove(got)
		}
		return nil, &fs.PathError{Op: "open", Path: p, Err: errUnsafeDest}
	}
	if err := f.Truncate(0); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// migrationRemove removes the entry at p (a link itself, not its target)
// when its folder leads to the folder of want.
func migrationRemove(p, want string) error {
	if !leadsTo(filepath.Dir(p), filepath.Dir(want)) {
		return &fs.PathError{Op: "remove", Path: p, Err: errUnsafeDest}
	}
	return os.Remove(p)
}

// migrationSetInfo sets the time (when not zero) of the entry at p when p
// leads to want. Attributes are Windows only.
func migrationSetInfo(p, want string, mtime time.Time, _ uint32) error {
	if !leadsTo(p, want) {
		return &fs.PathError{Op: "chtimes", Path: p, Err: errUnsafeDest}
	}
	if mtime.IsZero() {
		return nil
	}
	return os.Chtimes(p, mtime, mtime)
}

// migrationCheckDir checks that a folder the restore made is at want.
func migrationCheckDir(p, want string) error {
	if !leadsTo(p, want) {
		return &fs.PathError{Op: "mkdir", Path: p, Err: errUnsafeDest}
	}
	return nil
}
