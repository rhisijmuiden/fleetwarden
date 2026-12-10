// Package m365 builds Office Deployment Tool (ODT) configurations for
// Microsoft 365 Apps. Devices install straight from Microsoft's Office CDN:
// the agent downloads the signed ODT setup.exe and runs
// "setup.exe /configure configuration.xml" with the XML built here.
package m365

import (
	"encoding/xml"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// Products that can be installed. The suites take ExcludeApps.
var Products = []string{
	"O365ProPlusRetail",            // Microsoft 365 Apps for enterprise
	"O365ProPlusEEANoTeamsRetail",  // Microsoft 365 Apps for enterprise (EEA, no Teams)
	"O365BusinessRetail",           // Microsoft 365 Apps for business
	"O365BusinessEEANoTeamsRetail", // Microsoft 365 Apps for business (EEA, no Teams)
	"VisioProRetail",
	"VisioStdRetail",
	"ProjectProRetail",
	"ProjectStdRetail",
}

// Suite reports whether a product is a Microsoft 365 Apps suite.
func Suite(product string) bool { return strings.HasPrefix(product, "O365") }

// Channels are the update channels, newest builds first.
var Channels = []string{"Current", "MonthlyEnterprise", "SemiAnnual", "CurrentPreview", "SemiAnnualPreview", "BetaChannel"}

// Apps can be left out of a suite (ODT ExcludeApp IDs).
var Apps = []string{"Access", "Excel", "Groove", "Lync", "OneDrive", "OneNote", "Outlook", "OutlookForWindows", "PowerPoint", "Publisher", "Teams", "Word"}

// Update modes.
const (
	// UpdatesMicrosoft lets Office update itself from the CDN on its channel.
	UpdatesMicrosoft = "microsoft"
	// UpdatesFleetWarden turns automatic updates off; FleetWarden brings
	// devices to a pinned version, or to the newest version that has been
	// out for DelayDays.
	UpdatesFleetWarden = "fleetwarden"
)

// MatchOS installs the language of Windows.
const MatchOS = "MatchOS"

// Config is the Microsoft 365 Apps part of a package.
type Config struct {
	Products         []string `json:"products"`
	Channel          string   `json:"channel"`
	Arch             string   `json:"arch"` // "64" or "32"
	Languages        []string `json:"languages"`
	ExcludeApps      []string `json:"excludeApps"`
	RemoveMSI        bool     `json:"removeMsi"`
	SharedComputer   bool     `json:"sharedComputer"`
	ForceAppShutdown bool     `json:"forceAppShutdown"`
	Updates          string   `json:"updates"`
	// Version pins a build (16.0.x.y) in FleetWarden mode; empty follows the
	// channel after DelayDays.
	Version   string `json:"version"`
	DelayDays int    `json:"delayDays"`
	// Target is the build devices are brought to in FleetWarden mode; the
	// server keeps it (Version, or the followed release).
	Target string `json:"target"`
}

var (
	langRE    = regexp.MustCompile(`^[a-z]{2,3}(-[a-z]{2,4}){1,2}$`)
	versionRE = regexp.MustCompile(`^16\.0\.\d{4,6}\.\d{1,6}$`)
)

// ValidVersion reports whether v is a Microsoft 365 Apps build number.
func ValidVersion(v string) bool { return versionRE.MatchString(v) }

// Errors of Check; the server maps them to API codes.
var (
	ErrProducts  = errors.New("invalid_m365_products")
	ErrChannel   = errors.New("invalid_m365_channel")
	ErrLanguages = errors.New("invalid_m365_languages")
	ErrApps      = errors.New("invalid_m365_apps")
	ErrUpdates   = errors.New("invalid_m365_updates")
)

// Normalize fills defaults and drops duplicates.
func (c *Config) Normalize() {
	if c.Arch == "" {
		c.Arch = "64"
	}
	if c.Channel == "" {
		c.Channel = "MonthlyEnterprise"
	}
	if c.Updates == "" {
		c.Updates = UpdatesMicrosoft
	}
	if len(c.Languages) == 0 {
		c.Languages = []string{MatchOS}
	}
	for i, l := range c.Languages {
		if !strings.EqualFold(l, MatchOS) {
			c.Languages[i] = strings.ToLower(strings.TrimSpace(l))
		} else {
			c.Languages[i] = MatchOS
		}
	}
	c.Products = dedupe(c.Products)
	c.Languages = dedupe(c.Languages)
	c.ExcludeApps = dedupe(c.ExcludeApps)
	c.Version = strings.TrimSpace(c.Version)
	if c.Updates == UpdatesMicrosoft {
		c.Version, c.DelayDays, c.Target = "", 0, ""
	} else if c.Version != "" {
		c.Target, c.DelayDays = c.Version, 0
	}
}

func dedupe(in []string) []string {
	out := []string{}
	for _, v := range in {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// Check validates a normalized config.
func (c Config) Check() error {
	if len(c.Products) == 0 || len(c.Products) > 4 {
		return ErrProducts
	}
	suites := 0
	for _, p := range c.Products {
		if !slices.Contains(Products, p) {
			return ErrProducts
		}
		if Suite(p) {
			suites++
		}
	}
	if suites > 1 {
		return ErrProducts
	}
	if !slices.Contains(Channels, c.Channel) || (c.Arch != "64" && c.Arch != "32") {
		return ErrChannel
	}
	if len(c.Languages) > 20 {
		return ErrLanguages
	}
	for i, l := range c.Languages {
		if l == MatchOS && i > 0 {
			return ErrLanguages // MatchOS must come first (it sets the UI language)
		}
		if l != MatchOS && !langRE.MatchString(l) {
			return ErrLanguages
		}
	}
	for _, a := range c.ExcludeApps {
		if !slices.Contains(Apps, a) {
			return ErrApps
		}
	}
	if len(c.ExcludeApps) == len(Apps) {
		return ErrApps
	}
	switch c.Updates {
	case UpdatesMicrosoft:
	case UpdatesFleetWarden:
		if c.Version != "" && !ValidVersion(c.Version) {
			return ErrUpdates
		}
		if c.DelayDays < 0 || c.DelayDays > 90 {
			return ErrUpdates
		}
		if c.Target != "" && !ValidVersion(c.Target) {
			return ErrUpdates
		}
	default:
		return ErrUpdates
	}
	return nil
}

type xmlConfig struct {
	XMLName    xml.Name      `xml:"Configuration"`
	Add        xmlAdd        `xml:"Add"`
	Properties []xmlProperty `xml:"Property"`
	Updates    xmlUpdates    `xml:"Updates"`
	RemoveMSI  *struct{}     `xml:"RemoveMSI"`
	Display    xmlDisplay    `xml:"Display"`
}

type xmlAdd struct {
	Edition  string       `xml:"OfficeClientEdition,attr"`
	Channel  string       `xml:"Channel,attr"`
	Version  string       `xml:"Version,attr,omitempty"`
	Products []xmlProduct `xml:"Product"`
}

type xmlProduct struct {
	ID        string        `xml:"ID,attr"`
	Languages []xmlLanguage `xml:"Language"`
	Exclude   []xmlID       `xml:"ExcludeApp"`
}

type xmlLanguage struct {
	ID       string `xml:"ID,attr"`
	Fallback string `xml:"Fallback,attr,omitempty"`
}

type xmlID struct {
	ID string `xml:"ID,attr"`
}

type xmlProperty struct {
	Name  string `xml:"Name,attr"`
	Value string `xml:"Value,attr"`
}

type xmlUpdates struct {
	Enabled string `xml:"Enabled,attr"`
	Channel string `xml:"Channel,attr,omitempty"`
}

type xmlDisplay struct {
	Level      string `xml:"Level,attr"`
	AcceptEULA string `xml:"AcceptEULA,attr"`
}

// XML returns configuration.xml for installing (or updating to Target).
func (c Config) XML() string {
	x := xmlConfig{
		Add:     xmlAdd{Edition: c.Arch, Channel: c.Channel},
		Display: xmlDisplay{Level: "None", AcceptEULA: "TRUE"},
	}
	if c.Updates == UpdatesFleetWarden {
		x.Add.Version = c.Target
		x.Updates = xmlUpdates{Enabled: "FALSE"}
	} else {
		x.Updates = xmlUpdates{Enabled: "TRUE", Channel: c.Channel}
	}
	for _, p := range c.Products {
		xp := xmlProduct{ID: p}
		for _, l := range c.Languages {
			xl := xmlLanguage{ID: l}
			if l == MatchOS {
				xl.Fallback = "en-us"
			}
			xp.Languages = append(xp.Languages, xl)
		}
		if Suite(p) {
			for _, a := range c.ExcludeApps {
				xp.Exclude = append(xp.Exclude, xmlID{a})
			}
		}
		x.Add.Products = append(x.Add.Products, xp)
	}
	if c.SharedComputer {
		x.Properties = append(x.Properties, xmlProperty{"SharedComputerLicensing", "1"})
	}
	if c.ForceAppShutdown {
		x.Properties = append(x.Properties, xmlProperty{"FORCEAPPSHUTDOWN", "TRUE"})
	}
	if c.RemoveMSI {
		x.RemoveMSI = &struct{}{}
	}
	out, _ := xml.MarshalIndent(x, "", "  ")
	return string(out) + "\n"
}

// ClickToRunKey holds the configuration of an installed Microsoft 365 Apps.
const ClickToRunKey = `HKLM\SOFTWARE\Microsoft\Office\ClickToRun\Configuration`

// DetectRules say when a device has the config: every product installed,
// and in FleetWarden mode at least the target build.
func (c Config) DetectRules() []agentproto.DetectRule {
	var rules []agentproto.DetectRule
	for _, p := range c.Products {
		rules = append(rules, agentproto.DetectRule{Type: agentproto.RuleRegistry, Key: ClickToRunKey, Value: "ProductReleaseIds",
			Op: agentproto.OpContains, Data: p})
	}
	if c.Updates == UpdatesFleetWarden && c.Target != "" {
		rules = append(rules, agentproto.DetectRule{Type: agentproto.RuleRegistry, Key: ClickToRunKey, Value: "VersionToReport",
			Op: agentproto.OpAtLeast, Data: c.Target})
	}
	return rules
}
