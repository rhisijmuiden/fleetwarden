package browsercatalog

import "testing"

func TestCatalogs(t *testing.T) {
	for _, b := range Browsers {
		c, err := Get(b)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Policies) < 400 || len(c.Categories) < 10 || c.Version == "" {
			t.Errorf("%s: %d policies, %d categories, version %q", b, len(c.Policies), len(c.Categories), c.Version)
		}
		cats := map[string]bool{}
		for _, cat := range c.Categories {
			cats[cat.ID] = true
		}
		for _, p := range c.Policies {
			if p.Caption.EN == "" || !cats[p.Category] || p.Type == "" {
				t.Errorf("%s %s: caption %q category %q type %q", b, p.Name, p.Caption.EN, p.Category, p.Type)
			}
			if p.Type == TypeEnum && len(p.Options) == 0 {
				t.Errorf("%s %s: enum without options", b, p.Name)
			}
		}
		for name, typ := range map[string]string{"RestoreOnStartupURLs": TypeList, "BlockThirdPartyCookies": TypeBool, "RestoreOnStartup": TypeEnum, "HomepageLocation": TypeString} {
			if p, ok := c.Policy(name); !ok || p.Type != typ || p.Caption.NL == "" {
				t.Errorf("%s %s: %+v", b, name, p)
			}
		}
	}
	c, _ := Get(Edge)
	if p, _ := c.Policy("ManagedFavorites"); p == nil || p.Type != TypeJSON || p.Example == nil {
		t.Errorf("ManagedFavorites: %+v", p)
	}
	c, _ = Get(Chrome)
	if p, _ := c.Policy("HomepageLocation"); p == nil || !p.DomainOnly || !p.Recommended {
		t.Errorf("Chrome HomepageLocation: %+v", p)
	}
}
