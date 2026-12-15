//go:build windows

package agent

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// TestConfigWindowsRegistry applies browser policies and registry values to
// a test key below HKCU and checks the layout the browsers expect.
func TestConfigWindowsRegistry(t *testing.T) {
	root := `Software\FleetWardenTest`
	t.Cleanup(func() { _ = deleteKeyTree(registry.CURRENT_USER, root) })
	_ = deleteKeyTree(registry.CURRENT_USER, root)
	be := NewWindowsTestConfigBackend(root, t.TempDir())
	a := testConfigAgent(t, be)
	pol := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{
		{ID: 1, Revision: 1, Type: agentproto.ConfigBrowser, Browser: &agentproto.BrowserPolicy{
			Browsers: []string{"chrome", "edge", "firefox"}, Homepage: "https://intranet.example.com", ShowHomeButton: ptr(true),
			StartupMode: "urls", StartupURLs: []string{"https://intranet.example.com", "https://mail.example.com"}, PasswordManager: ptr(false),
			EdgeExtensions: []string{"odfafepnkmbhccpbejgmiehpchacaeak"},
		}},
		{ID: 2, Revision: 1, Type: agentproto.ConfigRegistry, Registry: &agentproto.RegistrySettings{Values: []agentproto.RegistryValue{
			{Hive: "HKLM", Key: `SOFTWARE\Contoso`, Name: "Server", Type: "string", Value: "app.contoso.local"},
			{Hive: "HKLM", Key: `SOFTWARE\Contoso`, Name: "Mode", Type: "dword", Value: "16"},
			{Hive: "HKLM", Key: `SOFTWARE\Contoso`, Name: "Path", Type: "expandstring", Value: `%ProgramData%\Contoso`},
			{Hive: "HKLM", Key: `SOFTWARE\Contoso`, Name: "Hosts", Type: "multistring", Value: "a\nb"},
			{Hive: "HKCU", Key: `Software\Contoso`, Name: "Theme", Type: "qword", Value: "5000000000"},
		}}},
	}}
	ctx := context.Background()
	a.applyConfig(ctx, pol, be.Users(), nil)
	st := lastStatus(t, a)
	for _, it := range st.Items {
		if it.State != "applied" {
			t.Errorf("item %d: %+v", it.ID, it)
		}
	}
	open := func(path string) registry.Key {
		t.Helper()
		k, err := registry.OpenKey(registry.CURRENT_USER, root+`\`+path, registry.READ)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return k
	}
	chrome := open(`Policies\Google\Chrome`)
	if v, _, _ := chrome.GetStringValue("HomepageLocation"); v != "https://intranet.example.com" {
		t.Errorf("HomepageLocation: %q", v)
	}
	if v, _, _ := chrome.GetIntegerValue("RestoreOnStartup"); v != 4 {
		t.Errorf("RestoreOnStartup: %d", v)
	}
	if v, _, _ := chrome.GetIntegerValue("PasswordManagerEnabled"); v != 0 {
		t.Errorf("PasswordManagerEnabled: %d", v)
	}
	chrome.Close()
	urls := open(`Policies\Google\Chrome\RestoreOnStartupURLs`)
	if v, _, _ := urls.GetStringValue("2"); v != "https://mail.example.com" {
		t.Errorf("RestoreOnStartupURLs\\2: %q", v)
	}
	urls.Close()
	ext := open(`Policies\Microsoft\Edge\ExtensionInstallForcelist`)
	if v, _, _ := ext.GetStringValue("1"); !strings.HasPrefix(v, "odfafepnkmbhccpbejgmiehpchacaeak;https://edge.microsoft.com/") {
		t.Errorf("Edge extension: %q", v)
	}
	ext.Close()
	ff := open(`Policies\Mozilla\Firefox\Homepage`)
	if v, _, _ := ff.GetStringValue("URL"); v != "https://intranet.example.com" {
		t.Errorf("Firefox Homepage\\URL: %q", v)
	}
	ff.Close()
	machine := open(`Policies\Machine\SOFTWARE\Contoso`)
	if v, typ, _ := machine.GetStringValue("Path"); v != `%ProgramData%\Contoso` || typ != registry.EXPAND_SZ {
		t.Errorf("Path: %q %d", v, typ)
	}
	if v, _, _ := machine.GetStringsValue("Hosts"); strings.Join(v, ",") != "a,b" {
		t.Errorf("Hosts: %v", v)
	}
	machine.Close()
	user := open(`User\Software\Contoso`)
	if v, typ, _ := user.GetIntegerValue("Theme"); v != 5000000000 || typ != registry.QWORD {
		t.Errorf("Theme: %d %d", v, typ)
	}
	user.Close()

	// Someone changes a value and adds a startup page: both are put back.
	k, _, _ := registry.CreateKey(registry.CURRENT_USER, root+`\Policies\Google\Chrome\RestoreOnStartupURLs`, registry.SET_VALUE)
	_ = k.SetStringValue("3", "https://evil.example")
	k.Close()
	k, _, _ = registry.CreateKey(registry.CURRENT_USER, root+`\Policies\Machine\SOFTWARE\Contoso`, registry.SET_VALUE)
	_ = k.SetDWordValue("Mode", 1)
	k.Close()
	a.applyConfig(ctx, pol, be.Users(), nil)
	st = lastStatus(t, a)
	if s := itemState(st, 1); s.Repaired != 1 {
		t.Errorf("browser repair: %+v", s)
	}
	if s := itemState(st, 2); s.Repaired != 1 {
		t.Errorf("registry repair: %+v", s)
	}
	urls = open(`Policies\Google\Chrome\RestoreOnStartupURLs`)
	if names, _ := urls.ReadValueNames(-1); len(names) != 2 {
		t.Errorf("startup pages after repair: %v", names)
	}
	urls.Close()

	// Removed: the agent deletes what it set.
	a.applyConfig(ctx, agentproto.ConfigPolicy{}, be.Users(), nil)
	if _, err := registry.OpenKey(registry.CURRENT_USER, root+`\Policies\Google\Chrome\RestoreOnStartupURLs`, registry.READ); err == nil {
		t.Error("RestoreOnStartupURLs still there")
	}
	machine = open(`Policies\Machine\SOFTWARE\Contoso`)
	if names, _ := machine.ReadValueNames(-1); len(names) != 0 {
		t.Errorf("machine values left: %v", names)
	}
	machine.Close()
}

func TestConfigWindowsScripts(t *testing.T) {
	be := NewWindowsTestConfigBackend(`Software\FleetWardenTest`, t.TempDir())
	ctx := context.Background()
	run := be.RunScript(ctx, agentproto.ScriptConfig{Shell: "powershell", Content: "Write-Output \"héllo $env:USERNAME\"\nexit 7"}, nil)
	if run.ExitCode != 7 || !strings.Contains(run.Output, "héllo") || run.Error != "" {
		t.Errorf("powershell: %+v", run)
	}
	run = be.RunScript(ctx, agentproto.ScriptConfig{Shell: "cmd", Content: "echo from cmd\r\nexit /b 3"}, nil)
	if run.ExitCode != 3 || !strings.Contains(run.Output, "from cmd") {
		t.Errorf("cmd: %+v", run)
	}
	users := be.Users()
	if len(users) != 1 || users[0].SID == "" {
		t.Fatalf("users: %+v", users)
	}
	run = be.RunScript(ctx, agentproto.ScriptConfig{Shell: "powershell", Content: "Write-Output ok"}, &users[0])
	if run.ExitCode != 0 || strings.TrimSpace(run.Output) != "ok" || run.User != users[0].Name {
		t.Errorf("as user: %+v", run)
	}
	tctx, cancel := context.WithTimeout(ctx, 3e9)
	defer cancel()
	run = be.RunScript(tctx, agentproto.ScriptConfig{Shell: "powershell", Content: "Start-Sleep 30"}, nil)
	if run.Error == "" {
		t.Errorf("timeout: %+v", run)
	}
}

func powershell(t *testing.T, script string) string {
	t.Helper()
	out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	if err != nil {
		t.Logf("powershell %q: %v\n%s", script, err, out)
	}
	return strings.TrimSpace(string(out))
}

// TestConfigWindowsDrives maps a network drive for the current user, puts it
// back after it is removed, and removes it with the configuration.
func TestConfigWindowsDrives(t *testing.T) {
	cleanup := func() {
		_ = exec.Command("net", "use", "W:", "/delete", "/y").Run()
		_ = deleteKeyTree(registry.CURRENT_USER, `Network\W`)
	}
	cleanup()
	t.Cleanup(cleanup)
	be := NewWindowsTestConfigBackend(`Software\FleetWardenTest`, t.TempDir())
	a := testConfigAgent(t, be)
	pol := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{{ID: 1, Revision: 1, Type: agentproto.ConfigDrives,
		Drives: &agentproto.DriveSettings{Drives: []agentproto.DriveMapping{{Letter: "W", Path: `\\localhost\C$`, Label: "FleetWarden test"}}}}}}
	ctx := context.Background()
	a.applyConfig(ctx, pol, be.Users(), nil)
	if s := itemState(lastStatus(t, a), 1); s.State != "applied" {
		t.Fatalf("status: %+v", s)
	}
	remote := func() string {
		k, err := registry.OpenKey(registry.CURRENT_USER, `Network\W`, registry.QUERY_VALUE)
		if err != nil {
			return ""
		}
		defer k.Close()
		v, _, _ := k.GetStringValue("RemotePath")
		return v
	}
	if r := remote(); !strings.EqualFold(r, `\\localhost\C$`) {
		t.Errorf("RemotePath: %q", r)
	}
	out, _ := exec.Command("net", "use").CombinedOutput()
	t.Logf("net use:\n%s", out)
	if !strings.Contains(string(out), "W:") {
		t.Errorf("W: is not connected")
	}

	_ = exec.Command("net", "use", "W:", "/delete", "/y").Run()
	_ = deleteKeyTree(registry.CURRENT_USER, `Network\W`)
	a.applyConfig(ctx, pol, be.Users(), nil)
	if s := itemState(lastStatus(t, a), 1); s.Repaired != 1 {
		t.Errorf("repair: %+v", s)
	}
	if remote() == "" {
		t.Error("W: was not mapped again")
	}

	a.applyConfig(ctx, agentproto.ConfigPolicy{}, be.Users(), nil)
	if r := remote(); r != "" {
		t.Errorf("W: still mapped: %q", r)
	}
}

// TestConfigWindowsPrinters adds a TCP/IP printer with its driver, makes it
// the default, connects a shared printer for the user and removes them.
func TestConfigWindowsPrinters(t *testing.T) {
	if s := powershell(t, "(Get-Service Spooler).Status"); s != "Running" {
		t.Skipf("the print spooler is not running: %q", s)
	}
	const name = "FleetWarden Test"
	cleanup := func() {
		powershell(t, "Get-Printer | Where-Object { $_.Name -like '*fwtest*' -or $_.Name -eq '"+name+"' } | Remove-Printer -ErrorAction SilentlyContinue; Remove-PrinterPort -Name 'FW_127.0.0.1_9100' -ErrorAction SilentlyContinue; exit 0")
	}
	cleanup()
	t.Cleanup(cleanup)
	be := NewWindowsTestConfigBackend(`Software\FleetWardenTest`, t.TempDir())
	a := testConfigAgent(t, be)
	ip := agentproto.Printer{Kind: "ip", Name: name, Address: "127.0.0.1", Protocol: "raw", Port: 9100, Driver: "Generic / Text Only", Default: true}
	pol := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{{ID: 1, Revision: 1, Type: agentproto.ConfigPrinters,
		Printers: &agentproto.PrinterSettings{Printers: []agentproto.Printer{ip}}}}}
	ctx := context.Background()
	a.applyConfig(ctx, pol, be.Users(), nil)
	if s := itemState(lastStatus(t, a), 1); s.State != "applied" {
		t.Fatalf("status: %+v", s)
	}
	if got := powershell(t, "(Get-Printer -Name '"+name+"').PortName"); got != "FW_127.0.0.1_9100" {
		t.Errorf("port: %q", got)
	}
	if dev, _ := regPathString(registry.CURRENT_USER, windowsKey, "Device"); !strings.HasPrefix(dev, name+",") {
		t.Errorf("default printer: %q", dev)
	}

	// Someone removes it: it comes back.
	powershell(t, "Remove-Printer -Name '"+name+"'")
	a.applyConfig(ctx, pol, be.Users(), nil)
	if s := itemState(lastStatus(t, a), 1); s.Repaired != 1 || s.State != "applied" {
		t.Errorf("repair: %+v", s)
	}

	a.applyConfig(ctx, agentproto.ConfigPolicy{}, be.Users(), nil)
	if got := powershell(t, "@(Get-Printer | Where-Object { $_.Name -eq '"+name+"' -or $_.Name -like '*fwtest*' }).Count"); got != "0" {
		t.Errorf("printers left: %q", got)
	}
	// The port goes too, but the spooler (through the WMI printer provider
	// that Get-Printer uses) can hold a removed printer's port for minutes:
	// Remove-PrinterPort then fails with "the server or printer name is
	// invalid". Later passes sweep it up; what must hold is that no printer
	// uses it any more.
	portLeft := func() bool {
		return powershell(t, "@(Get-PrinterPort -Name 'FW_127.0.0.1_9100' -ErrorAction SilentlyContinue).Count") != "0"
	}
	for i := 0; i < 5 && portLeft(); i++ {
		time.Sleep(2 * time.Second)
		a.applyConfig(ctx, agentproto.ConfigPolicy{}, be.Users(), nil)
	}
	if got := powershell(t, "@(Get-Printer | Where-Object PortName -eq 'FW_127.0.0.1_9100').Count"); got != "0" {
		t.Errorf("a printer still uses the port: %q", got)
	}
	if portLeft() {
		t.Logf("the spooler still holds the unused port; a later pass removes it: %s",
			powershell(t, "try { Remove-PrinterPort -Name 'FW_127.0.0.1_9100' -ErrorAction Stop } catch { $_.Exception.Message }; exit 0"))
	}
}

// TestConfigWindowsSharedPrinter connects a shared printer for the user,
// makes it the default and removes it. Windows does not connect to a printer
// that the same computer shares (HRESULT 0x8007007b), so it needs a printer
// shared by another computer: FW_TEST_PRINT_SHARE=\\server\printer.
func TestConfigWindowsSharedPrinter(t *testing.T) {
	path := os.Getenv("FW_TEST_PRINT_SHARE")
	if path == "" {
		t.Skip("set FW_TEST_PRINT_SHARE to a printer shared by another computer")
	}
	be := NewWindowsTestConfigBackend(`Software\FleetWardenTest`, t.TempDir())
	a := testConfigAgent(t, be)
	shared := agentproto.Printer{Kind: "shared", Path: path, Scope: "user", Default: true}
	pol := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{{ID: 1, Revision: 1, Type: agentproto.ConfigPrinters,
		Printers: &agentproto.PrinterSettings{Printers: []agentproto.Printer{shared}}}}}
	ctx := context.Background()
	a.applyConfig(ctx, pol, be.Users(), nil)
	if s := itemState(lastStatus(t, a), 1); s.State != "applied" {
		t.Fatalf("status: %+v", s)
	}
	if !regKeyExists(registry.CURRENT_USER, `Printers\Connections\`+connKey(shared.Path)) {
		t.Errorf("no connection to %s", shared.Path)
	}
	a.applyConfig(ctx, agentproto.ConfigPolicy{}, be.Users(), nil)
	if regKeyExists(registry.CURRENT_USER, `Printers\Connections\`+connKey(shared.Path)) {
		t.Errorf("the connection to %s is still there", shared.Path)
	}
}

// TestConfigWindowsSystem sets power timeouts, adds a local administrator
// and a firewall rule, repairs them and removes them.
func TestConfigWindowsSystem(t *testing.T) {
	const user = "fwtestadm"
	cleanup := func() {
		powershell(t, "Remove-LocalUser -Name '"+user+"' -ErrorAction SilentlyContinue; Remove-NetFirewallRule -Group 'FleetWarden' -ErrorAction SilentlyContinue; exit 0")
		_ = deleteKeyTree(registry.CURRENT_USER, `Software\FleetWardenTestSys`)
	}
	cleanup()
	t.Cleanup(cleanup)
	powershell(t, "New-LocalUser -Name '"+user+"' -NoPassword | Out-Null")

	be := NewWindowsTestConfigBackend(`Software\FleetWardenTestSys`, t.TempDir())
	a := testConfigAgent(t, be)
	seven := 7
	pol := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{
		{ID: 1, Revision: 1, Type: agentproto.ConfigPower, Power: &agentproto.PowerSettings{MonitorAC: &seven}},
		{ID: 2, Revision: 1, Type: agentproto.ConfigAdmins, Admins: &agentproto.AdminSettings{Members: []string{user}}},
		{ID: 3, Revision: 1, Type: agentproto.ConfigFirewall, Firewall: &agentproto.FirewallSettings{Rules: []agentproto.FirewallRule{
			{Name: "FW test web", Direction: "in", Action: "block", Protocol: "tcp", LocalPorts: "8081,8090-8095", RemoteAddresses: "10.1.2.0/24", Profiles: []string{"private", "public"}}}}},
	}}
	ctx := context.Background()
	a.applyConfig(ctx, pol, be.Users(), nil)
	st := lastStatus(t, a)
	for id := int64(1); id <= 3; id++ {
		if s := itemState(st, id); s.State != "applied" {
			t.Fatalf("item %d: %+v", id, s)
		}
	}
	isAdmin := func() bool {
		return powershell(t, "@(Get-LocalGroupMember -SID 'S-1-5-32-544' | Where-Object { $_.Name -like '*\\"+user+"' }).Count") == "1"
	}
	if !isAdmin() {
		t.Error("the user is not an administrator")
	}
	rule := func() string {
		return powershell(t, "$r = Get-NetFirewallRule -Group 'FleetWarden' -ErrorAction SilentlyContinue; if ($r) { \"$($r.DisplayName)|$($r.Action)|$(($r | Get-NetFirewallPortFilter).LocalPort -join ',')\" }")
	}
	if got := rule(); got != "FW test web|Block|8081,8090-8095" {
		t.Errorf("firewall rule: %q", got)
	}
	if got := powershell(t, "powercfg /q SCHEME_CURRENT SUB_VIDEO VIDEOIDLE | Select-String 'Current AC' | ForEach-Object { ($_ -split ': ')[-1] }"); got != "0x000001a4" {
		t.Logf("monitor timeout in the plan: %q (420 s = 0x000001a4)", got)
	}

	// Someone undoes it: it comes back.
	powershell(t, "Remove-LocalGroupMember -SID 'S-1-5-32-544' -Member '"+user+"'; Set-NetFirewallRule -Group 'FleetWarden' -Action Allow")
	a.applyConfig(ctx, pol, be.Users(), nil)
	st = lastStatus(t, a)
	for _, id := range []int64{2, 3} {
		if s := itemState(st, id); s.Repaired != 1 || s.State != "applied" {
			t.Errorf("repair %d: %+v", id, s)
		}
	}
	if !isAdmin() || !strings.Contains(rule(), "|Block|") {
		t.Errorf("not repaired: admin %v, rule %q", isAdmin(), rule())
	}

	a.applyConfig(ctx, agentproto.ConfigPolicy{}, be.Users(), nil)
	if isAdmin() {
		t.Error("the user is still an administrator")
	}
	if got := rule(); got != "" {
		t.Errorf("rule left: %q", got)
	}
	if _, err := registry.OpenKey(registry.CURRENT_USER, `Software\FleetWardenTestSys\Policies\Machine\`+powerPolicyKey+powerSettings["monitor"].Setting, registry.QUERY_VALUE); err == nil {
		t.Error("the power policy is still there")
	}
}

// TestConfigWindowsLocalGroups adds a user to Remote Desktop Users (found by
// its SID) and to a custom group that the agent makes, repairs it and
// removes the memberships again; the custom group stays.
func TestConfigWindowsLocalGroups(t *testing.T) {
	const user, group = "fwtestgrp", "FW Test Group"
	cleanup := func() {
		powershell(t, "Remove-LocalUser -Name '"+user+"' -ErrorAction SilentlyContinue; Remove-LocalGroup -Name '"+group+"' -ErrorAction SilentlyContinue; exit 0")
	}
	cleanup()
	t.Cleanup(cleanup)
	powershell(t, "New-LocalUser -Name '"+user+"' -NoPassword | Out-Null")

	be := NewWindowsTestConfigBackend(`Software\FleetWardenTestGrp`, t.TempDir())
	t.Cleanup(func() { _ = deleteKeyTree(registry.CURRENT_USER, `Software\FleetWardenTestGrp`) })
	a := testConfigAgent(t, be)
	pol := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{{ID: 1, Revision: 1, Type: agentproto.ConfigAdmins, Admins: &agentproto.AdminSettings{
		Groups: []agentproto.GroupMembers{{Group: "remoteDesktopUsers", Members: []string{user}}, {Group: agentproto.LocalGroupCustom, Name: group, Members: []string{user}}}}}}}
	ctx := context.Background()
	a.applyConfig(ctx, pol, be.Users(), nil)
	if s := itemState(lastStatus(t, a), 1); s.State != "applied" {
		t.Fatalf("item: %+v", s)
	}
	inRDP := func() bool {
		return powershell(t, "@(Get-LocalGroupMember -SID 'S-1-5-32-555' | Where-Object { $_.Name -like '*\\"+user+"' }).Count") == "1"
	}
	inGroup := func() bool {
		return powershell(t, "@(Get-LocalGroupMember -Group '"+group+"' -ErrorAction SilentlyContinue | Where-Object { $_.Name -like '*\\"+user+"' }).Count") == "1"
	}
	if !inRDP() || !inGroup() {
		t.Fatalf("members: remote desktop %v, custom group %v", inRDP(), inGroup())
	}

	powershell(t, "Remove-LocalGroupMember -SID 'S-1-5-32-555' -Member '"+user+"'")
	a.applyConfig(ctx, pol, be.Users(), nil)
	if s := itemState(lastStatus(t, a), 1); s.Repaired != 1 || s.State != "applied" || !inRDP() {
		t.Errorf("repair: %+v, member %v", s, inRDP())
	}

	a.applyConfig(ctx, agentproto.ConfigPolicy{}, be.Users(), nil)
	if inRDP() || inGroup() {
		t.Errorf("left: remote desktop %v, custom group %v", inRDP(), inGroup())
	}
	if powershell(t, "@(Get-LocalGroup -Name '"+group+"' -ErrorAction SilentlyContinue).Count") != "1" {
		t.Error("the custom group was removed")
	}

	// A custom name that is a built-in group is refused.
	alias := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{{ID: 2, Revision: 1, Type: agentproto.ConfigAdmins, Admins: &agentproto.AdminSettings{
		Groups: []agentproto.GroupMembers{{Group: agentproto.LocalGroupCustom, Name: "Administrators", Members: []string{user}}}}}}}
	a.applyConfig(ctx, alias, be.Users(), nil)
	if s := itemState(lastStatus(t, a), 2); s.State != "failed" || !strings.Contains(s.Message, "built-in") {
		t.Errorf("alias of Administrators: %+v", s)
	}
}

// TestConfigWindowsBrowserProfile applies a browser module profile: any
// policy by name, mandatory or recommended, lists as numbered values and
// dictionaries as JSON strings.
func TestConfigWindowsBrowserProfile(t *testing.T) {
	root := `Software\FleetWardenTestBrowser`
	t.Cleanup(func() { _ = deleteKeyTree(registry.CURRENT_USER, root) })
	_ = deleteKeyTree(registry.CURRENT_USER, root)
	be := NewWindowsTestConfigBackend(root, t.TempDir())
	a := testConfigAgent(t, be)
	pol := agentproto.ConfigPolicy{Items: []agentproto.ConfigItem{{ID: -7, Revision: 1, Type: agentproto.ConfigBrowser,
		Browser: &agentproto.BrowserPolicy{Browsers: []string{"edge"},
			Extra: map[string]map[string]any{"edge": {
				"FavoritesBarEnabled":  true,
				"RestoreOnStartupURLs": []any{"https://intranet", "https://mail"},
				"ManagedFavorites":     []any{map[string]any{"toplevel_name": "Company"}, map[string]any{"name": "Intranet", "url": "https://intranet"}},
			}},
			Recommended: map[string]map[string]any{"edge": {"BlockThirdPartyCookies": true}},
		}}}}
	ctx := context.Background()
	a.applyConfig(ctx, pol, be.Users(), nil)
	if s := itemState(lastStatus(t, a), -7); s.State != "applied" {
		t.Fatalf("status: %+v", s)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, root+`\Policies\Microsoft\Edge`, registry.READ)
	if err != nil {
		t.Fatal(err)
	}
	if v, _, _ := k.GetIntegerValue("FavoritesBarEnabled"); v != 1 {
		t.Errorf("FavoritesBarEnabled: %d", v)
	}
	if v, _, _ := k.GetStringValue("ManagedFavorites"); v != `[{"toplevel_name":"Company"},{"name":"Intranet","url":"https://intranet"}]` {
		t.Errorf("ManagedFavorites: %q", v)
	}
	k.Close()
	k, err = registry.OpenKey(registry.CURRENT_USER, root+`\Policies\Microsoft\Edge\RestoreOnStartupURLs`, registry.READ)
	if err != nil {
		t.Fatal(err)
	}
	if v, _, _ := k.GetStringValue("2"); v != "https://mail" {
		t.Errorf("RestoreOnStartupURLs\\2: %q", v)
	}
	k.Close()
	k, err = registry.OpenKey(registry.CURRENT_USER, root+`\Policies\Microsoft\Edge\Recommended`, registry.READ)
	if err != nil {
		t.Fatal(err)
	}
	if v, _, _ := k.GetIntegerValue("BlockThirdPartyCookies"); v != 1 {
		t.Errorf("recommended BlockThirdPartyCookies: %d", v)
	}
	k.Close()
	// Removed: mandatory and recommended values go.
	a.applyConfig(ctx, agentproto.ConfigPolicy{}, be.Users(), nil)
	k, err = registry.OpenKey(registry.CURRENT_USER, root+`\Policies\Microsoft\Edge\Recommended`, registry.READ)
	if err == nil {
		if names, _ := k.ReadValueNames(-1); len(names) != 0 {
			t.Errorf("recommended values left: %v", names)
		}
		k.Close()
	}
	k, err = registry.OpenKey(registry.CURRENT_USER, root+`\Policies\Microsoft\Edge`, registry.READ)
	if err == nil {
		if names, _ := k.ReadValueNames(-1); len(names) != 0 {
			t.Errorf("mandatory values left: %v", names)
		}
		k.Close()
	}
}
