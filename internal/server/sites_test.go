package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agent"
	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/distproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

func testSites() []siteNet {
	return toSiteNets([]store.Site{
		{ID: 1, Name: "Head office", Subnets: []string{"10.0.0.0/16"}, ServerLocation: true},
		{ID: 2, Name: "Amsterdam", Subnets: []string{"10.1.0.0/16", "198.51.100.0/24"}},
		{ID: 3, Name: "Amsterdam floor 5", Subnets: []string{"10.1.5.0/24"}},
	})
}

func TestMatchSite(t *testing.T) {
	sites := testSites()
	id := func(local []string, remote string) int64 {
		i, _ := matchSite(sites, local, remote)
		if i < 0 {
			return 0
		}
		return sites[i].ID
	}
	if got := id([]string{"10.1.2.3"}, "10.0.0.9"); got != 2 {
		t.Errorf("local beats remote: %d", got)
	}
	if got := id([]string{"192.168.1.4"}, "198.51.100.7"); got != 2 {
		t.Errorf("remote when no local matches: %d", got)
	}
	if got := id([]string{"10.1.5.20"}, ""); got != 3 {
		t.Errorf("most specific wins: %d", got)
	}
	if got := id([]string{"192.168.1.4", "10.1.5.20", "10.1.0.1"}, ""); got != 3 {
		t.Errorf("most specific over all local addresses: %d", got)
	}
	if got := id([]string{"172.16.0.1"}, "203.0.113.1"); got != 0 {
		t.Errorf("no match: %d", got)
	}
	if got := id(nil, "garbage"); got != 0 {
		t.Errorf("bad address: %d", got)
	}
}

func TestPreviewSite(t *testing.T) {
	one, two := int64(1), int64(2)
	devs := []store.DeviceAddr{
		{ID: "a", Hostname: "A", LocalIPs: []string{"10.1.7.1"}, SiteID: &two},
		{ID: "b", Hostname: "B", LocalIPs: []string{"10.1.5.1"}, SiteID: nil},
		{ID: "c", Hostname: "C", LocalIPs: []string{"10.0.0.1"}, SiteID: &one},
	}
	// A new site for 10.1.7.0/24 takes A from Amsterdam.
	p := previewSite(testSites(), 0, []string{"10.1.7.0/24"}, devs)
	if p.Devices != 1 || p.Moves != 1 || len(p.Sample) != 1 || p.Sample[0].FromSite != "Amsterdam" || p.Sample[0].IP != "10.1.7.1" {
		t.Fatalf("new site: %+v", p)
	}
	// Amsterdam without its subnets holds nothing.
	if p := previewSite(testSites(), 2, nil, devs); p.Devices != 0 {
		t.Fatalf("emptied site: %+v", p)
	}
}

func TestSitesAPI(t *testing.T) {
	e := newEnv(t)
	t.Cleanup(e.srv.bgCancel)
	admin, _ := e.signedInAdmin()
	var apiErr apiErr
	if code := admin.do("POST", "/api/v1/sites", siteReq{Name: " "}, &apiErr); code != 400 || apiErr.Error != "invalid_name" {
		t.Errorf("empty name: %d %+v", code, apiErr)
	}
	if code := admin.do("POST", "/api/v1/sites", siteReq{Name: "X", Subnets: []string{"10.0.0.0/33"}}, &apiErr); code != 400 || apiErr.Error != "invalid_subnet" {
		t.Errorf("bad subnet: %d %+v", code, apiErr)
	}
	many := []string{}
	for i := range 51 {
		many = append(many, fmt.Sprintf("10.%d.0.0/16", i))
	}
	if code := admin.do("POST", "/api/v1/sites", siteReq{Name: "X", Subnets: many}, &apiErr); code != 400 || apiErr.Error != "invalid_subnet" {
		t.Errorf("too many subnets: %d %+v", code, apiErr)
	}
	var hq, ams store.Site
	if code := admin.do("POST", "/api/v1/sites", siteReq{Name: "Head office", Subnets: []string{"127.0.0.0/8"}, ServerLocation: true}, &hq); code != 201 ||
		!hq.ServerLocation || !slices.Equal(hq.Subnets, []string{"127.0.0.0/8"}) {
		t.Fatalf("create: %d %+v", code, hq)
	}
	if code := admin.do("POST", "/api/v1/sites", siteReq{Name: "head OFFICE"}, &apiErr); code != 409 || apiErr.Error != "name_taken" {
		t.Errorf("name taken: %d %+v", code, apiErr)
	}
	if code := admin.do("POST", "/api/v1/sites", siteReq{Name: "Amsterdam", Subnets: []string{"127.0.0.1/8"}}, &apiErr); code != 409 || apiErr.Error != "subnet_in_use" {
		t.Errorf("subnet in use: %d %+v", code, apiErr)
	}
	// Overlapping prefixes are fine; the server location moves.
	if code := admin.do("POST", "/api/v1/sites", siteReq{Name: "Amsterdam", Subnets: []string{"127.0.0.0/16"}, ServerLocation: true}, &ams); code != 201 {
		t.Fatalf("overlap: %d", code)
	}
	ro := e.newUserClient(admin, "reader", "readonly")
	if code := ro.do("GET", "/api/v1/sites", nil, nil); code != 200 {
		t.Errorf("read-only list: %d", code)
	}
	if code := ro.do("POST", "/api/v1/sites/preview", sitePreviewReq{}, nil); code != 403 {
		t.Errorf("read-only preview: %d", code)
	}
	var list siteListView
	if code := admin.do("GET", "/api/v1/sites", nil, &list); code != 200 || len(list.Sites) != 2 || list.Sites[1].ServerLocation || !list.Sites[0].ServerLocation {
		t.Fatalf("list: %d %+v", code, list)
	}

	// A device on 127.0.0.1 lands on the most specific site.
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-SITE", false)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go a.Run(ctx) //nolint:errcheck
	dev := e.onlineDevice(admin, "PC-SITE")
	waitFor(t, "site", func() bool {
		d, _ := e.st.DeviceByID(ctx, dev.ID)
		return d.SiteID != nil // the remote address 127.0.0.1, unless a local address matches
	})
	var got store.Device
	admin.do("GET", "/api/v1/devices/"+dev.ID, nil, &got)
	if got.SiteID == nil || got.SiteName == nil || got.ManagedBy == nil || got.ManagedBy.Kind != "server" {
		t.Fatalf("device: %+v %+v", got.SiteName, got.ManagedBy)
	}
	var dl deviceList
	if admin.do("GET", fmt.Sprintf("/api/v1/devices?site=%d", *got.SiteID), nil, &dl); dl.Total != 1 {
		t.Errorf("site filter: %d", dl.Total)
	}
	if admin.do("GET", "/api/v1/devices?site=none", nil, &dl); dl.Total != 0 {
		t.Errorf("site=none: %d", dl.Total)
	}
	var pv sitePreviewView
	if code := admin.do("POST", "/api/v1/sites/preview", sitePreviewReq{Subnets: []string{"127.0.0.1"}}, &pv); code != 200 ||
		pv.Devices != 1 || pv.Moves != 1 || pv.Sample[0].FromSite != *got.SiteName {
		t.Errorf("preview: %d %+v", code, pv)
	}
	if code := admin.do("POST", "/api/v1/sites/preview", sitePreviewReq{Subnets: []string{"bad"}}, &apiErr); code != 400 || apiErr.Error != "invalid_subnet" {
		t.Errorf("preview bad subnet: %d %+v", code, apiErr)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/sites/%d", *got.SiteID), nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/sites/%d", *got.SiteID), nil, &apiErr); code != 404 || apiErr.Error != "not_found" {
		t.Errorf("delete again: %d %+v", code, apiErr)
	}
}

func TestEndpointsMessage(t *testing.T) {
	e := newEnv(t)
	t.Cleanup(e.srv.bgCancel)
	admin, _ := e.signedInAdmin()
	var hq, ams store.Site
	admin.do("POST", "/api/v1/sites", siteReq{Name: "Head office", Subnets: []string{"10.0.0.0/16"}, ServerLocation: true}, &hq)
	admin.do("POST", "/api/v1/sites", siteReq{Name: "Amsterdam", Subnets: []string{"10.1.0.0/16"}}, &ams)
	ep := e.srv.endpointsMessage(context.Background())
	if len(ep.Routes) != 1 || len(ep.Routes[0].URLs) != 0 || ep.Routes[0].Subnets[0] != "10.0.0.0/16" || ep.Pins != nil {
		t.Fatalf("without satellites: %+v", ep)
	}
}

// TestSatelliteRelay runs an agent through a satellite server's tunnel and
// falls back to the main server when the satellite stops relaying.
func TestSatelliteRelay(t *testing.T) {
	e := newEnv(t)
	t.Cleanup(e.srv.bgCancel)
	admin, _ := e.signedInAdmin()
	var ams store.Site
	if code := admin.do("POST", "/api/v1/sites", siteReq{Name: "Amsterdam", Subnets: []string{"10.9.0.0/16"}}, &ams); code != 201 {
		t.Fatalf("site: %d", code)
	}
	var created distTokenView
	if code := admin.do("POST", "/api/v1/distribution", distReq{Name: "sat-ams", SiteID: &ams.ID}, &created); code != 201 ||
		created.Server.SiteID == nil || created.Server.SiteName != "Amsterdam" || !created.Server.Relay {
		t.Fatalf("create: %d %+v", code, created.Server)
	}
	id := created.Server.ID
	td := startDist(t, e, created.Token)
	waitFor(t, "online", func() bool { return e.distState(admin, id).State == "online" })
	var v distView
	if code := admin.do("PUT", fmt.Sprintf("/api/v1/distribution/%d", id), distReq{Name: "sat-ams", URL: td.ts.URL, SiteID: &ams.ID}, &v); code != 200 {
		t.Fatalf("set url: %d", code)
	}
	waitFor(t, "tunnel", func() bool {
		if !td.srv.TunnelConnected() {
			_ = td.srv.Report(context.Background())
		}
		tv := e.distState(admin, id).Tunnel
		return tv != nil && tv.Connected
	})
	ep := e.srv.endpointsMessage(context.Background())
	if len(ep.Routes) != 1 || !slices.Equal(ep.Routes[0].URLs, []string{td.ts.URL}) || ep.Pins[td.ts.URL] != e.distState(admin, id).CertSHA256 {
		t.Fatalf("endpoints: %+v", ep)
	}

	// The satellite relays agent paths, never the distribution server's own.
	insecure := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // test server
	res, err := insecure.Get(td.ts.URL + agentproto.PathHello)
	if err != nil {
		t.Fatal(err)
	}
	var hello agentproto.Hello
	_ = json.NewDecoder(res.Body).Decode(&hello)
	res.Body.Close()
	if res.StatusCode != 200 || string(hello.ServerPublicKey) != string(e.srv.agentPublicKey()) {
		t.Fatalf("hello through the satellite: %d", res.StatusCode)
	}
	for _, p := range []string{distproto.PathManifest, "/agent/v1/%2e%2e/api/v1/version", "/api/v1/version"} {
		if res, err := insecure.Get(td.ts.URL + p); err != nil || res.StatusCode != 404 {
			t.Errorf("%s through the satellite: %v %v", p, res.StatusCode, err)
		} else {
			res.Body.Close()
		}
	}

	// An agent at the site learns the route, then connects through the satellite.
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-AMS", false)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	actx, acancel := context.WithCancel(ctx)
	go a.Run(actx) //nolint:errcheck
	dev := e.onlineDevice(admin, "PC-AMS")
	waitFor(t, "routes saved", func() bool {
		cfg, _ := agent.LoadConfig(a.ConfigPath)
		return len(cfg.EndpointRoutes) == 1 && cfg.EndpointPins[td.ts.URL] != ""
	})
	acancel()
	waitFor(t, "offline", func() bool { return !e.srv.hub.online(dev.ID) })

	a2 := &agent.Agent{ConfigPath: a.ConfigPath, StateDir: t.TempDir(), Collect: fakeInventory("PC-AMS"), Drivers: &fakeDrivers{},
		LocalAddrs: func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("10.9.1.1")} }}
	go a2.Run(ctx) //nolint:errcheck
	waitFor(t, "via satellite", func() bool {
		mb := e.srv.hub.managedBy(dev.ID)
		return mb != nil && mb.Kind == "satellite" && mb.ID == id && mb.Name == "sat-ams"
	})
	if tv := e.distState(admin, id).Tunnel; tv == nil || tv.Agents != 1 || tv.Sockets < 1 || tv.Requests < 1 {
		t.Errorf("tunnel counts: %+v", tv)
	}
	waitFor(t, "via recorded", func() bool {
		d, _ := e.st.DeviceByID(ctx, dev.ID)
		return d.ViaDistributionID != nil && *d.ViaDistributionID == id
	})

	// Relay off: the tunnel closes and the agent falls back to the main server.
	if code := admin.do("PUT", fmt.Sprintf("/api/v1/distribution/%d", id), map[string]any{"name": "sat-ams", "url": td.ts.URL, "siteId": ams.ID,
		"relay": false}, &v); code != 200 || v.Relay || v.Tunnel != nil {
		t.Fatalf("relay off: %d %+v", code, v)
	}
	deadline := time.Now().Add(45 * time.Second)
	for {
		mb := e.srv.hub.managedBy(dev.ID)
		if mb != nil && mb.Kind == "server" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no fallback to the main server: %+v", mb)
		}
		time.Sleep(100 * time.Millisecond)
	}
	waitFor(t, "via cleared", func() bool {
		d, _ := e.st.DeviceByID(ctx, dev.ID)
		return d.ViaDistributionID == nil
	})
	if ep := e.srv.endpointsMessage(ctx); len(ep.Routes) != 0 {
		t.Errorf("route without a relaying satellite: %+v", ep.Routes)
	}
}
