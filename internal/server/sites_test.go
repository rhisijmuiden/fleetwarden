package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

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
	for _, wide := range [][]string{{"0.0.0.0/0"}, {"::/0"}, {"10.0.0.0/7"}, {"fd00::/15"}} {
		if code := admin.do("POST", "/api/v1/sites", siteReq{Name: "Wide", Subnets: wide}, &apiErr); code != 400 || apiErr.Error != "invalid_subnet" {
			t.Errorf("%v: %d %+v", wide, code, apiErr)
		}
	}
	ro := e.newUserClient(admin, "reader", "readonly")
	// Without settings.manage: ids, names and device counts only.
	var roList struct {
		Sites             []map[string]any `json:"sites"`
		UnassignedDevices *int             `json:"unassignedDevices"`
	}
	if code := ro.do("GET", "/api/v1/sites", nil, &roList); code != 200 || len(roList.Sites) != 2 || roList.UnassignedDevices == nil {
		t.Errorf("read-only list: %d %+v", code, roList)
	}
	for _, st := range roList.Sites {
		if len(st) != 3 || st["id"] == nil || st["name"] == nil || st["devices"] == nil {
			t.Errorf("read-only site: %v", st)
		}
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

// TestSatelliteTunnelReplay: the tunnel signature travels in the query, so
// it can end up in a reverse proxy's access log. Within its five minutes it
// must not open a second tunnel, which would replace the satellite's own.
func TestSatelliteTunnelReplay(t *testing.T) {
	e := newEnv(t)
	t.Cleanup(e.srv.bgCancel)
	admin, _ := e.signedInAdmin()
	var created distTokenView
	if code := admin.do("POST", "/api/v1/distribution", distReq{Name: "sat-replay"}, &created); code != 201 {
		t.Fatalf("create: %d", code)
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	raw, _ := json.Marshal(distproto.EnrollRequest{Token: created.Token, PublicKey: pub, CertSHA256: strings.Repeat("ab", 32)})
	res, err := http.Post(e.ts.URL+distproto.PathEnroll, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var enr distproto.EnrollResponse
	_ = json.NewDecoder(res.Body).Decode(&enr)
	res.Body.Close()
	if res.StatusCode != 200 || enr.ID == "" {
		t.Fatalf("enroll: %d", res.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	auth := agentproto.SignRequest(key, enr.ID, http.MethodGet, distproto.PathTunnel, time.Now())
	u := "ws" + strings.TrimPrefix(e.ts.URL, "http") + distproto.PathTunnel + "?" + agentproto.QueryAuth + "=" + url.QueryEscape(auth)
	ws, _, err := websocket.Dial(ctx, u, nil)
	if err != nil {
		t.Fatalf("first tunnel: %v", err)
	}
	defer ws.CloseNow() //nolint:errcheck
	waitFor(t, "tunnel", func() bool { return e.srv.sats.connected(created.Server.ID) })
	first := e.srv.sats.get(created.Server.ID)

	// The same signature again, in the query or in the header, and with
	// the timestamp spelled differently: refused, the first tunnel stays.
	parts := strings.Split(auth, ":")
	for _, replay := range []struct {
		url    string
		header http.Header
	}{
		{url: u},
		{url: "ws" + strings.TrimPrefix(e.ts.URL, "http") + distproto.PathTunnel, header: http.Header{agentproto.HeaderAuth: {auth}}},
		{url: "ws" + strings.TrimPrefix(e.ts.URL, "http") + distproto.PathTunnel + "?" + agentproto.QueryAuth + "=" +
			url.QueryEscape(parts[0]+":0"+parts[1]+":"+parts[2])},
	} {
		ws2, res, err := websocket.Dial(ctx, replay.url, &websocket.DialOptions{HTTPHeader: replay.header})
		if err == nil {
			ws2.CloseNow() //nolint:errcheck
			t.Fatalf("replayed tunnel signature accepted (%s)", replay.url)
		}
		if res == nil || res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("replay: %v %v", res, err)
		}
	}
	if e.srv.sats.get(created.Server.ID) != first || first.sess.IsClosed() {
		t.Fatal("the replay replaced the satellite's tunnel")
	}

	// A fresh signature still opens a new tunnel (the satellite reconnecting).
	fresh := agentproto.SignRequest(key, enr.ID, http.MethodGet, distproto.PathTunnel, time.Now().Add(time.Second))
	ws3, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.ts.URL, "http")+distproto.PathTunnel+"?"+agentproto.QueryAuth+"="+
		url.QueryEscape(fresh), nil)
	if err != nil {
		t.Fatalf("fresh signature: %v", err)
	}
	defer ws3.CloseNow() //nolint:errcheck
	waitFor(t, "new tunnel", func() bool { return e.srv.sats.get(created.Server.ID) != first })
}

func TestNormalizeNetworksBounds(t *testing.T) {
	// Distribution networks: any prefix, also /0.
	if n, ok := normalizeNetworks([]string{"0.0.0.0/0", "::/0", "0.0.0.0/0"}); !ok || len(n) != 2 {
		t.Errorf("extra networks: %v %v", n, ok)
	}
	if _, ok := normalizeSubnets([]string{"0.0.0.0/0"}); ok {
		t.Error("site /0 accepted")
	}
	if n, ok := normalizeSubnets([]string{"10.0.0.0/8", "fd00::/16", "192.168.1.7"}); !ok || len(n) != 3 {
		t.Errorf("site subnets: %v %v", n, ok)
	}
	many := make([]string, 0, distMaxNetworks+1)
	for i := range distMaxNetworks + 1 {
		many = append(many, fmt.Sprintf("10.%d.0.0/16", i))
	}
	if _, ok := normalizeNetworks(many); ok {
		t.Error("too many networks accepted")
	}
	// Repeats count once, but the input itself is bounded.
	same := make([]string, distMaxNetworkInput+1)
	for i := range same {
		same[i] = "10.0.0.0/8"
	}
	if _, ok := normalizeNetworks(same[:distMaxNetworkInput]); !ok {
		t.Error("repeats within the bound refused")
	}
	if _, ok := normalizeNetworks(same); ok {
		t.Error("input above the bound accepted")
	}
}

func TestPreviewInScope(t *testing.T) {
	devs := []store.DeviceAddr{{ID: "a", GroupID: 1}, {ID: "b", GroupID: 2}, {ID: "c", GroupID: 3}}
	if got := inScope(slices.Clone(devs), store.Scope{All: true}); len(got) != 3 {
		t.Errorf("all: %v", got)
	}
	if got := inScope(slices.Clone(devs), store.Scope{Groups: []int64{2}}); len(got) != 1 || got[0].ID != "b" {
		t.Errorf("scoped: %v", got)
	}
	if got := inScope(slices.Clone(devs), store.Scope{Groups: []int64{}}); len(got) != 0 {
		t.Errorf("empty scope: %v", got)
	}
}

// A satellite may name the client address only within its own networks,
// and its relayed failures only lock out its own clients.
func TestSatelliteRelayedClientIP(t *testing.T) {
	e := newEnv(t)
	t.Cleanup(e.srv.bgCancel)
	admin, _ := e.signedInAdmin()
	var ams store.Site
	if code := admin.do("POST", "/api/v1/sites", siteReq{Name: "Amsterdam", Subnets: []string{"10.9.0.0/16"}}, &ams); code != 201 {
		t.Fatalf("site: %d", code)
	}
	var created distTokenView
	if code := admin.do("POST", "/api/v1/distribution", distReq{Name: "sat-ams", SiteID: &ams.ID, Networks: []string{"172.16.5.0/24"}}, &created); code != 201 {
		t.Fatalf("create: %d", code)
	}
	tun := &satTunnel{ref: satelliteRef{ID: created.Server.ID, Name: "sat-ams"}, ip: "192.0.2.50"}
	ctx := context.Background()
	for xff, want := range map[string]string{
		"10.9.1.1":            "10.9.1.1",   // site subnet
		"172.16.5.9, 1.1.1.1": "172.16.5.9", // extra network, first value
		"::ffff:10.9.2.2":     "10.9.2.2",
		"8.8.8.8":             "192.0.2.50", // elsewhere: the satellite itself
		"127.0.0.1":           "192.0.2.50",
		"":                    "192.0.2.50",
		"garbage":             "192.0.2.50",
	} {
		if got := e.srv.relayedClientIP(ctx, tun, xff); got != want {
			t.Errorf("XFF %q: %q, want %q", xff, got, want)
		}
	}

	h := e.srv.satelliteAgentHandler(tun)
	fail := func(xff string) int {
		req := httptest.NewRequest("GET", agentproto.PathDownload+"fleetwarden-agent.msi", nil)
		req.Header.Set("X-Forwarded-For", xff)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for range 40 {
		fail("10.9.1.1")
	}
	if code := fail("10.9.1.1"); code != http.StatusTooManyRequests {
		t.Fatalf("relayed client not limited: %d", code)
	}
	key := "sat:" + strconv.FormatInt(created.Server.ID, 10) + "|10.9.1.1"
	if !e.srv.agentFails.Blocked(key) || e.srv.agentFails.Blocked("10.9.1.1") {
		t.Error("the limit must count within the satellite's namespace only")
	}
	if code := fail("10.9.1.2"); code == http.StatusTooManyRequests {
		t.Error("another client of the satellite is locked out")
	}
}
