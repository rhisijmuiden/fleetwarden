package agent

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// The Linux side of device management: /sys/class/firmware-attributes,
// served by the dell-wmi-sysman (Dell), thinklmi (Lenovo) and hp-bioscfg
// (HP) kernel drivers. Each BIOS setting is a directory under attributes/
// with current_value (writable), possible_values and type; the passwords
// are under attributes/authentication/<name>/ with role, is_enabled,
// current_password and new_password (both write only).

// firmwareAttrRoot is where the kernel publishes the BIOS (tests change it).
var firmwareAttrRoot = "/sys/class/firmware-attributes"

var sysfsDrivers = []struct{ dir, vendor string }{
	{"dell-wmi-sysman", "dell"},
	{"thinklmi", "lenovo"},
	{"hp-bioscfg", "hp"},
}

// sysfsBIOS is the firmware-attributes directory of one driver.
type sysfsBIOS struct {
	dir    string // .../<driver>/attributes
	vendor string
}

func findSysfsBIOS() (sysfsBIOS, bool) {
	for _, d := range sysfsDrivers {
		dir := filepath.Join(firmwareAttrRoot, d.dir, "attributes")
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return sysfsBIOS{dir: dir, vendor: d.vendor}, true
		}
	}
	return sysfsBIOS{}, false
}

func readAttr(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// authDir returns the authentication directory with a role, or "".
func (b sysfsBIOS) authDir(role string) string {
	entries, err := os.ReadDir(filepath.Join(b.dir, "authentication"))
	if err != nil {
		return ""
	}
	for _, e := range entries {
		p := filepath.Join(b.dir, "authentication", e.Name())
		if readAttr(filepath.Join(p, "role")) == role {
			return p
		}
	}
	return ""
}

func collectSysfsBIOS() (agentproto.BIOSReport, bool) {
	b, ok := findSysfsBIOS()
	if !ok {
		return agentproto.BIOSReport{}, false
	}
	rep := agentproto.BIOSReport{Vendor: b.vendor, Interface: agentproto.BIOSInterfaceSysfs, Settings: []agentproto.BIOSSetting{},
		// thinklmi, like Lenovo's WMI, cannot set a first supervisor password.
		CanSetFirst: b.vendor != "lenovo"}
	if a := b.authDir("bios-admin"); a != "" {
		set := readAttr(filepath.Join(a, "is_enabled")) == "1"
		rep.AdminPassword = &set
		rep.PasswordMinLength, _ = strconv.Atoi(readAttr(filepath.Join(a, "min_password_length")))
		rep.PasswordMaxLength, _ = strconv.Atoi(readAttr(filepath.Join(a, "max_password_length")))
	} else {
		rep.Errors = append(rep.Errors, "no BIOS administrator password entry")
	}
	if p := b.authDir("power-on"); p != "" {
		set := readAttr(filepath.Join(p, "is_enabled")) == "1"
		rep.PowerOnPassword = &set
	}
	rep.PendingReboot = readAttr(filepath.Join(b.dir, "pending_reboot")) == "1"
	entries, err := os.ReadDir(b.dir)
	if err != nil {
		rep.Errors = append(rep.Errors, err.Error())
		return rep, true
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "authentication" {
			continue
		}
		p := filepath.Join(b.dir, e.Name())
		cur := filepath.Join(p, "current_value")
		info, err := os.Stat(cur)
		if err != nil {
			continue
		}
		st := agentproto.BIOSSetting{Name: e.Name(), Value: readAttr(cur), ReadOnly: info.Mode().Perm()&0o222 == 0}
		if pv := readAttr(filepath.Join(p, "possible_values")); pv != "" {
			for _, o := range strings.Split(pv, ";") {
				if o = strings.TrimSpace(o); o != "" {
					st.Options = append(st.Options, o)
				}
			}
		}
		rep.Settings = append(rep.Settings, st)
	}
	return rep, true
}

// sysfsCode maps a write error to a BIOS action code.
func sysfsCode(err error) string {
	switch {
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return agentproto.BIOSCodeAccessDenied
	case errors.Is(err, syscall.EINVAL):
		return agentproto.BIOSCodeInvalidValue
	case errors.Is(err, syscall.EBUSY):
		return agentproto.BIOSCodeBusy
	case errors.Is(err, fs.ErrNotExist):
		return agentproto.BIOSCodeUnknownName
	case errors.Is(err, syscall.EOPNOTSUPP):
		return agentproto.BIOSCodeNotSupported
	}
	return ""
}

// writeAttr writes a value to a sysfs file. An empty value is written as
// a newline: the kernel never sees a write of nothing.
func writeAttr(path, value string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(value + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// runSysfsBIOS changes the administrator password or settings through
// firmware-attributes. The password written to current_password is
// cleared again afterwards, so it does not stay in the kernel.
func runSysfsBIOS(act agentproto.BIOSAction) BIOSResult {
	b, ok := findSysfsBIOS()
	if !ok {
		return BIOSResult{Code: agentproto.BIOSCodeNoInterface, Message: "No supported BIOS management interface"}
	}
	admin := b.authDir("bios-admin")
	if admin == "" {
		return BIOSResult{Code: agentproto.BIOSCodeNotSupported, Message: "no BIOS administrator password entry"}
	}
	enabled := readAttr(filepath.Join(admin, "is_enabled")) == "1"
	if act.Current != "" {
		if err := writeAttr(filepath.Join(admin, "current_password"), act.Current); err != nil {
			return BIOSResult{Code: sysfsCode(err), Message: scrubSecrets("current password: "+err.Error(), act.Current)}
		}
		defer writeAttr(filepath.Join(admin, "current_password"), "")
	}
	switch act.Action {
	case agentproto.BIOSSetPassword, agentproto.BIOSClearPassword:
		if !enabled && act.Action == agentproto.BIOSSetPassword && b.vendor == "lenovo" {
			return BIOSResult{Code: agentproto.BIOSCodeFirstPassword, Message: "Lenovo does not allow setting the first supervisor password from the operating system"}
		}
		if err := writeAttr(filepath.Join(admin, "new_password"), act.New); err != nil {
			code := sysfsCode(err)
			if code == agentproto.BIOSCodeInvalidValue {
				code = agentproto.BIOSCodeInvalid
			}
			return BIOSResult{Code: code, Message: scrubSecrets("new password: "+err.Error(), act.Current, act.New)}
		}
		if act.New == "" {
			return BIOSResult{OK: true, Message: "BIOS password removed"}
		}
		msg := "BIOS password changed"
		if b.vendor == "lenovo" {
			msg += "; Lenovo applies it at the next restart"
		}
		return BIOSResult{OK: true, Message: msg}
	case agentproto.BIOSSetSettings:
		var results []agentproto.BIOSSettingResult
		for _, st := range act.Settings {
			r := agentproto.BIOSSettingResult{Name: st.Name}
			// The name is checked (no path separators), but stay inside.
			p := filepath.Join(b.dir, st.Name, "current_value")
			if strings.ContainsAny(st.Name, `/\`) || strings.Contains(st.Name, "..") || filepath.Dir(filepath.Dir(p)) != b.dir ||
				st.Name == "authentication" {
				r.Code, r.Message = agentproto.BIOSCodeUnknownName, "invalid setting name"
			} else if err := writeAttr(p, st.Value); err != nil {
				r.Code, r.Message = sysfsCode(err), scrubSecrets(err.Error(), act.Current)
			} else {
				r.OK, r.Message = true, "changed"
			}
			results = append(results, r)
		}
		return settingsOutcome(results)
	}
	return BIOSResult{Message: "unknown action " + act.Action}
}
