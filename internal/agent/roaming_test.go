package agent

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/distproto"
)

func addrs(v ...string) []netip.Addr {
	var out []netip.Addr
	for _, s := range v {
		out = append(out, netip.MustParseAddr(s))
	}
	return out
}

func TestCandidatesForRoutes(t *testing.T) {
	c := Config{
		Server:    "https://fleet.lan",
		Endpoints: []string{"https://fleet.example.com", "https://gw.example.com"},
		EndpointRoutes: []agentproto.EndpointRoute{
			{Subnets: []string{"10.0.0.0/16"}, URLs: nil}, // the server location: direct
			{Subnets: []string{"10.1.0.0/16"}, URLs: []string{"https://sat-ams:8445"}},
			{Subnets: []string{"10.1.5.0/24"}, URLs: []string{"https://sat-ams-floor5:8445"}},
		},
	}
	def := []string{"https://fleet.example.com", "https://gw.example.com", "https://fleet.lan"}
	cases := []struct {
		name  string
		addrs []netip.Addr
		want  []string
	}{
		{"satellite subnet", addrs("10.1.2.3"), append([]string{"https://sat-ams:8445"}, def...)},
		{"most specific wins", addrs("10.1.5.9"), append([]string{"https://sat-ams-floor5:8445"}, def...)},
		{"server location goes direct", addrs("10.0.4.4"), def},
		{"no match", addrs("192.168.1.10"), def},
		{"no addresses", nil, def},
		{"any local address matches", addrs("192.168.1.10", "10.1.0.7"), append([]string{"https://sat-ams:8445"}, def...)},
	}
	for _, tc := range cases {
		if got := c.CandidatesFor(tc.addrs); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestShouldRoam(t *testing.T) {
	now := time.Now()
	if shouldRoam("https://a", "https://a", now.Add(-time.Hour), now) {
		t.Error("roamed to the address it already uses")
	}
	if !shouldRoam("https://fleet.example.com", "https://sat:8445", now.Add(-3*time.Minute), now) {
		t.Error("did not move to the closer address")
	}
	if shouldRoam("https://fleet.example.com", "https://sat:8445", now.Add(-time.Minute), now) {
		t.Error("moved again within two minutes")
	}
	if shouldRoam("https://a", "", now.Add(-time.Hour), now) {
		t.Error("roamed to nothing")
	}
}

func TestCleanEndpointMessage(t *testing.T) {
	sum := distproto.CertSHA256([]byte("x"))
	routes := cleanRoutes([]agentproto.EndpointRoute{
		{Subnets: []string{"10.1.2.3/16", "bad"}, URLs: []string{"https://sat:8445", "not a url"}},
		{Subnets: []string{"nonsense"}, URLs: []string{"https://other"}},
	})
	if len(routes) != 1 || !slices.Equal(routes[0].Subnets, []string{"10.1.0.0/16"}) || !slices.Equal(routes[0].URLs, []string{"https://sat:8445"}) {
		t.Fatalf("routes: %+v", routes)
	}
	pins := cleanPins(map[string]string{"https://sat:8445": sum, "https://elsewhere": sum, "https://fleet": "nothex"},
		[]string{"https://sat:8445", "https://fleet"}, nil)
	if len(pins) != 1 || pins["https://sat:8445"] != sum {
		t.Fatalf("pins: %v", pins)
	}
}

// A pin with the host:port of the management server or of an address in
// the default list would let a satellite certificate pass for the server.
func TestCleanPinsDropsServerHostPort(t *testing.T) {
	sum := distproto.CertSHA256([]byte("x"))
	in := map[string]string{
		"https://fleet.example:443": sum, // the configured server, explicit port
		"https://GW.example:8443":   sum, // a gateway, other case
		"https://sat:8445":          sum,
	}
	urls := []string{"https://fleet.example:443", "https://GW.example:8443", "https://sat:8445"}
	pins := cleanPins(in, urls, []string{"https://fleet.example", "https://gw.example:8443"})
	if len(pins) != 1 || pins["https://sat:8445"] != sum {
		t.Fatalf("pins: %v", pins)
	}
	cfg := Config{Server: "https://fleet.example", Endpoints: []string{"https://gw.example:8443"}, EndpointPins: in}
	if got := cfg.usablePins(); len(got) != 1 || got["https://sat:8445"] != sum {
		t.Fatalf("usable pins: %v", got)
	}
}

func TestPinnedTransport(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	defer ts.Close()
	pin := distproto.CertSHA256(ts.Certificate().Raw)
	newClient := func() (*http.Client, *pinTransport) {
		pt := newPinTransport(&http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}})
		return &http.Client{Transport: pt, Timeout: 5 * time.Second}, pt
	}
	get := func(c *http.Client) error {
		res, err := c.Get(ts.URL)
		if err == nil {
			res.Body.Close()
		}
		return err
	}

	c, _ := newClient()
	if get(c) == nil {
		t.Fatal("an unpinned self-signed certificate was accepted")
	}
	c, pt := newClient()
	pt.set(map[string]string{ts.URL: pin})
	if err := get(c); err != nil {
		t.Fatalf("the pinned certificate was refused: %v", err)
	}
	c, pt = newClient()
	pt.set(map[string]string{ts.URL: distproto.CertSHA256([]byte("other"))})
	if get(c) == nil {
		t.Fatal("a certificate with the wrong pin was accepted")
	}
	// A wrong pin still allows a certificate the CAs vouch for.
	c, pt = newClient()
	pt.roots = ts.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	pt.set(map[string]string{ts.URL: distproto.CertSHA256([]byte("other"))})
	if err := get(c); err != nil {
		t.Fatalf("a CA-signed certificate was refused: %v", err)
	}
}

// The roaming check stays cheap: it reads the machine's addresses only when
// there are routes and the session is old enough to move, and asks the
// preferred address only when it differs from the one in use.
func TestRoamTargetCheap(t *testing.T) {
	var hellos, reads int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == agentproto.PathHello {
			hellos++
		}
	}))
	defer ts.Close()
	path := t.TempDir() + "/agent.json"
	cfg := Config{Server: "https://fleet.lan", DeviceID: "d", PrivateKey: make([]byte, 32), ServerPublicKey: make([]byte, 32)}
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	a := &Agent{ConfigPath: path, HTTP: &http.Client{Transport: http.DefaultTransport},
		LocalAddrs: func() []netip.Addr { reads++; return addrs("10.1.2.3") }}
	old := time.Now().Add(-time.Hour)

	// No routes: the addresses are not read; the preferred address is in use.
	if to := a.roamTarget(t.Context(), "https://fleet.lan", old); to != "" || reads != 0 || hellos != 0 {
		t.Fatalf("no routes: %q reads=%d hellos=%d", to, reads, hellos)
	}
	cfg.EndpointRoutes = []agentproto.EndpointRoute{{Subnets: []string{"10.1.0.0/16"}, URLs: []string{ts.URL}}}
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	// A young session does nothing at all.
	if to := a.roamTarget(t.Context(), "https://fleet.lan", time.Now()); to != "" || reads != 0 || hellos != 0 {
		t.Fatalf("young session: %q reads=%d hellos=%d", to, reads, hellos)
	}
	// Already on the preferred address: no hello.
	if to := a.roamTarget(t.Context(), ts.URL, old); to != "" || reads != 1 || hellos != 0 {
		t.Fatalf("on the preferred address: %q reads=%d hellos=%d", to, reads, hellos)
	}
	// A closer address that answers: move there.
	if to := a.roamTarget(t.Context(), "https://fleet.lan", old); to != ts.URL || hellos != 1 {
		t.Fatalf("closer address: %q hellos=%d", to, hellos)
	}
}

func BenchmarkLocalAddrs(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = localAddrs()
	}
}
