// Command browsercatalog turns the Group Policy templates (ADMX with English
// and Dutch ADML) of Chrome or Edge into the catalog that the browser module
// embeds. Run it through scripts/update-browser-catalog.sh, which downloads
// the templates first.
//
//	go run ./tools/browsercatalog -browser chrome -version 159.0.8154.59 \
//	    -admx chrome.admx -en en-US/chrome.adml -nl nl-NL/chrome.adml \
//	    -out internal/browsercatalog/data/chrome.json.gz
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/rhisijmuiden/fleetwarden/internal/browsercatalog"
)

// ---- ADMX ----

type admx struct {
	Categories []admxCategory `xml:"categories>category"`
	Policies   []admxPolicy   `xml:"policies>policy"`
}

type admxCategory struct {
	Name        string  `xml:"name,attr"`
	DisplayName string  `xml:"displayName,attr"`
	Parent      admxRef `xml:"parentCategory"`
}

type admxRef struct {
	Ref string `xml:"ref,attr"`
}

type admxPolicy struct {
	Name         string        `xml:"name,attr"`
	Class        string        `xml:"class,attr"`
	DisplayName  string        `xml:"displayName,attr"`
	ExplainText  string        `xml:"explainText,attr"`
	Key          string        `xml:"key,attr"`
	ValueName    string        `xml:"valueName,attr"`
	Parent       admxRef       `xml:"parentCategory"`
	SupportedOn  admxRef       `xml:"supportedOn"`
	EnabledValue *admxValue    `xml:"enabledValue"`
	Elements     *admxElements `xml:"elements"`
}

type admxValue struct {
	Decimal *struct {
		Value string `xml:"value,attr"`
	} `xml:"decimal"`
	String *string `xml:"string"`
}

type admxElements struct {
	Items []admxElement `xml:",any"`
}

type admxElement struct {
	XMLName  xml.Name
	ID       string     `xml:"id,attr"`
	MinValue string     `xml:"minValue,attr"`
	MaxValue string     `xml:"maxValue,attr"`
	Items    []admxItem `xml:"item"`
}

type admxItem struct {
	DisplayName string    `xml:"displayName,attr"`
	Value       admxValue `xml:"value"`
}

// ---- ADML ----

type adml struct {
	Strings []struct {
		ID   string `xml:"id,attr"`
		Text string `xml:",chardata"`
	} `xml:"resources>stringTable>string"`
}

// readXML reads a template, which Edge ships as UTF-16.
func readXML(path string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(raw) >= 2 && raw[0] == 0xff && raw[1] == 0xfe {
		u := make([]uint16, 0, len(raw)/2)
		for i := 2; i+1 < len(raw); i += 2 {
			u = append(u, uint16(raw[i])|uint16(raw[i+1])<<8)
		}
		raw = []byte(string(utf16.Decode(u)))
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	// encoding/xml only reads UTF-8; the content is UTF-8 by now.
	raw = regexp.MustCompile(`(?i)encoding="utf-(16|8)"`).ReplaceAll(raw, nil)
	return xml.Unmarshal(raw, v)
}

func loadStrings(path string) (map[string]string, error) {
	var d adml
	if err := readXML(path, &d); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(d.Strings))
	for _, s := range d.Strings {
		out[s.ID] = strings.TrimSpace(strings.ReplaceAll(s.Text, "\r\n", "\n"))
	}
	return out, nil
}

// ---- conversion ----

var (
	refRe     = regexp.MustCompile(`^\$\(string\.(.+)\)$`)
	sinceRe   = regexp.MustCompile(`_V(\d+)$`)
	exampleRe = regexp.MustCompile(`(?s)Example value:\s*\n?(.*?)(?:\n\s*\n\s*Compact example value:|$)`)
	// Sentences that say a policy only works on managed (domain) PCs.
	domainRe = regexp.MustCompile(`(?i)(only available on (Windows )?instances that are joined to a Microsoft® Active Directory|available only on Windows instances that are joined to a Microsoft Active Directory)`)
)

type gen struct {
	browser string
	en, nl  map[string]string
}

func (g *gen) text(ref string) browsercatalog.Text {
	m := refRe.FindStringSubmatch(ref)
	if m == nil {
		return browsercatalog.Text{EN: ref}
	}
	t := browsercatalog.Text{EN: g.en[m[1]], NL: g.nl[m[1]]}
	if t.NL == t.EN {
		t.NL = ""
	}
	return t
}

func value(v admxValue) (any, bool) {
	switch {
	case v.Decimal != nil:
		n, err := strconv.ParseInt(v.Decimal.Value, 10, 64)
		return n, err == nil
	case v.String != nil:
		return *v.String, true
	}
	return nil, false
}

// example finds the vendor's example value in the English help text.
func example(explain, typ string) any {
	m := exampleRe.FindStringSubmatch(explain)
	if m == nil {
		return nil
	}
	s := strings.TrimSpace(m[1])
	if s == "" {
		return nil
	}
	switch typ {
	case browsercatalog.TypeJSON:
		var v any
		if json.Unmarshal([]byte(s), &v) == nil {
			return v
		}
	case browsercatalog.TypeInt, browsercatalog.TypeEnum:
		if n, err := strconv.ParseInt(strings.Fields(s)[0], 10, 64); err == nil {
			return n
		}
		if typ == browsercatalog.TypeEnum {
			return strings.Trim(strings.Fields(s)[0], `"`)
		}
	case browsercatalog.TypeBool:
		return nil
	case browsercatalog.TypeString:
		return strings.SplitN(s, "\n", 2)[0]
	case browsercatalog.TypeList:
		var out []any
		for _, l := range strings.Split(s, "\n") {
			l = strings.TrimSpace(l)
			// "\Software\Policies\...\1 = "value"" on Windows examples
			if i := strings.Index(l, `= "`); i >= 0 {
				l = strings.TrimSuffix(l[i+3:], `"`)
			}
			if l != "" {
				out = append(out, l)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

func looksJSON(ex string) bool {
	m := exampleRe.FindStringSubmatch(ex)
	if m == nil {
		return false
	}
	s := strings.TrimSpace(m[1])
	if !strings.HasPrefix(s, "{") && !strings.HasPrefix(s, "[") {
		return false
	}
	var v any
	return json.Unmarshal([]byte(s), &v) == nil
}

func (g *gen) convert(x admx, removedCats map[string]bool) ([]browsercatalog.Category, []browsercatalog.Policy) {
	var cats []browsercatalog.Category
	for _, c := range x.Categories {
		if strings.HasSuffix(c.Name, "_recommended") || removedCats[c.Name] {
			continue
		}
		cats = append(cats, browsercatalog.Category{ID: c.Name, Parent: c.Parent.Ref, Name: g.text(c.DisplayName)})
	}
	// The root categories ("Google Chrome", "Microsoft Edge") have no
	// parent we know of; drop the reference to the vendor root.
	known := map[string]bool{}
	for _, c := range cats {
		known[c.ID] = true
	}
	for i := range cats {
		if !known[cats[i].Parent] {
			cats[i].Parent = ""
		}
	}

	recommended := map[string]bool{}
	for _, p := range x.Policies {
		if base, ok := strings.CutSuffix(p.Name, "_recommended"); ok {
			recommended[base] = true
		}
	}
	var out []browsercatalog.Policy
	for _, p := range x.Policies {
		if strings.HasSuffix(p.Name, "_recommended") || removedCats[p.Parent.Ref] {
			continue
		}
		if strings.HasPrefix(p.SupportedOn.Ref, "OBSOLETE") {
			continue
		}
		caption := g.text(p.DisplayName)
		explain := g.text(p.ExplainText)
		pol := browsercatalog.Policy{
			Name:        p.Name,
			Category:    p.Parent.Ref,
			Caption:     caption,
			Explain:     explain,
			Recommended: recommended[p.Name],
			Scope:       strings.ToLower(p.Class),
			DomainOnly:  domainRe.MatchString(explain.EN),
		}
		if m := sinceRe.FindStringSubmatch(p.SupportedOn.Ref); m != nil {
			pol.Since = m[1]
		}
		lc := strings.ToLower(caption.EN)
		if p.Parent.Ref == "DeprecatedPolicies" || strings.Contains(lc, "(deprecated)") {
			pol.Deprecated = true
		}
		if strings.Contains(lc, "(obsolete)") {
			continue
		}
		switch {
		case p.Elements == nil || len(p.Elements.Items) == 0:
			if p.EnabledValue == nil {
				log.Printf("skip %s: no value", p.Name)
				continue
			}
			pol.Type = browsercatalog.TypeBool
		case len(p.Elements.Items) > 1:
			log.Printf("skip %s: %d elements", p.Name, len(p.Elements.Items))
			continue
		default:
			e := p.Elements.Items[0]
			switch e.XMLName.Local {
			case "decimal":
				pol.Type = browsercatalog.TypeInt
				if n, err := strconv.ParseInt(e.MinValue, 10, 64); err == nil {
					pol.Min = &n
				}
				if n, err := strconv.ParseInt(e.MaxValue, 10, 64); err == nil {
					pol.Max = &n
				}
			case "enum":
				pol.Type = browsercatalog.TypeEnum
				for _, it := range e.Items {
					v, ok := value(it.Value)
					if !ok {
						continue
					}
					pol.Options = append(pol.Options, browsercatalog.Option{Value: v, Label: g.text(it.DisplayName)})
				}
			case "text", "multiText":
				pol.Type = browsercatalog.TypeString
				if looksJSON(explain.EN) {
					pol.Type = browsercatalog.TypeJSON
				}
			case "list":
				pol.Type = browsercatalog.TypeList
			default:
				log.Printf("skip %s: element %s", p.Name, e.XMLName.Local)
				continue
			}
		}
		pol.Example = example(explain.EN, pol.Type)
		out = append(out, pol)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	// Keep only categories that hold policies (directly or below).
	used := map[string]bool{}
	parent := map[string]string{}
	for _, c := range cats {
		parent[c.ID] = c.Parent
	}
	for _, p := range out {
		for c := p.Category; c != "" && !used[c]; c = parent[c] {
			used[c] = true
		}
	}
	kept := cats[:0]
	for _, c := range cats {
		if used[c.ID] {
			kept = append(kept, c)
		}
	}
	return kept, out
}

func main() {
	var (
		browser = flag.String("browser", "", "chrome or edge")
		version = flag.String("version", "", "browser version of the templates")
		admxF   = flag.String("admx", "", "ADMX file")
		enF     = flag.String("en", "", "English ADML file")
		nlF     = flag.String("nl", "", "Dutch ADML file")
		outF    = flag.String("out", "", "output .json.gz")
	)
	flag.Parse()
	if err := run(*browser, *version, *admxF, *enF, *nlF, *outF); err != nil {
		log.Fatal(err)
	}
}

func run(browser, version, admxF, enF, nlF, outF string) error {
	if browser != browsercatalog.Chrome && browser != browsercatalog.Edge {
		return errors.New("-browser must be chrome or edge")
	}
	var x admx
	if err := readXML(admxF, &x); err != nil {
		return fmt.Errorf("%s: %w", admxF, err)
	}
	en, err := loadStrings(enF)
	if err != nil {
		return fmt.Errorf("%s: %w", enF, err)
	}
	nl, err := loadStrings(nlF)
	if err != nil {
		return fmt.Errorf("%s: %w", nlF, err)
	}
	g := &gen{browser: browser, en: en, nl: nl}
	removed := map[string]bool{"RemovedPolicies": true}
	cats, pols := g.convert(x, removed)
	c := browsercatalog.Catalog{Browser: browser, Version: version, Categories: cats, Policies: pols}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	enc := json.NewEncoder(zw)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(c); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := os.WriteFile(outF, buf.Bytes(), 0o644); err != nil {
		return err
	}
	types := map[string]int{}
	for _, p := range pols {
		types[p.Type]++
	}
	fmt.Printf("%s %s: %d policies %v, %d categories, %d bytes\n", browser, version, len(pols), types, len(cats), buf.Len())
	return nil
}
