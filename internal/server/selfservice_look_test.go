package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func testLogo(t *testing.T, side int) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, side, side))); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestValidLook(t *testing.T) {
	for _, tc := range []struct {
		name string
		look ssLook
		code string
	}{
		{"defaults", ssLook{}, ""},
		{"bad language", ssLook{Language: "de"}, "invalid_language"},
		{"bad theme", ssLook{Theme: "blue"}, "invalid_theme"},
		{"bad tab", ssLook{StartTab: "chat"}, "invalid_start_tab"},
		{"bad colour", ssLook{AccentColor: "red"}, "invalid_color"},
		{"web link", ssLook{ContactURL: "https://intranet.example.com/it"}, ""},
		{"mail link", ssLook{ContactURL: "mailto:it@example.com"}, ""},
		{"phone link", ssLook{ContactURL: "tel:+31201234567"}, ""},
		{"file link", ssLook{ContactURL: "file:///C:/Windows/system32/cmd.exe"}, "invalid_contact_url"},
		{"script link", ssLook{ContactURL: "javascript:alert(1)"}, "invalid_contact_url"},
		{"no host", ssLook{ContactURL: "https://"}, "invalid_contact_url"},
		{"svg logo", ssLook{Logo: "data:image/svg+xml;base64,PHN2Zz4="}, "invalid_logo"},
		{"not a png", ssLook{Logo: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("hello"))}, "invalid_logo"},
		{"big logo", ssLook{Logo: testLogo(t, 2000)}, "invalid_logo"},
		{"logo", ssLook{Logo: testLogo(t, 64)}, ""},
	} {
		l := tc.look
		if code := validLook(&l); code != tc.code {
			t.Errorf("%s: got %q, want %q", tc.name, code, tc.code)
		}
		if tc.code == "" && (l.Language != "auto" || l.Theme != "system" || l.StartTab != "software") {
			t.Errorf("%s: defaults not set: %+v", tc.name, l)
		}
		if tc.name == "logo" && len(l.LogoRev) != 16 {
			t.Errorf("logo revision: %q", l.LogoRev)
		}
	}
}

// TestSelfServiceLook sets the look and adds programs in bulk, then checks
// what the tray gets: texts in the chosen language, colours, the logo only
// when the tray does not have it, and the featured item.
func TestSelfServiceLook(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()

	pkg := func(file, name, category string) store.SoftwarePackage {
		var up uploadResult
		if code := admin.upload(file, []byte("pretend MSI "+name), &up); code != 201 {
			t.Fatalf("upload %s: %d", file, code)
		}
		var p store.SoftwarePackage
		if code := admin.do("POST", "/api/v1/software/packages", map[string]any{"name": name, "source": "upload", "fileSha256": up.SHA256,
			"fileName": up.Name, "installerKind": "msi", "detectName": name, "category": category}, &p); code != 201 {
			t.Fatalf("package %s: %d", name, code)
		}
		return p
	}
	chrome := pkg("chrome.msi", "Chrome", "browser")
	reader := pkg("reader.msi", "Reader", "office")
	zoom := pkg("zoom.msi", "Zoom", "")

	// Bulk: the package category is used, a package already in the catalog is skipped.
	var one store.SelfServiceItem
	admin.do("POST", "/api/v1/selfservice/items", map[string]any{"packageId": zoom.ID, "category": "Meetings"}, &one)
	var bulk bulkItemsResult
	if code := admin.do("POST", "/api/v1/selfservice/items/bulk", map[string]any{"packageIds": []int64{chrome.ID, reader.ID, zoom.ID, chrome.ID},
		"featured": false}, &bulk); code != 201 || len(bulk.Added) != 2 || len(bulk.Skipped) != 1 || bulk.Skipped[0] != "Zoom" {
		t.Fatalf("bulk: %d %+v", code, bulk)
	}
	if bulk.Added[0].Category != "browser" || bulk.Added[1].Category != "office" {
		t.Errorf("bulk categories: %q %q", bulk.Added[0].Category, bulk.Added[1].Category)
	}
	if code := admin.do("POST", "/api/v1/selfservice/items/bulk", map[string]any{"packageIds": []int64{}}, nil); code != 400 {
		t.Errorf("empty bulk: %d", code)
	}
	if code := admin.do("POST", "/api/v1/selfservice/items/bulk", map[string]any{"packageIds": []int64{99999}}, nil); code != 400 {
		t.Errorf("unknown package: %d", code)
	}
	// Feature Reader through the item endpoint.
	readerItem := bulk.Added[1]
	var upd store.SelfServiceItem
	if code := admin.do("PUT", "/api/v1/selfservice/items/"+itoa(readerItem.ID), map[string]any{"category": "office", "featured": true}, &upd); code != 200 || !upd.Featured {
		t.Fatalf("feature: %d %+v", code, upd)
	}

	logo := testLogo(t, 48)
	var look ssLook
	if code := admin.do("PUT", "/api/v1/selfservice/look", map[string]any{"language": "nl", "theme": "dark", "accentColor": "#6D4AFF",
		"sidebarColor": "#0B1020", "title": "ACME IT", "managedBy": map[string]string{"en": "Managed by ACME IT", "nl": "Beheerd door ACME IT"},
		"contact": "020 123 4567", "contactUrl": "tel:+31201234567", "welcome": map[string]string{"en": "Pick what you need."}, "startTab": "help",
		"logo": logo, "featured": []int64{}}, &look); code != 200 {
		t.Fatalf("put look: %d", code)
	}
	if len(look.Featured) != 1 || look.Featured[0] != readerItem.ID || look.LogoRev == "" {
		t.Errorf("look after save: featured %v rev %q", look.Featured, look.LogoRev)
	}
	if code := admin.do("PUT", "/api/v1/selfservice/look", map[string]any{"contactUrl": "file:///C:/x"}, nil); code != 400 {
		t.Errorf("bad link: %d", code)
	}
	var list selfServiceItemsView
	admin.do("GET", "/api/v1/selfservice/items", nil, &list)
	for _, i := range list.Items {
		if i.Featured != (i.ID == readerItem.ID) {
			t.Errorf("featured in the list: %s %v", i.Name(), i.Featured)
		}
	}

	var grp store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Office", UpdateRing: 1}, &grp)
	_, info := e.createToken(admin, grp.ID)
	a := newTestAgent(t, e, info.Token, "PC-LOOK", false)
	a.Software, a.Notify, a.Minute = newFakeSoftware(), &fakeNotifier{}, 10*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "PC-LOOK")
	setPlatform(t, d.ID, "windows")

	ask := func(logoRev string) *agentproto.SelfServiceCatalog {
		t.Helper()
		var r agentproto.SelfServiceReply
		waitFor(t, "self-service reply", func() bool {
			r = a.SelfService(ctx, agentproto.SelfServiceRequest{Op: agentproto.SelfServiceOpCatalog, User: `CORP\jan`, Lang: "en-US", LogoRev: logoRev})
			return r.Error != agentproto.SelfServiceErrOffline && r.Error != agentproto.SelfServiceErrNoService
		})
		if r.Catalog == nil || r.Catalog.Look == nil {
			t.Fatalf("no look in the reply %+v", r)
		}
		return r.Catalog
	}
	c := ask("")
	l := c.Look
	// The user's Windows is English, but the IT department chose Dutch.
	if l.Language != "nl" || l.Theme != "dark" || l.ManagedBy != "Beheerd door ACME IT" || l.Welcome != "Pick what you need." || l.Title != "ACME IT" ||
		l.StartTab != "help" || l.Contact != "020 123 4567" || l.ContactURL != "tel:+31201234567" || l.SidebarColor != "#0B1020" {
		t.Errorf("look: %+v", l)
	}
	if c.AccentColor != "#6D4AFF" {
		t.Errorf("accent: %q", c.AccentColor)
	}
	if l.LogoRev != look.LogoRev || l.Logo == "" {
		t.Errorf("logo not sent: rev %q, %d bytes", l.LogoRev, len(l.Logo))
	}
	if i := findItem(c, "Reader"); !i.Featured {
		t.Errorf("Reader is featured: %+v", i)
	}
	if i := findItem(c, "Chrome"); i.Featured || i.Category != "Browsers" {
		t.Errorf("Chrome: %+v", i)
	}
	if i := findItem(c, "Zoom"); i.Category != "Meetings" {
		t.Errorf("own category kept: %+v", i)
	}
	if c := ask(look.LogoRev); c.Look.Logo != "" || c.Look.LogoRev != look.LogoRev {
		t.Errorf("logo sent again to a tray that has it")
	}

	// Removing an item takes it off the featured list.
	if code := admin.do("DELETE", "/api/v1/selfservice/items/"+itoa(readerItem.ID), nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	admin.do("GET", "/api/v1/selfservice/look", nil, &look)
	if len(look.Featured) != 0 {
		t.Errorf("featured after delete: %v", look.Featured)
	}
}
