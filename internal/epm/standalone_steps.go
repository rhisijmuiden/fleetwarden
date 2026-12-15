package epm

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Steps for PCs that are not joined to a domain: what group policy would
// otherwise set. Remote Desktop and Microsoft Defender Antivirus.

func init() {
	Register(Step{Key: "defender", Label: "Microsoft Defender", Module: ModuleSecurity, Platforms: windows, Order: 21, Compile: compileDefender})
	Register(Step{Key: "remoteDesktop", Label: "Remote Desktop", Labels: map[string]string{"firewall": "Remote Desktop firewall", "users": "Remote Desktop users", "builtin": "Remote Desktop built-in rules off"},
		Module: ModuleEndpoint, Platforms: windows, Order: 85, Compile: compileRemoteDesktop})
}

// RemoteDesktop is the answers of the Remote Desktop step.
type RemoteDesktop struct {
	// Enabled turns Remote Desktop on; false turns it off and keeps it off.
	Enabled bool `json:"enabled"`
	// RequireNLA: only Network Level Authentication over TLS.
	RequireNLA bool `json:"requireNla,omitempty"`
	// Users may sign in remotely: added to the local Remote Desktop Users
	// group. Administrators always may.
	Users []string `json:"users,omitempty"`
	// AllowFrom limits who can connect, as firewall remote addresses
	// (192.168.1.0/24, LocalSubnet, ...); empty allows every address.
	AllowFrom string `json:"allowFrom,omitempty"`
	// Profiles are the network profiles the firewall opens Remote Desktop
	// on; empty: all.
	Profiles []string `json:"profiles,omitempty"`
	// NoDrives and NoClipboard turn redirection of drives and the clipboard
	// off.
	NoDrives    bool `json:"noDrives,omitempty"`
	NoClipboard bool `json:"noClipboard,omitempty"`
	// IdleMinutes disconnects sessions that are idle this long (0: never).
	IdleMinutes int `json:"idleMinutes,omitempty"`
}

// RemoteDesktopPort is the port the firewall rules open.
const RemoteDesktopPort = "3389"

// RemoteDesktopBuiltinRulesOff switches off the built-in Remote Desktop
// firewall rules of Windows when they are on.
const RemoteDesktopBuiltinRulesOff = `Get-NetFirewallRule -Group '@FirewallAPI.dll,-28752' -ErrorAction SilentlyContinue | Where-Object { $_.Enabled -eq 'True' } | Disable-NetFirewallRule`

// rdpIdleMinutes are the idle limits Windows offers.
var rdpIdleMinutes = []int{1, 5, 10, 15, 30, 60, 120, 180, 360, 480, 720, 960, 1080, 1440}

func compileRemoteDesktop(_ string, raw json.RawMessage) ([]Output, error) {
	var r RemoteDesktop
	if err := decode(raw, &r); err != nil {
		return nil, err
	}
	if !r.Enabled {
		return []Output{{Type: agentproto.ConfigRegistry, Settings: agentproto.RegistrySettings{Values: []agentproto.RegistryValue{
			regDWord(rdpPolKey, "fDenyTSConnections", 1)}}}}, nil
	}
	v := []agentproto.RegistryValue{regDWord(rdpPolKey, "fDenyTSConnections", 0)}
	if r.RequireNLA {
		v = append(v, regDWord(rdpPolKey, "UserAuthentication", 1), regDWord(rdpPolKey, "SecurityLayer", 2), regDWord(rdpPolKey, "MinEncryptionLevel", 3))
	}
	if r.NoDrives {
		v = append(v, regDWord(rdpPolKey, "fDisableCdm", 1))
	}
	if r.NoClipboard {
		v = append(v, regDWord(rdpPolKey, "fDisableClip", 1))
	}
	if r.IdleMinutes != 0 {
		ok := false
		for _, m := range rdpIdleMinutes {
			ok = ok || m == r.IdleMinutes
		}
		if !ok {
			return nil, invalid("idle time %d minutes is not offered by Windows", r.IdleMinutes)
		}
		v = append(v, regDWord(rdpPolKey, "MaxIdleTime", r.IdleMinutes*60_000))
	}
	for _, p := range r.Profiles {
		if p != "domain" && p != "private" && p != "public" {
			return nil, invalid("unknown network profile %q", p)
		}
	}
	rule := func(name, proto string) agentproto.FirewallRule {
		return agentproto.FirewallRule{Name: name, Direction: agentproto.FirewallIn, Action: agentproto.FirewallAllow, Protocol: proto,
			LocalPorts: RemoteDesktopPort, RemoteAddresses: strings.TrimSpace(r.AllowFrom), Profiles: r.Profiles}
	}
	out := []Output{
		{Type: agentproto.ConfigRegistry, Settings: agentproto.RegistrySettings{Values: v}},
		{Part: "firewall", Type: agentproto.ConfigFirewall, Settings: agentproto.FirewallSettings{Rules: []agentproto.FirewallRule{
			rule("Remote Desktop (TCP-In)", "tcp"), rule("Remote Desktop (UDP-In)", "udp")}}},
	}
	// The built-in "Remote Desktop" rules of Windows allow every address
	// once someone turned Remote Desktop on by hand; they are switched off
	// so only the rules above decide. The group is named by its resource,
	// which is the same in every language.
	out = append(out, Output{Part: "builtin", Type: agentproto.ConfigScript, Settings: agentproto.ScriptConfig{
		Shell: agentproto.ShellPowerShell, RunAs: agentproto.RunAsSystem, Trigger: agentproto.TriggerInterval, IntervalMinutes: 240, TimeoutMinutes: 5,
		Content: RemoteDesktopBuiltinRulesOff}})
	if len(r.Users) > 0 {
		out = append(out, Output{Part: "users", Type: agentproto.ConfigAdmins, Settings: agentproto.AdminSettings{Members: []string{},
			Groups: []agentproto.GroupMembers{{Group: "remoteDesktopUsers", Members: r.Users}}}})
	}
	return out, nil
}

// Defender is the answers of the Microsoft Defender Antivirus step. Every
// setting is written as a policy, so the Windows Security app shows it as
// managed by the organisation and users cannot change it. Empty fields are
// not managed.
type Defender struct {
	// Protection.
	Realtime          bool   `json:"realtime,omitempty"`          // real-time protection always on
	Behavior          bool   `json:"behavior,omitempty"`          // behaviour monitoring always on
	ScanDownloads     bool   `json:"scanDownloads,omitempty"`     // scan downloaded files and attachments
	ScriptScanning    bool   `json:"scriptScanning,omitempty"`    // scan scripts
	PUA               string `json:"pua,omitempty"`               // block or audit potentially unwanted apps
	CloudLevel        string `json:"cloudLevel,omitempty"`        // cloud protection level
	NetworkProtection string `json:"networkProtection,omitempty"` // block or audit dangerous websites for every app

	// Scheduled scan.
	ScanDay  string `json:"scanDay,omitempty"`  // daily, monday ... sunday, never
	ScanType string `json:"scanType,omitempty"` // quick or full
	ScanTime string `json:"scanTime,omitempty"` // HH:MM
	// QuickScanTime adds a daily quick scan (HH:MM).
	QuickScanTime string `json:"quickScanTime,omitempty"`
	// CPULimit is the most CPU a scan uses, in percent (5-100).
	CPULimit      int      `json:"cpuLimit,omitempty"`
	UpdateFirst   bool     `json:"updateFirst,omitempty"`   // update security intelligence before a scan
	CatchUp       bool     `json:"catchUp,omitempty"`       // run a missed scan at the next start
	ScanArchives  bool     `json:"scanArchives,omitempty"`  // scan ZIP and other archives
	ScanRemovable bool     `json:"scanRemovable,omitempty"` // scan USB drives in full scans
	ScanEmail     bool     `json:"scanEmail,omitempty"`     // scan mailbox files
	ScanWhenInUse bool     `json:"scanWhenInUse,omitempty"` // also scan when the PC is in use (not only idle)
	UpdateHours   int      `json:"updateHours,omitempty"`   // check for security intelligence every n hours (1-24)
	ExactTime     bool     `json:"exactTime,omitempty"`     // no random delay of up to 4 hours
	ExcludePaths  []string `json:"excludePaths,omitempty"`
	ExcludeExts   []string `json:"excludeExtensions,omitempty"`
	ExcludeProcs  []string `json:"excludeProcesses,omitempty"`
	LockLocal     bool     `json:"lockLocal,omitempty"`     // ignore settings and exclusions local administrators make
	HideVirusArea bool     `json:"hideVirusArea,omitempty"` // hide "Virus & threat protection" in Windows Security
	QuietNotices  bool     `json:"quietNotices,omitempty"`  // no Defender notifications for users
}

var (
	scanDays     = map[string]int{"daily": 0, "sunday": 1, "monday": 2, "tuesday": 3, "wednesday": 4, "thursday": 5, "friday": 6, "saturday": 7, "never": 8}
	cloudLevels  = map[string]int{"default": 0, "high": 2, "highPlus": 4, "zeroTolerance": 6}
	blockOrAudit = map[string]int{"block": 1, "audit": 2}
	clockRE      = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)
	// Exclusions: no UNC paths (registry value names cannot start with \\)
	// and nothing that is not a plain path, extension or file name.
	exclPathRE = regexp.MustCompile(`^(?:[A-Za-z]:\\|%[A-Za-z_]+%)[^"<>|\x00-\x1f]{0,250}$`)
	exclExtRE  = regexp.MustCompile(`^\.?[A-Za-z0-9_\-]{1,32}$`)
	exclProcRE = regexp.MustCompile(`^(?:(?:[A-Za-z]:\\|%[A-Za-z_]+%)[^"<>|\x00-\x1f]{0,240}\\)?[^\\/:*?"<>|\x00-\x1f]{1,120}\.exe$`)
)

const defenderMaxExclusions = 50

func minutesOf(clock string) (int, bool) {
	m := clockRE.FindStringSubmatch(clock)
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	return h*60 + mi, true
}

func regSZ(key, name, value string) agentproto.RegistryValue {
	return agentproto.RegistryValue{Hive: agentproto.HiveMachine, Key: key, Name: name, Type: agentproto.RegString, Value: value}
}

// DefenderValues returns the registry values of a Defender step.
func DefenderValues(d Defender) ([]agentproto.RegistryValue, error) {
	var v []agentproto.RegistryValue
	rt := defenderKey + `\Real-Time Protection`
	scan := defenderKey + `\Scan`
	if d.Realtime {
		v = append(v, regDWord(defenderKey, "DisableAntiSpyware", 0), regDWord(rt, "DisableRealtimeMonitoring", 0), regDWord(rt, "DisableOnAccessProtection", 0))
	}
	if d.Behavior {
		v = append(v, regDWord(rt, "DisableBehaviorMonitoring", 0))
	}
	if d.ScanDownloads {
		v = append(v, regDWord(rt, "DisableIOAVProtection", 0))
	}
	if d.ScriptScanning {
		v = append(v, regDWord(rt, "DisableScriptScanning", 0))
	}
	if d.PUA != "" {
		n, ok := blockOrAudit[d.PUA]
		if !ok {
			return nil, invalid("unknown PUA mode %q", d.PUA)
		}
		v = append(v, regDWord(defenderKey, "PUAProtection", n))
	}
	if d.CloudLevel != "" {
		n, ok := cloudLevels[d.CloudLevel]
		if !ok {
			return nil, invalid("unknown cloud protection level %q", d.CloudLevel)
		}
		v = append(v, regDWord(defenderKey+`\Spynet`, "SpynetReporting", 2), regDWord(defenderKey+`\Spynet`, "SubmitSamplesConsent", 1),
			regDWord(defenderKey+`\MpEngine`, "MpCloudBlockLevel", n))
	}
	if d.NetworkProtection != "" {
		n, ok := blockOrAudit[d.NetworkProtection]
		if !ok {
			return nil, invalid("unknown network protection mode %q", d.NetworkProtection)
		}
		v = append(v, regDWord(defenderKey+`\Windows Defender Exploit Guard\Network Protection`, "EnableNetworkProtection", n))
	}

	if d.ScanDay != "" {
		day, ok := scanDays[d.ScanDay]
		if !ok {
			return nil, invalid("unknown scan day %q", d.ScanDay)
		}
		v = append(v, regDWord(scan, "ScheduleDay", day))
		if day != 8 {
			switch d.ScanType {
			case "quick":
				v = append(v, regDWord(scan, "ScanParameters", 1))
			case "full":
				v = append(v, regDWord(scan, "ScanParameters", 2))
			default:
				return nil, invalid("choose a quick or full scan")
			}
			m, ok := minutesOf(d.ScanTime)
			if !ok {
				return nil, invalid("scan time %q is not HH:MM", d.ScanTime)
			}
			v = append(v, regDWord(scan, "ScheduleTime", m))
		}
	} else if d.ScanType != "" || d.ScanTime != "" {
		return nil, invalid("choose the day of the scheduled scan")
	}
	if d.QuickScanTime != "" {
		m, ok := minutesOf(d.QuickScanTime)
		if !ok {
			return nil, invalid("quick scan time %q is not HH:MM", d.QuickScanTime)
		}
		v = append(v, regDWord(scan, "ScheduleQuickScanTime", m))
	}
	if d.CPULimit != 0 {
		if d.CPULimit < 5 || d.CPULimit > 100 {
			return nil, invalid("CPU limit must be 5 to 100 percent")
		}
		v = append(v, regDWord(scan, "AvgCPULoadFactor", d.CPULimit))
	}
	if d.UpdateFirst {
		v = append(v, regDWord(scan, "CheckForSignaturesBeforeRunningScan", 1))
	}
	if d.CatchUp {
		v = append(v, regDWord(scan, "DisableCatchupFullScan", 0), regDWord(scan, "DisableCatchupQuickScan", 0))
	}
	if d.ScanArchives {
		v = append(v, regDWord(scan, "DisableArchiveScanning", 0))
	}
	if d.ScanRemovable {
		v = append(v, regDWord(scan, "DisableRemovableDriveScanning", 0))
	}
	if d.ScanEmail {
		v = append(v, regDWord(scan, "DisableEmailScanning", 0))
	}
	if d.ScanWhenInUse {
		v = append(v, regDWord(scan, "ScanOnlyIfIdle", 0))
	}
	if d.ExactTime {
		v = append(v, regDWord(defenderKey, "RandomizeScheduleTaskTimes", 0))
	}
	if d.UpdateHours != 0 {
		if d.UpdateHours < 1 || d.UpdateHours > 24 {
			return nil, invalid("update interval must be 1 to 24 hours")
		}
		v = append(v, regDWord(defenderKey+`\Signature Updates`, "SignatureUpdateInterval", d.UpdateHours))
	}

	excl := func(kind, sub string, items []string, re *regexp.Regexp, clean func(string) string) error {
		if len(items) == 0 {
			return nil
		}
		if len(items) > defenderMaxExclusions {
			return invalid("at most %d %s exclusions", defenderMaxExclusions, kind)
		}
		seen := map[string]bool{}
		v = append(v, regDWord(defenderKey+`\Exclusions`, "Exclusions_"+sub, 1))
		for _, it := range items {
			it = clean(strings.TrimSpace(it))
			if !re.MatchString(it) || strings.Contains(it, `\\`) {
				return invalid("%s exclusion %q is not valid", kind, it)
			}
			if seen[strings.ToLower(it)] {
				continue
			}
			seen[strings.ToLower(it)] = true
			v = append(v, regSZ(defenderKey+`\Exclusions\`+sub, it, "0"))
		}
		return nil
	}
	same := func(s string) string { return s }
	if err := excl("path", "Paths", d.ExcludePaths, exclPathRE, func(s string) string { return strings.TrimRight(s, " ") }); err != nil {
		return nil, err
	}
	if err := excl("extension", "Extensions", d.ExcludeExts, exclExtRE, func(s string) string { return strings.TrimPrefix(s, ".") }); err != nil {
		return nil, err
	}
	if err := excl("process", "Processes", d.ExcludeProcs, exclProcRE, same); err != nil {
		return nil, err
	}

	if d.LockLocal {
		v = append(v, regDWord(defenderKey, "DisableLocalAdminMerge", 1))
	}
	if d.HideVirusArea {
		v = append(v, regDWord(`SOFTWARE\Policies\Microsoft\Windows Defender Security Center\Virus and threat protection`, "UILockdown", 1))
	}
	if d.QuietNotices {
		v = append(v, regDWord(defenderKey+`\UX Configuration`, "Notification_Suppress", 1))
	}
	if len(v) > 200 {
		return nil, invalid("too many settings")
	}
	return v, nil
}

func compileDefender(_ string, raw json.RawMessage) ([]Output, error) {
	var d Defender
	if err := decode(raw, &d); err != nil {
		return nil, err
	}
	values, err := DefenderValues(d)
	if err != nil {
		return nil, err
	}
	if len(values) == 0 {
		return nil, invalid("choose at least one setting")
	}
	return []Output{{Type: agentproto.ConfigRegistry, Settings: agentproto.RegistrySettings{Values: values}}}, nil
}
