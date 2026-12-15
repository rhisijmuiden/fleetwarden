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
		[]string{"https://sat:8445", "https://fleet"})
	if len(pins) != 1 || pins["https://sat:8445"] != sum {
		t.Fatalf("pins: %v", pins)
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
