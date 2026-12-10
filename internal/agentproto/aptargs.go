package agentproto

import (
	"regexp"
	"strings"
)

// safeAptFlags are the extra apt-get options an administrator may give for
// an apt install or uninstall. Anything else is refused: options such as
// -o/--option, -c/--config-file or Dpkg::Pre-Invoke let a caller run any
// command as root on the device.
var safeAptFlags = map[string]bool{
	"-y": true, "--yes": true, "--assume-yes": true, "-q": true, "-qq": true, "--quiet": true,
	"--purge": true, "--auto-remove": true, "--autoremove": true,
	"--no-install-recommends": true, "--install-recommends": true,
	"--no-install-suggests": true, "--install-suggests": true,
	"--reinstall": true, "--allow-downgrades": true, "--only-upgrade": true, "--no-upgrade": true,
	"-f": true, "--fix-broken": true, "-m": true, "--fix-missing": true,
	"--allow-change-held-packages": true,
}

var aptReleaseRE = regexp.MustCompile(`^--target-release=[A-Za-z0-9][A-Za-z0-9.+~_-]{0,63}$`)

// AptArgs splits extra apt-get options and keeps only the allowed ones.
// ok is false when anything was dropped.
func AptArgs(s string) (args []string, ok bool) {
	ok = true
	for _, f := range strings.Fields(s) {
		if safeAptFlags[f] || aptReleaseRE.MatchString(f) {
			args = append(args, f)
		} else {
			ok = false
		}
	}
	return args, ok
}
