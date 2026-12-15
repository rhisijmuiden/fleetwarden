// Package osdeploy builds what an OS deployment needs on the server side:
// the unattend.xml and setup scripts of a plan, boot media (ISO and ZIP) from
// a Windows ISO's WinPE, and the editions of an install image. The heavy
// lifting is done by wimlib (wimtools), xorriso and 7-Zip.
package osdeploy

import (
	"bytes"
	"crypto/rand"
	"encoding/xml"
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
)

// Unattend holds what goes into unattend.xml.
type Unattend struct {
	ComputerName   string
	TimeZone       string
	UILanguage     string // en-US
	UserLocale     string // nl-NL; also the system locale
	InputLocale    string // 0409:00020409
	Organization   string
	ProductKey     string
	JoinDomain     bool
	Workgroup      string
	Domain         string
	DomainOU       string
	DomainUser     string // user or DOMAIN\user or user@domain
	DomainPassword string
	AdminUser      string
	AdminPassword  string
	// Server is set for Windows Server editions: their setup also asks for
	// the built-in Administrator password, which gets the same password.
	Server bool
	// InstallCommand runs as SYSTEM in the specialize pass; it installs the agent.
	InstallCommand string
	// AutopilotHandover hands the PC to Windows Autopilot (Intune part 3):
	// OOBE is not skipped and no local account is made, so Autopilot runs
	// in OOBE; the agent is still installed in the specialize pass.
	AutopilotHandover bool
}

var (
	localeRe = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z]{2,4}){1,2}$`)
	inputRe  = regexp.MustCompile(`^[0-9a-fA-F]{4}:[0-9a-fA-F]{8}(;[0-9a-fA-F]{4}:[0-9a-fA-F]{8})*$|^[a-z]{2,3}-[A-Z]{2}$`)
	tzRe     = regexp.MustCompile(`^[A-Za-z0-9 ().+\-]{2,80}$`)
	keyRe    = regexp.MustCompile(`^[A-Z0-9]{5}(-[A-Z0-9]{5}){4}$`)
	userRe   = regexp.MustCompile(`^[A-Za-z0-9 ._\-]{1,20}$`)
	domainRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,62})(\.[A-Za-z0-9]([A-Za-z0-9-]{0,62}))*$`)
)

// ValidLocale reports whether v looks like a language tag such as en-US.
func ValidLocale(v string) bool { return localeRe.MatchString(v) }

// ValidInputLocale reports whether v is an input locale list such as
// 0409:00020409 or a language tag.
func ValidInputLocale(v string) bool { return inputRe.MatchString(v) }

// ValidTimeZone reports whether v looks like a Windows time zone name.
func ValidTimeZone(v string) bool { return tzRe.MatchString(v) }

// ValidProductKey reports whether v is a 25-character product key.
func ValidProductKey(v string) bool { return keyRe.MatchString(v) }

// ValidLocalUser reports whether v is a valid local account name.
func ValidLocalUser(v string) bool {
	return userRe.MatchString(v) && !strings.EqualFold(v, "administrator") && !strings.EqualFold(v, "guest")
}

// ValidDomain reports whether v is a DNS or NetBIOS domain name.
func ValidDomain(v string) bool { return len(v) <= 253 && domainRe.MatchString(v) }

// Validate checks the values before they go into the XML.
func (u Unattend) Validate() error {
	switch {
	case !osdproto.ValidHostname(u.ComputerName):
		return fmt.Errorf("invalid computer name %q", u.ComputerName)
	case !ValidTimeZone(u.TimeZone):
		return fmt.Errorf("invalid time zone %q", u.TimeZone)
	case !ValidLocale(u.UILanguage) || !ValidLocale(u.UserLocale):
		return fmt.Errorf("invalid language")
	case !ValidInputLocale(u.InputLocale):
		return fmt.Errorf("invalid keyboard layout %q", u.InputLocale)
	case u.ProductKey != "" && !ValidProductKey(u.ProductKey):
		return fmt.Errorf("invalid product key")
	case !u.AutopilotHandover && (!ValidLocalUser(u.AdminUser) || u.AdminPassword == ""):
		return fmt.Errorf("invalid local administrator")
	case u.AutopilotHandover && u.JoinDomain:
		return fmt.Errorf("a hand-over to Autopilot cannot join a domain")
	case u.JoinDomain && (!ValidDomain(u.Domain) || u.DomainUser == "" || u.DomainPassword == ""):
		return fmt.Errorf("the domain join needs a domain, user and password")
	case !u.JoinDomain && u.Workgroup != "" && !ValidDomain(u.Workgroup):
		return fmt.Errorf("invalid workgroup %q", u.Workgroup)
	}
	return nil
}

// XML renders unattend.xml. Text goes through encoding/xml, so no value can
// break out of its element.
func (u Unattend) XML() (string, error) {
	if err := u.Validate(); err != nil {
		return "", err
	}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	b.WriteString(`<unattend xmlns="urn:schemas-microsoft-com:unattend" xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State">` + "\n")

	// specialize
	b.WriteString(`  <settings pass="specialize">` + "\n")
	comp(&b, "Microsoft-Windows-Shell-Setup", func() {
		el(&b, 6, "ComputerName", u.ComputerName)
		if u.ProductKey != "" {
			el(&b, 6, "ProductKey", u.ProductKey)
		}
		if u.Organization != "" {
			el(&b, 6, "RegisteredOrganization", u.Organization)
		}
		el(&b, 6, "TimeZone", u.TimeZone)
	})
	comp(&b, "Microsoft-Windows-UnattendedJoin", func() {
		b.WriteString("      <Identification>\n")
		if u.JoinDomain {
			dom, user := splitDomainUser(u.DomainUser, u.Domain)
			b.WriteString("        <Credentials>\n")
			el(&b, 10, "Domain", dom)
			el(&b, 10, "Password", u.DomainPassword)
			el(&b, 10, "Username", user)
			b.WriteString("        </Credentials>\n")
			el(&b, 8, "JoinDomain", u.Domain)
			if u.DomainOU != "" {
				el(&b, 8, "MachineObjectOU", u.DomainOU)
			}
		} else {
			wg := u.Workgroup
			if wg == "" {
				wg = "WORKGROUP"
			}
			el(&b, 8, "JoinWorkgroup", wg)
		}
		b.WriteString("      </Identification>\n")
	})
	international(&b, u)
	if u.InstallCommand != "" {
		comp(&b, "Microsoft-Windows-Deployment", func() {
			b.WriteString("      <RunSynchronous>\n")
			b.WriteString(`        <RunSynchronousCommand wcm:action="add">` + "\n")
			el(&b, 10, "Description", "Install the FleetWarden agent")
			el(&b, 10, "Order", "1")
			el(&b, 10, "Path", u.InstallCommand)
			b.WriteString("        </RunSynchronousCommand>\n")
			b.WriteString("      </RunSynchronous>\n")
		})
	}
	b.WriteString("  </settings>\n")

	// oobeSystem
	b.WriteString(`  <settings pass="oobeSystem">` + "\n")
	international(&b, u)
	if u.AutopilotHandover {
		// OOBE runs as usual, so Windows Autopilot takes over there.
		b.WriteString("  </settings>\n</unattend>\n")
		return b.String(), nil
	}
	comp(&b, "Microsoft-Windows-Shell-Setup", func() {
		b.WriteString("      <OOBE>\n")
		el(&b, 8, "HideEULAPage", "true")
		el(&b, 8, "HideLocalAccountScreen", "true")
		el(&b, 8, "HideOEMRegistrationScreen", "true")
		el(&b, 8, "HideOnlineAccountScreens", "true")
		el(&b, 8, "HideWirelessSetupInOOBE", "true")
		el(&b, 8, "ProtectYourPC", "3")
		b.WriteString("      </OOBE>\n")
		el(&b, 6, "TimeZone", u.TimeZone)
		b.WriteString("      <UserAccounts>\n")
		if u.Server {
			b.WriteString("        <AdministratorPassword>\n")
			el(&b, 10, "Value", u.AdminPassword)
			el(&b, 10, "PlainText", "true")
			b.WriteString("        </AdministratorPassword>\n")
		}
		b.WriteString("        <LocalAccounts>\n")
		b.WriteString(`          <LocalAccount wcm:action="add">` + "\n")
		b.WriteString("            <Password>\n")
		el(&b, 14, "Value", u.AdminPassword)
		el(&b, 14, "PlainText", "true")
		b.WriteString("            </Password>\n")
		el(&b, 12, "Description", agentproto.OSDAdminComment)
		el(&b, 12, "DisplayName", u.AdminUser)
		el(&b, 12, "Group", "Administrators")
		el(&b, 12, "Name", u.AdminUser)
		b.WriteString("          </LocalAccount>\n        </LocalAccounts>\n      </UserAccounts>\n")
	})
	b.WriteString("  </settings>\n</unattend>\n")
	return b.String(), nil
}

func international(b *bytes.Buffer, u Unattend) {
	comp(b, "Microsoft-Windows-International-Core", func() {
		el(b, 6, "InputLocale", u.InputLocale)
		el(b, 6, "SystemLocale", u.UserLocale)
		el(b, 6, "UILanguage", u.UILanguage)
		el(b, 6, "UserLocale", u.UserLocale)
	})
}

func comp(b *bytes.Buffer, name string, body func()) {
	fmt.Fprintf(b, `    <component name="%s" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">`+"\n", name)
	body()
	b.WriteString("    </component>\n")
}

func el(b *bytes.Buffer, indent int, name, value string) {
	b.WriteString(strings.Repeat(" ", indent))
	b.WriteString("<" + name + ">")
	_ = xml.EscapeText(b, []byte(value))
	b.WriteString("</" + name + ">\n")
}

// splitDomainUser turns DOMAIN\user, user@domain or user into the domain and
// user name the Credentials element wants.
func splitDomainUser(v, domain string) (string, string) {
	if d, u, ok := strings.Cut(v, `\`); ok {
		return d, u
	}
	if u, d, ok := strings.Cut(v, "@"); ok {
		return d, u
	}
	return domain, v
}

// ---- scripts ----

// No & or %: in a cmd script & starts a new command and %VAR% expands.
var safeScriptArg = regexp.MustCompile(`^[A-Za-z0-9:/._\-?=\[\]@]+$`)

// InstallScriptName is the agent install script in Windows\Setup\Scripts.
const InstallScriptName = "fleetwarden-install.cmd"

// AgentMSIName is the agent installer the client puts next to the script.
const AgentMSIName = "fleetwarden-agent.msi"

// InstallScript returns fleetwarden-install.cmd. It runs in the specialize
// pass and again from SetupComplete.cmd with the argument "cleanup"; the
// second run installs the agent only if the first did not, then removes the
// installer, the token and the answer file.
func InstallScript(server, token string) (string, error) {
	if !safeScriptArg.MatchString(server) || !safeScriptArg.MatchString(token) {
		return "", fmt.Errorf("unsafe server address or token")
	}
	lines := []string{
		"@echo off",
		"rem FleetWarden OS deployment: installs the FleetWarden agent.",
		`set FWDIR=%WINDIR%\Setup\Scripts`,
		`set FWLOG=%WINDIR%\Temp\fleetwarden-deploy.log`,
		`if exist "%FWDIR%\fleetwarden-agent.done" goto cleanup`,
		`if not exist "%FWDIR%\` + AgentMSIName + `" goto cleanup`,
		`echo %DATE% %TIME% installing the agent >> "%FWLOG%"`,
		`msiexec.exe /i "%FWDIR%\` + AgentMSIName + `" /qn /norestart /l*v "%WINDIR%\Temp\fleetwarden-agent-install.log" SERVER=` + server + ` TOKEN=` + token,
		`set FWRC=%ERRORLEVEL%`,
		`echo %DATE% %TIME% msiexec exit code %FWRC% >> "%FWLOG%"`,
		`if "%FWRC%"=="0" echo done> "%FWDIR%\fleetwarden-agent.done"`,
		`if "%FWRC%"=="3010" echo done> "%FWDIR%\fleetwarden-agent.done"`,
		// SetupComplete.cmd does not run on every machine (OEM product keys,
		// failed setup), so a startup task cleans up as well.
		`schtasks.exe /create /f /ru SYSTEM /sc onstart /tn "FleetWarden deployment cleanup" /tr "cmd.exe /c \"%FWDIR%\` + InstallScriptName + `\" cleanup-task" >nul 2>&1`,
		`:cleanup`,
		`if /i "%~1"=="cleanup" goto clean`,
		`if /i not "%~1"=="cleanup-task" exit /b 0`,
		// At startup the task waits until Windows setup and OOBE are over:
		// they still need the answer file.
		`reg.exe query "HKLM\SYSTEM\Setup" /v SystemSetupInProgress 2>nul | find "0x1" >nul && exit /b 0`,
		`reg.exe query "HKLM\SYSTEM\Setup" /v OOBEInProgress 2>nul | find "0x1" >nul && exit /b 0`,
		`:clean`,
		`del /f /q "%FWDIR%\` + AgentMSIName + `" >nul 2>&1`,
		`del /f /q "%FWDIR%\fleetwarden-agent.done" >nul 2>&1`,
		`del /f /q "%WINDIR%\Panther\unattend.xml" >nul 2>&1`,
		`del /f /q "%WINDIR%\Panther\Unattend\unattend.xml" >nul 2>&1`,
		`del /f /q "%WINDIR%\System32\Sysprep\unattend.xml" >nul 2>&1`,
		`del /f /q "%WINDIR%\Temp\fleetwarden-agent-install.log" >nul 2>&1`,
		`schtasks.exe /delete /f /tn "FleetWarden deployment cleanup" >nul 2>&1`,
		`echo %DATE% %TIME% cleaned up >> "%FWLOG%"`,
		`(goto) 2>nul & del /f /q "%~f0"`,
	}
	return strings.Join(lines, "\r\n") + "\r\n", nil
}

// SetupComplete is Windows\Setup\Scripts\SetupComplete.cmd.
func SetupComplete() string {
	return "@echo off\r\ncall \"%WINDIR%\\Setup\\Scripts\\" + InstallScriptName + "\" cleanup\r\n"
}

// InstallCommand is the specialize command that runs the install script.
const InstallCommand = `cmd.exe /c "%WINDIR%\Setup\Scripts\` + InstallScriptName + `"`

// IsServer reports whether an edition ID (ServerStandard, ServerDatacenterCor,
// ...) or image name is a Windows Server edition.
func IsServer(edition, name string) bool {
	return strings.HasPrefix(strings.ToLower(edition), "server") || strings.Contains(strings.ToLower(name), "windows server")
}

// ---- passwords and host names ----

const pwAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

// RandomPassword returns a password of n characters with upper and lower
// case letters, digits and a symbol, so it meets Windows complexity rules.
func RandomPassword(n int) string {
	if n < 12 {
		n = 12
	}
	for {
		var b strings.Builder
		for i := 0; i < n-2; i++ {
			b.WriteByte(pwAlphabet[randInt(len(pwAlphabet))])
		}
		b.WriteByte("!#%+-=?"[randInt(7)])
		b.WriteByte("23456789"[randInt(8)])
		p := b.String()
		if strings.ContainsAny(p, "ABCDEFGHJKLMNPQRSTUVWXYZ") && strings.ContainsAny(p, "abcdefghijkmnopqrstuvwxyz") {
			return p
		}
	}
}

func randInt(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic(err)
	}
	return int(v.Int64())
}

var nonHost = regexp.MustCompile(`[^A-Za-z0-9-]+`)

// ExpandHostname fills in a host name template. Placeholders: {serial},
// {mac} (last six hex digits), {model}, {rand} (four characters). The result
// is upper case, cut to 15 characters; "" when no valid name comes out.
func ExpandHostname(tmpl string, hw osdproto.Hardware) string {
	if strings.TrimSpace(tmpl) == "" {
		return ""
	}
	mac := ""
	if len(hw.MACs) > 0 {
		if m := osdproto.NormalizeMAC(hw.MACs[0]); m != "" {
			mac = strings.ReplaceAll(m[9:], ":", "")
		}
	}
	var rnd strings.Builder
	for i := 0; i < 4; i++ {
		rnd.WriteByte("ABCDEFGHJKLMNPQRSTUVWXYZ23456789"[randInt(32)])
	}
	r := strings.NewReplacer("{serial}", osdproto.NormalizeSerial(hw.Serial), "{mac}", mac, "{model}", hw.Model, "{rand}", rnd.String())
	v := nonHost.ReplaceAllString(r.Replace(tmpl), "")
	v = strings.ToUpper(strings.Trim(v, "-"))
	if len(v) > 15 {
		v = strings.TrimRight(v[:15], "-")
	}
	if !osdproto.ValidHostname(v) {
		return ""
	}
	return v
}

// ---- driver matching ----

// MatchPattern compares a manufacturer or model with a pattern
// case-insensitively; * matches any run of characters and an empty pattern
// matches everything.
func MatchPattern(pattern, value string) bool {
	pattern, value = strings.ToLower(strings.TrimSpace(pattern)), strings.ToLower(strings.TrimSpace(value))
	if pattern == "" || pattern == "*" {
		return true
	}
	if !strings.Contains(pattern, "*") {
		return pattern == value
	}
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(value, parts[0]) {
		return false
	}
	value = value[len(parts[0]):]
	for i, p := range parts[1:] {
		last := i == len(parts)-2
		if last {
			return strings.HasSuffix(value, p)
		}
		j := strings.Index(value, p)
		if j < 0 {
			return false
		}
		value = value[j+len(p):]
	}
	return true
}

// ManufacturerAliases maps what firmware reports to one name, so a driver for
// "HP" also matches "Hewlett-Packard".
func normalizeManufacturer(v string) string {
	l := strings.ToLower(strings.TrimSpace(v))
	switch {
	case strings.HasPrefix(l, "hewlett-packard"), l == "hp", l == "hp inc.":
		return "hp"
	case strings.HasPrefix(l, "dell"):
		return "dell"
	case strings.HasPrefix(l, "lenovo"):
		return "lenovo"
	case strings.HasPrefix(l, "microsoft"):
		return "microsoft"
	case strings.HasPrefix(l, "fujitsu"):
		return "fujitsu"
	}
	return l
}

// DriverMatches reports whether a driver for manufacturer and model patterns
// applies to a machine.
func DriverMatches(manufacturer, model string, hw osdproto.Hardware) bool {
	m := manufacturer
	if !strings.Contains(m, "*") && m != "" {
		if normalizeManufacturer(m) != normalizeManufacturer(hw.Manufacturer) {
			return false
		}
	} else if !MatchPattern(m, hw.Manufacturer) {
		return false
	}
	return MatchPattern(model, hw.Model)
}
