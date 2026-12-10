// Package swtemplates holds software templates: tested recipes (installer,
// silent options, detection, removal, settable options) that fill in a
// package of the software library. Built-in templates ship with
// FleetWarden (builtin.json); administrators save their own.
package swtemplates

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/m365"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// Text is a translated string: "en" and "nl".
type Text map[string]string

// Option types.
const (
	OptionBool   = "bool"
	OptionSelect = "select"
	OptionText   = "text"
)

// Option is a setting of a template. A bool option adds Args to the
// install arguments when on. A select or text option replaces {key} in the
// template's fields, and adds Args (with {key} replaced) when it has a value.
type Option struct {
	Key     string   `json:"key"`
	Type    string   `json:"type"`
	Label   Text     `json:"label"`
	Hint    Text     `json:"hint,omitempty"`
	Default string   `json:"default"`
	Choices []Choice `json:"choices,omitempty"`
	Args    string   `json:"args,omitempty"`
}

// Choice is a value of a select option.
type Choice struct {
	Value string `json:"value"`
	Label Text   `json:"label"`
}

// Template is a recipe for a package.
type Template struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Publisher   string `json:"publisher"`
	Category    string `json:"category"`
	Description Text   `json:"description"`
	// Notes explain what to watch out for (shown with the template).
	Notes   Text   `json:"notes,omitempty"`
	Website string `json:"website,omitempty"`
	Builtin bool   `json:"builtin"`

	Source         string                  `json:"source"` // winget, url, upload, script
	WingetID       string                  `json:"wingetId,omitempty"`
	DownloadURL    string                  `json:"downloadUrl,omitempty"`
	FileName       string                  `json:"fileName,omitempty"`
	InstallerKind  string                  `json:"installerKind,omitempty"`
	InstallArgs    string                  `json:"installArgs,omitempty"`
	InstallCommand string                  `json:"installCommand,omitempty"`
	Script         string                  `json:"script,omitempty"`
	PreScript      string                  `json:"preScript,omitempty"`
	PostScript     string                  `json:"postScript,omitempty"`
	UninstallArgs  string                  `json:"uninstallArgs,omitempty"`
	DetectName     string                  `json:"detectName,omitempty"`
	ProductCode    string                  `json:"productCode,omitempty"`
	SuccessCodes   []int                   `json:"successCodes,omitempty"`
	RebootCodes    []int                   `json:"rebootCodes,omitempty"`
	DetectRules    []agentproto.DetectRule `json:"detectRules,omitempty"`
	Requirements   agentproto.Requirements `json:"requirements"`
	TimeoutMinutes int                     `json:"timeoutMinutes,omitempty"`
	Options        []Option                `json:"options,omitempty"`
	// Office is the Microsoft 365 Apps configuration of source m365.
	Office *m365.Config `json:"office,omitempty"`
}

//go:embed builtin.json
var builtinJSON []byte

var builtin []Template

func init() {
	if err := json.Unmarshal(builtinJSON, &builtin); err != nil {
		panic("swtemplates: builtin.json: " + err.Error())
	}
	for i := range builtin {
		builtin[i].Builtin = true
		if err := builtin[i].Check(); err != nil {
			panic("swtemplates: " + builtin[i].Key + ": " + err.Error())
		}
	}
	sort.SliceStable(builtin, func(i, j int) bool { return strings.ToLower(builtin[i].Name) < strings.ToLower(builtin[j].Name) })
}

// Builtin returns the templates that ship with FleetWarden.
func Builtin() []Template {
	out := make([]Template, len(builtin))
	copy(out, builtin)
	return out
}

// BuiltinByKey returns a built-in template.
func BuiltinByKey(key string) (Template, bool) {
	for _, t := range builtin {
		if t.Key == key {
			return t, true
		}
	}
	return Template{}, false
}

var (
	keyRE      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	optKeyRE   = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]{0,30}$`)
	textValRE  = regexp.MustCompile(`^[A-Za-z0-9 ._:/@+=,{}-]{0,200}$`)
	selectValR = regexp.MustCompile(`^[A-Za-z0-9 ._:/@+=,-]{0,100}$`)
)

// ErrInvalid wraps every validation error.
var ErrInvalid = errors.New("invalid template")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Check validates the shape of a template (the package it makes is
// validated like any package when it is saved).
func (t *Template) Check() error {
	t.Name = strings.TrimSpace(t.Name)
	switch {
	case !keyRE.MatchString(t.Key):
		return invalid("key must be lowercase letters, digits and dashes")
	case t.Name == "" || len(t.Name) > 200:
		return invalid("name is required")
	case len(t.Options) > 20:
		return invalid("too many options")
	}
	switch t.Source {
	case store.SourceWinget, store.SourceURL, store.SourceUpload, store.SourceScript:
		t.Office = nil
	case store.SourceM365:
		if t.Office == nil {
			return invalid("a Microsoft 365 template needs its configuration")
		}
		c := *t.Office
		c.Normalize()
		if err := c.Check(); err != nil {
			return invalid("Microsoft 365: %s", err)
		}
	default:
		return invalid("unknown source %q", t.Source)
	}
	seen := map[string]bool{}
	for _, o := range t.Options {
		if !optKeyRE.MatchString(o.Key) || seen[o.Key] {
			return invalid("option key %q", o.Key)
		}
		seen[o.Key] = true
		switch o.Type {
		case OptionBool:
			if o.Default != "" && o.Default != "true" && o.Default != "false" {
				return invalid("option %s: default must be true or false", o.Key)
			}
		case OptionSelect:
			if len(o.Choices) == 0 {
				return invalid("option %s has no choices", o.Key)
			}
			ok := false
			for _, c := range o.Choices {
				if !selectValR.MatchString(c.Value) {
					return invalid("option %s: choice %q", o.Key, c.Value)
				}
				ok = ok || c.Value == o.Default
			}
			if !ok {
				return invalid("option %s: the default is not a choice", o.Key)
			}
		case OptionText:
			if !textValRE.MatchString(o.Default) {
				return invalid("option %s: default %q", o.Key, o.Default)
			}
		default:
			return invalid("option %s: unknown type %q", o.Key, o.Type)
		}
	}
	return nil
}

// Package makes the package of a template with these option values
// (missing values take the default). The package is not saved.
func (t Template) Package(values map[string]string) (store.SoftwarePackage, error) {
	repl := map[string]string{}
	var extra []string
	for _, o := range t.Options {
		v, ok := values[o.Key]
		if !ok {
			v = o.Default
		}
		v = strings.TrimSpace(v)
		switch o.Type {
		case OptionBool:
			if v != "" && v != "true" && v != "false" {
				return store.SoftwarePackage{}, invalid("option %s must be true or false", o.Key)
			}
			if v == "true" && o.Args != "" {
				extra = append(extra, o.Args)
			}
		case OptionSelect:
			found := false
			for _, c := range o.Choices {
				found = found || c.Value == v
			}
			if !found {
				return store.SoftwarePackage{}, invalid("option %s: %q is not a choice", o.Key, v)
			}
		case OptionText:
			if !textValRE.MatchString(v) || strings.ContainsAny(v, "{}") {
				return store.SoftwarePackage{}, invalid("option %s: only letters, digits and . _ : / @ + = , - are allowed", o.Key)
			}
		}
		if o.Type != OptionBool {
			repl["{"+o.Key+"}"] = v
			if v != "" && o.Args != "" {
				extra = append(extra, o.Args)
			}
		}
	}
	sub := func(s string) string {
		for k, v := range repl {
			s = strings.ReplaceAll(s, k, v)
		}
		return s
	}
	args := strings.TrimSpace(strings.Join(append([]string{t.InstallArgs}, extra...), " "))
	rules := make([]agentproto.DetectRule, len(t.DetectRules))
	for i, r := range t.DetectRules {
		r.Name, r.Path, r.Key, r.Value, r.Data, r.Version, r.Script = sub(r.Name), sub(r.Path), sub(r.Key), sub(r.Value), sub(r.Data), sub(r.Version), sub(r.Script)
		rules[i] = r
	}
	desc := t.Description["en"]
	p := store.SoftwarePackage{
		Name: sub(t.Name), Publisher: t.Publisher, Description: desc, Platform: "windows", Source: t.Source,
		WingetID: sub(t.WingetID), DownloadURL: sub(t.DownloadURL), FileName: sub(t.FileName), InstallerKind: t.InstallerKind,
		InstallArgs: sub(args), InstallCommand: sub(t.InstallCommand), Script: sub(t.Script), PreScript: sub(t.PreScript),
		PostScript: sub(t.PostScript), UninstallArgs: sub(t.UninstallArgs), DetectName: sub(t.DetectName), ProductCode: t.ProductCode,
		SuccessCodes: append([]int{}, t.SuccessCodes...), RebootCodes: append([]int{}, t.RebootCodes...), DetectRules: rules,
		Requirements: t.Requirements, TimeoutMinutes: t.TimeoutMinutes, Category: t.Category, TemplateKey: t.Key,
		AnyHash: t.Source == store.SourceURL,
	}
	if p.TimeoutMinutes == 0 {
		p.TimeoutMinutes = 60
	}
	if t.Source == store.SourceScript {
		p.InstallerKind = agentproto.KindScript
	}
	if t.Office != nil {
		c := *t.Office
		c.Products = append([]string{}, c.Products...)
		c.Languages = append([]string{}, c.Languages...)
		c.ExcludeApps = append([]string{}, c.ExcludeApps...)
		p.Office, p.InstallerKind, p.AnyHash = &c, agentproto.KindODT, true
	}
	return p, nil
}

// FromPackage turns a package into an own template (to reuse or export).
func FromPackage(key string, p store.SoftwarePackage) Template {
	return Template{Key: key, Name: p.Name, Publisher: p.Publisher, Category: p.Category, Description: Text{"en": p.Description, "nl": p.Description},
		Source: p.Source, WingetID: p.WingetID, DownloadURL: p.DownloadURL, FileName: p.FileName, InstallerKind: p.InstallerKind,
		InstallArgs: p.InstallArgs, InstallCommand: p.InstallCommand, Script: p.Script, PreScript: p.PreScript, PostScript: p.PostScript,
		UninstallArgs: p.UninstallArgs, DetectName: p.DetectName, ProductCode: p.ProductCode, SuccessCodes: p.SuccessCodes,
		RebootCodes: p.RebootCodes, DetectRules: p.DetectRules, Requirements: p.Requirements, TimeoutMinutes: p.TimeoutMinutes,
		Office: officeTemplate(p.Office)}
}

// Export is the file format of exported templates.
type Export struct {
	Format    string     `json:"format"` // "fleetwarden-software-templates"
	Version   int        `json:"version"`
	Templates []Template `json:"templates"`
}

// ExportFormat names the export file format.
const ExportFormat = "fleetwarden-software-templates"

// officeTemplate copies a package's Office config without the build the
// server picked.
func officeTemplate(c *m365.Config) *m365.Config {
	if c == nil {
		return nil
	}
	x := *c
	x.Target = ""
	return &x
}
