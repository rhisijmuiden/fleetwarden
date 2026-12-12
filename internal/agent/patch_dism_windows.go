//go:build windows

package agent

// Installing update packages with DISM: Microsoft's offline scan catalog
// lacks the file data of bundled updates (cumulative updates of Windows and
// .NET), so Windows Update can't take their files from the server cache
// (CopyToCache answers 0x80248007). For devices without internet the agent
// then adds the cached packages itself with DISM.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// dismTimeout bounds one package; a cumulative update can take long.
const dismTimeout = 90 * time.Minute

// DISM exit codes that mean success.
const (
	dismRebootRequired = 3010
	dismRebootStarted  = 1641
)

// errNotAPackage: DISM does not see an installable package in the file
// (metadata such as the servicing component database of a .NET update).
var errNotAPackage = errors.New("not an update package")

func dismPath() string {
	return filepath.Join(os.Getenv("SystemRoot"), `System32\dism.exe`)
}

// dismAddPackage adds one .cab or .msu package to the running Windows.
func dismAddPackage(ctx context.Context, pkg string) (reboot bool, out string, err error) {
	ctx, cancel := context.WithTimeout(ctx, dismTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, dismPath(), "/Online", "/Add-Package", "/PackagePath:"+pkg, "/Quiet", "/NoRestart", "/English")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	b, err := cmd.CombinedOutput()
	out = strings.TrimSpace(string(b))
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		switch code := ee.ExitCode(); code {
		case dismRebootRequired, dismRebootStarted:
			return true, out, nil
		case 0x800f081e: // CBS_E_NOT_APPLICABLE
			return false, out, fmt.Errorf("%w: not applicable to this Windows", errNotAPackage)
		case 0x800f0805, 0x80070057, 0x800f082f: // invalid package / parameter
			return false, out, fmt.Errorf("%w (%#x)", errNotAPackage, uint32(code))
		default:
			return false, out, fmt.Errorf("dism exit %#x: %s", uint32(code), lastLine(out))
		}
	}
	return false, out, err
}
