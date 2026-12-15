//go:build windows

package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Settings of the device on Windows: power timeouts, members of the local
// Administrators group and firewall rules.

func (w *winConfig) SystemStore(kind string) (PolicyStore, error) {
	switch kind {
	case SystemPower:
		root, prefix := registry.LOCAL_MACHINE, ""
		if w.AsCurrentUser {
			root, prefix = registry.CURRENT_USER, w.PolicyRoot+`\Machine\`
		}
		return &powerStore{root: root, prefix: prefix}, nil
	case SystemAdmins:
		return w.openAdminStore()
	case SystemFirewall:
		return w.openFirewallStore()
	case SystemBitLocker:
		if w.AsCurrentUser {
			return nil, nil // tests never encrypt the machine they run on
		}
		return &bitLockerStore{w: w}, nil
	case SystemShortcuts:
		return &shortcutStore{w: w, dir: w.ShortcutDir}, nil
	}
	return nil, nil
}

// output runs a PowerShell script for a store and returns what it printed.
func (w *winConfig) output(script string) (string, error) {
	out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", "$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'; [Console]::OutputEncoding = [Text.Encoding]::UTF8\n"+script).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, tailString(strings.TrimSpace(string(out)), 400))
	}
	return string(out), nil
}

// Power settings are written as the Windows power policy (what group policy
// sets: the user cannot change them) and into the active power plan, so they
// apply at once. Removing one removes the policy; the plan keeps the value
// until the user changes it.

const powerPolicyKey = `SOFTWARE\Policies\Microsoft\Power\PowerSettings\`

type powerStore struct {
	root   registry.Key
	prefix string
}

func (s *powerStore) key(ps PowerSetting) string { return s.prefix + powerPolicyKey + ps.Setting }

func powerValueName(ac bool) string {
	if ac {
		return "ACSettingIndex"
	}
	return "DCSettingIndex"
}

func (s *powerStore) Matches(name string, v any) (bool, bool, error) {
	ps, ac, ok := ParsePowerSettingName(name)
	if !ok {
		return false, false, fmt.Errorf("unknown power setting %q", name)
	}
	k, err := registry.OpenKey(s.root, s.key(ps), registry.QUERY_VALUE)
	if err != nil {
		return false, false, nil
	}
	defer k.Close()
	cur, _, err := k.GetIntegerValue(powerValueName(ac))
	if err != nil {
		return false, false, nil
	}
	return int64(cur) == toInt64(v), true, nil
}

func toInt64(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	}
	return -1
}

func (s *powerStore) Set(name string, v any) error {
	ps, ac, ok := ParsePowerSettingName(name)
	if !ok {
		return fmt.Errorf("unknown power setting %q", name)
	}
	secs := toInt64(v)
	k, _, err := registry.CreateKey(s.root, s.key(ps), registry.SET_VALUE)
	if err != nil {
		return err
	}
	err = k.SetDWordValue(powerValueName(ac), uint32(secs))
	k.Close()
	if err != nil {
		return err
	}
	// The active plan too, so it applies now. A PC without a battery has no
	// DC values to set; that is not an error.
	flag := "/setdcvalueindex"
	if ac {
		flag = "/setacvalueindex"
	}
	if out, err := exec.Command("powercfg.exe", flag, "SCHEME_CURRENT", ps.Sub, ps.Setting, fmt.Sprint(secs)).CombinedOutput(); err != nil {
		return fmt.Errorf("powercfg: %v: %s", err, strings.TrimSpace(string(out)))
	}
	_ = exec.Command("powercfg.exe", "/setactive", "SCHEME_CURRENT").Run()
	return nil
}

func (s *powerStore) Delete(name string) error {
	ps, ac, ok := ParsePowerSettingName(name)
	if !ok {
		return nil
	}
	k, err := registry.OpenKey(s.root, s.key(ps), registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	_ = k.DeleteValue(powerValueName(ac))
	left, _ := k.ReadValueNames(-1)
	k.Close()
	if len(left) == 0 {
		_ = registry.DeleteKey(s.root, s.key(ps))
	}
	return nil
}

func (s *powerStore) Close() error { return nil }

// Local groups. Built-in groups are found by their SIDs, because their
// names depend on the language of Windows; a custom group by its name. The
// store holds the Administrators group (names "admin:<member>") and the
// other groups (names GroupMemberValue.SettingName).
const adminsSID = "S-1-5-32-544"

type groupMembers struct {
	missing bool            // the group does not exist
	sids    map[string]bool // members by SID
	names   map[string]bool // members by lower-case DOMAIN\name
}

type adminStore struct {
	w      *winConfig
	groups map[string]*groupMembers // by groupRef.id
}

// groupRef names one local group.
type groupRef struct {
	sid  string // built-in groups
	name string // custom groups
}

func (g groupRef) id() string {
	if g.sid != "" {
		return g.sid
	}
	return "name:" + strings.ToLower(g.name)
}

// psGroup is the PowerShell parameter that names the group.
func (g groupRef) psGroup() string {
	if g.sid != "" {
		return "-SID " + psq(g.sid)
	}
	return "-Group " + psq(g.name)
}

func refOf(v GroupMemberValue) (groupRef, bool) {
	if v.Group == agentproto.LocalGroupCustom {
		return groupRef{name: v.Name}, v.Name != ""
	}
	sid := agentproto.LocalGroups[v.Group]
	return groupRef{sid: sid}, sid != ""
}

// groupMembersScript lists the members of a group, one "SID<tab>path" per
// line, or prints MISSING when the group does not exist. It reads them
// through ADSI, which also lists members whose account is gone
// (Get-LocalGroupMember fails on those).
func groupMembersScript(g groupRef) string {
	builtinCheck := ""
	if g.sid == "" {
		// A custom name must not be another name for a built-in group: two
		// settings would then manage the same members.
		builtinCheck = `if ((New-Object Security.Principal.SecurityIdentifier([byte[]]$grp.objectSid.Value, 0)).Value -like 'S-1-5-32-*') { 'BUILTIN'; return }`
	}
	name := "$name = " + psq(g.name)
	if g.sid != "" {
		name = `try { $name = (New-Object Security.Principal.SecurityIdentifier ` + psq(g.sid) + `).Translate([Security.Principal.NTAccount]).Value.Split('\')[-1] } catch { 'MISSING'; return }`
	}
	return name + `
$path = "WinNT://$env:COMPUTERNAME/$name,group"
if (-not [System.DirectoryServices.DirectoryEntry]::Exists($path)) { 'MISSING'; return }
$grp = [ADSI]$path
` + builtinCheck + `
foreach ($m in @($grp.psbase.Invoke('Members'))) {
  $t = $m.GetType()
  $sid = New-Object Security.Principal.SecurityIdentifier([byte[]]$t.InvokeMember('objectSid', 'GetProperty', $null, $m, $null), 0)
  $p = $t.InvokeMember('ADsPath', 'GetProperty', $null, $m, $null)
  "$($sid.Value)` + "`t" + `$p"
}`
}

func (w *winConfig) openAdminStore() (PolicyStore, error) {
	s := &adminStore{w: w, groups: map[string]*groupMembers{}}
	// Read the Administrators group now, so a broken PowerShell shows up
	// before anything changes.
	if _, err := s.members(groupRef{sid: adminsSID}); err != nil {
		return nil, err
	}
	return s, nil
}

// members reads the members of a group once per run.
func (s *adminStore) members(g groupRef) (*groupMembers, error) {
	if m := s.groups[g.id()]; m != nil {
		return m, nil
	}
	out, err := s.w.output(groupMembersScript(g))
	if err != nil {
		return nil, fmt.Errorf("listing the members of local group %s: %w", g.sid+g.name, err)
	}
	m := &groupMembers{sids: map[string]bool{}, names: map[string]bool{}}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch line {
		case "MISSING":
			m.missing = true
			continue
		case "BUILTIN":
			return nil, fmt.Errorf("local group %q is a built-in group: choose it from the list of groups", g.name)
		}
		sid, path, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		m.sids[strings.ToUpper(sid)] = true
		// WinNT://DOMAIN/name or WinNT://WORKGROUP/PC/name
		parts := strings.Split(strings.TrimPrefix(path, "WinNT://"), "/")
		if n := len(parts); n >= 2 {
			m.names[strings.ToLower(parts[n-2]+`\`+parts[n-1])] = true
		}
	}
	s.groups[g.id()] = m
	return m, nil
}

// memberSID resolves an account to its SID; "" when Windows does not know it
// (yet), for example an Entra ID account that never signed in.
func memberSID(member string) string {
	if strings.HasPrefix(strings.ToUpper(member), "S-1-") {
		if sid, err := windows.StringToSid(member); err == nil {
			return sid.String()
		}
		return ""
	}
	sid, _, _, err := windows.LookupSID("", member)
	if err != nil {
		return ""
	}
	return sid.String()
}

// target says which group and member a setting is about.
func (s *adminStore) target(name string, v any) (groupRef, string, error) {
	switch x := v.(type) {
	case string:
		return groupRef{sid: adminsSID}, x, nil
	case GroupMemberValue:
		g, ok := refOf(x)
		if !ok {
			return groupRef{}, "", fmt.Errorf("unknown local group %q", x.Group)
		}
		return g, x.Member, nil
	}
	if m, ok := strings.CutPrefix(name, "admin:"); ok {
		return groupRef{sid: adminsSID}, m, nil
	}
	if gm, ok := ParseGroupMemberName(name); ok {
		g, _ := refOf(gm)
		return g, gm.Member, nil
	}
	return groupRef{}, "", fmt.Errorf("unknown local group setting %q", name)
}

func (s *adminStore) Matches(name string, v any) (bool, bool, error) {
	g, member, err := s.target(name, v)
	if err != nil {
		return false, false, err
	}
	m, err := s.members(g)
	if err != nil || m.missing {
		return false, false, err
	}
	if sid := memberSID(member); sid != "" {
		ok := m.sids[strings.ToUpper(sid)]
		return ok, ok, nil
	}
	l := strings.ToLower(member)
	if !strings.Contains(l, `\`) {
		l = strings.ToLower(windowsComputerName()) + `\` + l
	}
	ok := m.names[l]
	return ok, ok, nil
}

func windowsComputerName() string {
	n, _ := windows.ComputerName()
	return n
}

func (s *adminStore) Set(name string, v any) error {
	g, member, err := s.target(name, v)
	if err != nil {
		return err
	}
	m, err := s.members(g)
	if err != nil {
		return err
	}
	if m.missing {
		if g.sid != "" {
			return fmt.Errorf("local group %s does not exist on this device", g.sid)
		}
		if err := s.w.run(agentproto.ShellPowerShell, fmt.Sprintf(`try { New-LocalGroup -Name %s -Description 'Managed by FleetWarden' | Out-Null }
catch { if ($_.FullyQualifiedErrorId -notlike 'GroupExists*') { throw } }`, psq(g.name)), nil); err != nil {
			return err
		}
		m.missing = false
	}
	return s.w.run(agentproto.ShellPowerShell, fmt.Sprintf(`try { Add-LocalGroupMember %s -Member %s }
catch { if ($_.FullyQualifiedErrorId -notlike 'MemberExists*') { throw } }`, g.psGroup(), psq(member)), nil)
}

func (s *adminStore) Delete(name string) error {
	g, member, err := s.target(name, nil)
	if err != nil {
		return err
	}
	m, err := s.members(g)
	if err != nil {
		return err
	}
	if m.missing {
		return nil
	}
	if sid := memberSID(member); sid != "" {
		if !m.sids[strings.ToUpper(sid)] {
			return nil
		}
		member = sid
	}
	return s.w.run(agentproto.ShellPowerShell, fmt.Sprintf(`try { Remove-LocalGroupMember %s -Member %s }
catch { if ($_.FullyQualifiedErrorId -notlike 'MemberNotFound*' -and $_.FullyQualifiedErrorId -notlike 'PrincipalNotFound*') { throw } }`, g.psGroup(), psq(member)), nil)
}

func (s *adminStore) Close() error { return nil }

// Firewall rules live in the group "FleetWarden". A rule's description holds
// a hash of its configuration, so a changed configuration replaces the rule;
// the agent also checks the fields someone is likely to change by hand.

type firewallStore struct {
	w     *winConfig
	rules map[string]liveRule // by Windows rule name
}

type liveRule struct {
	Name        string
	Description string
	Enabled     string
	Direction   string
	Action      string
	Profile     string
	Protocol    string
	LocalPort   string
	RemotePort  string
	Program     string
}

const firewallListScript = `@(Get-NetFirewallRule -Group '` + agentproto.FirewallGroup + `' -ErrorAction SilentlyContinue | ForEach-Object {
  $p = $_ | Get-NetFirewallPortFilter
  $a = $_ | Get-NetFirewallApplicationFilter
  [pscustomobject]@{ Name = $_.Name; Description = [string]$_.Description; Enabled = [string]$_.Enabled
    Direction = [string]$_.Direction; Action = [string]$_.Action; Profile = [string]$_.Profile
    Protocol = [string]$p.Protocol; LocalPort = (@($p.LocalPort) -join ','); RemotePort = (@($p.RemotePort) -join ',')
    Program = [string]$a.Program }
}) | ConvertTo-Json -Compress -Depth 2`

func (w *winConfig) openFirewallStore() (PolicyStore, error) {
	out, err := w.output(firewallListScript)
	if err != nil {
		return nil, fmt.Errorf("listing the firewall rules: %w", err)
	}
	s := &firewallStore{w: w, rules: map[string]liveRule{}}
	out = strings.TrimSpace(out)
	if out == "" {
		return s, nil
	}
	var list []liveRule
	if strings.HasPrefix(out, "{") {
		var one liveRule
		err = json.Unmarshal([]byte(out), &one)
		list = []liveRule{one}
	} else {
		err = json.Unmarshal([]byte(out), &list)
	}
	if err != nil {
		return nil, fmt.Errorf("reading the firewall rules: %w", err)
	}
	for _, r := range list {
		s.rules[strings.ToLower(r.Name)] = r
	}
	return s, nil
}

// firewallRuleName is the Windows name (ID) of a rule.
func firewallRuleName(name string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(name)))
	return "FleetWarden-" + hex.EncodeToString(sum[:8])
}

func toFirewallRule(v any) agentproto.FirewallRule {
	switch r := v.(type) {
	case agentproto.FirewallRule:
		return r
	case *agentproto.FirewallRule:
		return *r
	}
	var r agentproto.FirewallRule
	raw, _ := json.Marshal(v)
	_ = json.Unmarshal(raw, &r)
	return r
}

func firewallHash(r agentproto.FirewallRule) string {
	raw, _ := json.Marshal(r)
	sum := sha256.Sum256(raw)
	return "FleetWarden " + hex.EncodeToString(sum[:8])
}

// firewallProtocol is the protocol as New-NetFirewallRule takes it.
func firewallProtocol(p string) string {
	switch p {
	case "tcp":
		return "TCP"
	case "udp":
		return "UDP"
	case "icmpv4":
		return "ICMPv4"
	case "icmpv6":
		return "ICMPv6"
	}
	return "Any"
}

func firewallPorts(p string) string {
	if p == "" {
		return "Any"
	}
	return strings.ReplaceAll(p, " ", "")
}

func (s *firewallStore) Matches(_ string, v any) (bool, bool, error) {
	r := toFirewallRule(v)
	live, ok := s.rules[strings.ToLower(firewallRuleName(r.Name))]
	if !ok {
		return false, false, nil
	}
	dir := "Inbound"
	if r.Direction == agentproto.FirewallOut {
		dir = "Outbound"
	}
	action := "Allow"
	if r.Action == agentproto.FirewallBlock {
		action = "Block"
	}
	match := live.Description == firewallHash(r) && live.Enabled == "True" &&
		strings.EqualFold(live.Direction, dir) && strings.EqualFold(live.Action, action) &&
		strings.EqualFold(live.Protocol, firewallProtocol(r.Protocol))
	if r.Protocol == "tcp" || r.Protocol == "udp" {
		match = match && strings.EqualFold(live.LocalPort, firewallPorts(r.LocalPorts)) && strings.EqualFold(live.RemotePort, firewallPorts(r.RemotePorts))
	}
	return match, true, nil
}

func (s *firewallStore) Set(_ string, v any) error {
	r := toFirewallRule(v)
	id := firewallRuleName(r.Name)
	dir := "Inbound"
	if r.Direction == agentproto.FirewallOut {
		dir = "Outbound"
	}
	action := "Allow"
	if r.Action == agentproto.FirewallBlock {
		action = "Block"
	}
	profile := "Any"
	if len(r.Profiles) > 0 {
		var ps []string
		for _, p := range r.Profiles {
			ps = append(ps, strings.ToUpper(p[:1])+p[1:])
		}
		profile = strings.Join(ps, ",")
	}
	args := fmt.Sprintf("-Name %s -DisplayName %s -Group %s -Description %s -Direction %s -Action %s -Profile %s -Protocol %s -Enabled True",
		psq(id), psq(r.Name), psq(agentproto.FirewallGroup), psq(firewallHash(r)), dir, action, profile, firewallProtocol(r.Protocol))
	list := func(s string) string {
		var q []string
		for _, p := range strings.Split(s, ",") {
			if p = strings.TrimSpace(p); p != "" {
				q = append(q, psq(p))
			}
		}
		return "@(" + strings.Join(q, ",") + ")"
	}
	if r.Protocol == "tcp" || r.Protocol == "udp" {
		if r.LocalPorts != "" {
			args += " -LocalPort " + list(r.LocalPorts)
		}
		if r.RemotePorts != "" {
			args += " -RemotePort " + list(r.RemotePorts)
		}
	}
	if r.RemoteAddresses != "" {
		args += " -RemoteAddress " + list(r.RemoteAddresses)
	}
	if r.Program != "" {
		args += " -Program " + psq(r.Program)
	}
	script := fmt.Sprintf("Remove-NetFirewallRule -Name %s -ErrorAction SilentlyContinue\nNew-NetFirewallRule %s | Out-Null\n", psq(id), args)
	return s.w.run(agentproto.ShellPowerShell, script, nil)
}

func (s *firewallStore) Delete(name string) error {
	// The setting name holds the lower-case rule name, which is what the
	// Windows name is made from.
	id := firewallRuleName(strings.TrimPrefix(name, "rule:"))
	if _, ok := s.rules[strings.ToLower(id)]; !ok {
		return nil
	}
	return s.w.run(agentproto.ShellPowerShell, "Remove-NetFirewallRule -Name "+psq(id), nil)
}

func (s *firewallStore) Close() error { return nil }
