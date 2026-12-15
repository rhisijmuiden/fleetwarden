package osdeploy

import (
	"strings"
	"testing"
)

// TestUnattendAutopilotHandover: with the hand-over OOBE is not skipped and
// no local account is made; the agent is still installed in specialize.
func TestUnattendAutopilotHandover(t *testing.T) {
	u := Unattend{ComputerName: "PC-01", TimeZone: "W. Europe Standard Time", UILanguage: "en-US", UserLocale: "nl-NL",
		InputLocale: "0409:00020409", AdminUser: "fwadmin", AdminPassword: "Secret-123", InstallCommand: InstallCommand}
	normal, err := u.XML()
	if err != nil || !strings.Contains(normal, "<LocalAccounts>") || !strings.Contains(normal, "HideOnlineAccountScreens") {
		t.Fatalf("normal unattend: %v\n%s", err, normal)
	}
	u.AutopilotHandover, u.AdminPassword = true, ""
	x, err := u.XML()
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"<LocalAccounts>", "<OOBE>", "HideOnlineAccountScreens", "AdministratorPassword"} {
		if strings.Contains(x, bad) {
			t.Errorf("hand-over unattend holds %s:\n%s", bad, x)
		}
	}
	if !strings.Contains(x, "Install the FleetWarden agent") || !strings.HasSuffix(x, "</unattend>\n") ||
		!strings.Contains(x, `<settings pass="oobeSystem">`) {
		t.Errorf("hand-over unattend:\n%s", x)
	}
	u.JoinDomain, u.Domain, u.DomainUser, u.DomainPassword = true, "corp.example", "join", "pw"
	if _, err := u.XML(); err == nil {
		t.Error("a hand-over with a domain join was accepted")
	}
}
