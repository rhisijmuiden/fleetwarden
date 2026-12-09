package m365

import (
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

func TestConfigXML(t *testing.T) {
	c := Config{Products: []string{"O365ProPlusRetail", "VisioProRetail"}, Languages: []string{"nl-NL", "en-us"},
		ExcludeApps: []string{"Groove", "Lync"}, RemoveMSI: true, SharedComputer: true}
	c.Normalize()
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	x := c.XML()
	for _, want := range []string{
		`<Add OfficeClientEdition="64" Channel="MonthlyEnterprise">`,
		`<Product ID="O365ProPlusRetail">`, `<Language ID="nl-nl"></Language>`, `<ExcludeApp ID="Groove"></ExcludeApp>`,
		`<Product ID="VisioProRetail">`, `<Property Name="SharedComputerLicensing" Value="1"></Property>`,
		`<Updates Enabled="TRUE" Channel="MonthlyEnterprise"></Updates>`, `<RemoveMSI></RemoveMSI>`,
		`<Display Level="None" AcceptEULA="TRUE"></Display>`,
	} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %s in\n%s", want, x)
		}
	}
	// Visio takes no exclusions.
	if i := strings.Index(x, `VisioProRetail`); strings.Contains(x[i:], "ExcludeApp") {
		t.Errorf("ExcludeApp on Visio:\n%s", x)
	}
	var back struct{ XMLName xml.Name }
	if err := xml.Unmarshal([]byte(x), &back); err != nil || back.XMLName.Local != "Configuration" {
		t.Errorf("not valid XML: %v", err)
	}
	if r := c.DetectRules(); len(r) != 2 || r[1].Data != "VisioProRetail" || r[0].Op != agentproto.OpContains {
		t.Errorf("rules %+v", r)
	}

	m := Config{Products: []string{"O365BusinessRetail"}, Updates: UpdatesFleetWarden, Version: "16.0.20625.20206"}
	m.Normalize()
	if err := m.Check(); err != nil {
		t.Fatal(err)
	}
	x = m.XML()
	if !strings.Contains(x, `Version="16.0.20625.20206"`) || !strings.Contains(x, `<Updates Enabled="FALSE">`) ||
		!strings.Contains(x, `<Language ID="MatchOS" Fallback="en-us">`) {
		t.Errorf("managed:\n%s", x)
	}
	if r := m.DetectRules(); len(r) != 2 || r[1].Value != "VersionToReport" || r[1].Op != agentproto.OpAtLeast {
		t.Errorf("managed rules %+v", r)
	}
}

func TestConfigCheck(t *testing.T) {
	bad := map[string]Config{
		"no products":    {},
		"two suites":     {Products: []string{"O365ProPlusRetail", "O365BusinessRetail"}},
		"unknown":        {Products: []string{"Office2010"}},
		"channel":        {Products: []string{"O365ProPlusRetail"}, Channel: "Broad"},
		"arch":           {Products: []string{"O365ProPlusRetail"}, Arch: "arm"},
		"language":       {Products: []string{"O365ProPlusRetail"}, Languages: []string{"dutch"}},
		"matchos second": {Products: []string{"O365ProPlusRetail"}, Languages: []string{"nl-nl", "MatchOS"}},
		"app":            {Products: []string{"O365ProPlusRetail"}, ExcludeApps: []string{"Paint"}},
		"all apps":       {Products: []string{"O365ProPlusRetail"}, ExcludeApps: Apps},
		"updates":        {Products: []string{"O365ProPlusRetail"}, Updates: "wsus"},
		"version":        {Products: []string{"O365ProPlusRetail"}, Updates: UpdatesFleetWarden, Version: "17.1"},
		"delay":          {Products: []string{"O365ProPlusRetail"}, Updates: UpdatesFleetWarden, DelayDays: 400},
		"injection":      {Products: []string{"O365ProPlusRetail"}, Languages: []string{`nl-nl"/><x`}},
	}
	for name, c := range bad {
		c.Normalize()
		if c.Check() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	ok := Config{Products: []string{"ProjectProRetail"}, Updates: UpdatesMicrosoft, Version: "16.0.1.1", DelayDays: 3}
	ok.Normalize()
	if err := ok.Check(); err != nil || ok.Version != "" || ok.DelayDays != 0 {
		t.Errorf("microsoft mode keeps no version: %v %+v", err, ok)
	}
}

const feed = `[{"channelId":"Current","officeVersions":[
 {"legacyVersion":"16.0.20625.20174","releaseVersion":"2611","availabilityDate":"2026-12-01T22:11:33Z"},
 {"legacyVersion":"16.0.20625.20206","releaseVersion":"2611","availabilityDate":"2026-12-08T13:55:05Z"},
 {"legacyVersion":"bogus","availabilityDate":"2026-12-09T00:00:00Z"}]},
 {"channelId":"SemiAnnual","officeVersions":[]}]`

func TestReleases(t *testing.T) {
	rel, err := ParseReleases(strings.NewReader(feed))
	if err != nil {
		t.Fatal(err)
	}
	if len(rel["Current"]) != 2 || rel["Current"][0].Version != "16.0.20625.20206" {
		t.Fatalf("%+v", rel)
	}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	if v := rel.Follow("Current", 0, now); v != "16.0.20625.20206" {
		t.Errorf("newest: %s", v)
	}
	if v := rel.Follow("Current", 3, now); v != "16.0.20625.20174" {
		t.Errorf("3 days: %s", v)
	}
	if v := rel.Follow("Current", 30, now); v != "" {
		t.Errorf("30 days: %s", v)
	}
	if _, err := ParseReleases(strings.NewReader(`[]`)); err == nil {
		t.Error("empty feed")
	}
}
