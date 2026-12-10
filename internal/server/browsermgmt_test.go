//go:build linux

package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agent"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func TestBrowserProfiles(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedInAdmin()
	var grp store.DeviceGroup
	admin.do("POST", "/api/v1/groups", groupReq{Name: "Office", UpdateRing: 1}, &grp)

	// The catalog has both browsers in English and Dutch.
	var cat catalogView
	if code := admin.do("GET", "/api/v1/browsers/catalog/edge?lang=nl", nil, &cat); code != 200 || len(cat.Policies) < 400 || cat.Version == "" {
		t.Fatalf("edge catalog: %d %d", code, len(cat.Policies))
	}
	var fav catalogPolicyView
	if code := admin.do("GET", "/api/v1/browsers/catalog/edge/policies/ManagedFavorites?lang=nl", nil, &fav); code != 200 ||
		fav.Type != "json" || fav.Caption != "Favorieten configureren" || fav.Explain == "" {
		t.Errorf("ManagedFavorites: %d %+v", code, fav)
	}
	if code := admin.do("GET", "/api/v1/browsers/catalog/firefox", nil, nil); code != 404 {
		t.Errorf("firefox catalog: %d", code)
	}

	bad := []struct {
		name   string
		body   map[string]any
		code   string
		policy string
	}{
		{"no name", map[string]any{"browser": "edge"}, "invalid_name", ""},
		{"unknown browser", map[string]any{"name": "x", "browser": "opera"}, "invalid_browser", ""},
		{"bool as text", map[string]any{"name": "x", "browser": "edge", "policies": map[string]any{"FavoritesBarEnabled": map[string]any{"value": "yes"}}}, "expected_bool", "FavoritesBarEnabled"},
		{"unknown option", map[string]any{"name": "x", "browser": "chrome", "policies": map[string]any{"RestoreOnStartup": map[string]any{"value": 3}}}, "unknown_option", "RestoreOnStartup"},
		{"bad json", map[string]any{"name": "x", "browser": "chrome", "policies": map[string]any{"ManagedBookmarks": map[string]any{"value": "[{"}}}, "invalid_json", "ManagedBookmarks"},
		{"not recommendable", map[string]any{"name": "x", "browser": "chrome", "policies": map[string]any{"ExtensionInstallForcelist": map[string]any{"value": []string{"a"}, "level": "recommended"}}}, "not_recommendable", "ExtensionInstallForcelist"},
		{"bad name", map[string]any{"name": "x", "browser": "chrome", "policies": map[string]any{`..\Evil`: map[string]any{"value": true}}}, "invalid_policy_name", `..\Evil`},
		{"unknown group", map[string]any{"name": "x", "browser": "chrome", "groupIds": []int64{9999}}, "unknown_group", ""},
	}
	for _, b := range bad {
		var er struct{ Error, Detail string }
		if code := admin.do("POST", "/api/v1/browsers/profiles", b.body, &er); code != 400 || er.Error != b.code || er.Detail != b.policy {
			t.Errorf("%s: %d %+v", b.name, code, er)
		}
	}

	body := map[string]any{"name": "Office Edge", "browser": "edge", "groupIds": []int64{grp.ID}, "policies": map[string]any{
		"RestoreOnStartup":       map[string]any{"value": 4},
		"RestoreOnStartupURLs":   map[string]any{"value": []string{"https://intranet.example.com", " "}},
		"FavoritesBarEnabled":    map[string]any{"value": true},
		"ManagedFavorites":       map[string]any{"value": `[{"toplevel_name":"Company"},{"name":"Intranet","url":"https://intranet.example.com"}]`},
		"BlockThirdPartyCookies": map[string]any{"value": true, "level": "recommended"},
		"SomeFuturePolicy":       map[string]any{"value": 2},
	}}
	var p store.BrowserProfile
	if code := admin.do("POST", "/api/v1/browsers/profiles", body, &p); code != 201 || p.Revision != 1 || len(p.Policies) != 6 {
		t.Fatalf("create: %d %+v", code, p)
	}
	if code := admin.do("POST", "/api/v1/browsers/profiles", body, nil); code != 409 {
		t.Errorf("duplicate: %d", code)
	}
	if v := p.Policies["RestoreOnStartupURLs"].Value.([]any); len(v) != 1 {
		t.Errorf("empty list entries kept: %v", v)
	}
	if _, ok := p.Policies["ManagedFavorites"].Value.([]any); !ok {
		t.Errorf("JSON text not parsed: %#v", p.Policies["ManagedFavorites"].Value)
	}

	// A Linux device in the group writes the policies.
	_, info := e.createToken(admin, grp.ID)
	root := t.TempDir()
	a := newTestAgent(t, e, info.Token, "LNX-BRW1", false)
	a.Config = agent.NewUnixConfigBackend(root, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	d := e.onlineDevice(admin, "LNX-BRW1")

	view := func() browserProfileView {
		var v browserProfileView
		if code := admin.do("GET", fmt.Sprintf("/api/v1/browsers/profiles/%d", p.ID), nil, &v); code != 200 {
			t.Fatalf("profile: %d", code)
		}
		return v
	}
	waitFor(t, "profile applied", func() bool {
		v := view()
		return len(v.Devices) == 1 && v.Devices[0].State == "applied" && v.Devices[0].Revision == 1
	})
	managed := filepath.Join(root, "etc/opt/edge/policies/managed/fleetwarden.json")
	raw, err := os.ReadFile(managed)
	if err != nil || !strings.Contains(string(raw), `"FavoritesBarEnabled": true`) || !strings.Contains(string(raw), `"toplevel_name": "Company"`) ||
		!strings.Contains(string(raw), `"SomeFuturePolicy": 2`) || strings.Contains(string(raw), "BlockThirdPartyCookies") {
		t.Fatalf("managed: %s %v", raw, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "etc/opt/edge/policies/recommended/fleetwarden.json")); !strings.Contains(string(raw), `"BlockThirdPartyCookies": true`) {
		t.Errorf("recommended: %s", raw)
	}
	var dv struct{ Items []store.DeviceBrowserState }
	if code := admin.do("GET", "/api/v1/devices/"+d.ID+"/browser-profiles", nil, &dv); code != 200 || len(dv.Items) != 1 || dv.Items[0].ProfileName != "Office Edge" {
		t.Errorf("device profiles: %d %+v", code, dv)
	}
	var list browserProfileList
	if code := admin.do("GET", "/api/v1/browsers/profiles", nil, &list); code != 200 || len(list.Items) != 1 || list.Items[0].Applied != 1 || list.Versions["chrome"] == "" {
		t.Errorf("list: %d %+v", code, list)
	}

	// A change raises the revision and reaches the device.
	body["policies"].(map[string]any)["FavoritesBarEnabled"] = map[string]any{"value": false}
	if code := admin.do("PUT", fmt.Sprintf("/api/v1/browsers/profiles/%d", p.ID), body, &p); code != 200 || p.Revision != 2 {
		t.Fatalf("update: %d %+v", code, p)
	}
	waitFor(t, "revision 2", func() bool { v := view(); return v.Devices[0].Revision == 2 && v.Devices[0].State == "applied" })
	if raw, _ := os.ReadFile(managed); !strings.Contains(string(raw), `"FavoritesBarEnabled": false`) {
		t.Errorf("after update: %s", raw)
	}
	if code := admin.do("PUT", fmt.Sprintf("/api/v1/browsers/profiles/%d", p.ID), map[string]any{"name": "x", "browser": "chrome"}, nil); code != 400 {
		t.Errorf("browser change: %d", code)
	}

	// Technicians and read-only users cannot change profiles.
	tech := e.newUserClient(admin, "tech", "technician")
	if code := tech.do("POST", "/api/v1/browsers/profiles", body, nil); code != 403 {
		t.Errorf("technician create: %d", code)
	}
	if code := tech.do("GET", "/api/v1/browsers/profiles", nil, nil); code != 200 {
		t.Errorf("technician list: %d", code)
	}

	// Deleted: the agent removes the policies.
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/browsers/profiles/%d", p.ID), nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	waitFor(t, "policies removed", func() bool { _, err := os.Stat(managed); return os.IsNotExist(err) })
}
