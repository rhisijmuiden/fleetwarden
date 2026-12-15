package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/distproto"
	"github.com/rhisijmuiden/fleetwarden/internal/version"
)

// Roaming: how often the agent checks whether a closer address exists and
// how long it stays on an address before it moves again.
const (
	roamEvery   = time.Minute
	roamMinStay = 2 * time.Minute
	maxRoutes   = 64
)

// errRoam ends a healthy session to move to a closer address.
var errRoam = errors.New("moving to a closer server address")

// ---- cleaning what the server sent ----

// cleanPins keeps the valid pins of URLs in the endpoint lists. A pin is
// matched by host:port, so a pin whose host:port is also that of the
// configured server or of an address in the default list (the management
// server and its gateways) is dropped: a satellite certificate must never
// be accepted for the management server itself.
func cleanPins(pins map[string]string, urls []string, reserved []string) map[string]string {
	taken := map[string]bool{}
	for _, r := range reserved {
		if u, err := url.Parse(strings.TrimSpace(r)); err == nil && u.Host != "" {
			taken[hostPort(u)] = true
		}
	}
	out := map[string]string{}
	for u, sum := range pins {
		n, err := NormalizeServer(u)
		sum = strings.ToLower(strings.TrimSpace(sum))
		if err != nil || !distproto.ValidSHA(sum) || !slices.Contains(urls, n) {
			continue
		}
		if pu, err := url.Parse(n); err != nil || taken[hostPort(pu)] {
			continue
		}
		out[n] = sum
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// usablePins are the stored pins without those that would cover the
// configured server or the default list (a config written by an older
// agent may still hold one).
func (c Config) usablePins() map[string]string {
	if len(c.EndpointPins) == 0 {
		return nil
	}
	urls := make([]string, 0, len(c.EndpointPins))
	for u := range c.EndpointPins {
		if n, err := NormalizeServer(u); err == nil {
			urls = append(urls, n)
		}
	}
	return cleanPins(c.EndpointPins, urls, append([]string{c.Server}, c.Endpoints...))
}

// cleanRoutes validates the routes the server sent.
func cleanRoutes(in []agentproto.EndpointRoute) []agentproto.EndpointRoute {
	var out []agentproto.EndpointRoute
	for _, r := range in {
		var subnets []string
		for _, s := range r.Subnets {
			if p, err := netip.ParsePrefix(strings.TrimSpace(s)); err == nil {
				subnets = append(subnets, p.Masked().String())
			}
		}
		if len(subnets) == 0 || len(out) == maxRoutes {
			continue
		}
		out = append(out, agentproto.EndpointRoute{Subnets: subnets, URLs: cleanEndpoints(r.URLs)})
	}
	return out
}

// ---- choosing the address ----

// routeFor returns the route whose subnet is the most specific one holding
// one of the addresses; nil when none matches.
func routeFor(routes []agentproto.EndpointRoute, addrs []netip.Addr) *agentproto.EndpointRoute {
	best, bits := -1, -1
	for i, r := range routes {
		for _, s := range r.Subnets {
			p, err := netip.ParsePrefix(s)
			if err != nil {
				continue
			}
			for _, a := range addrs {
				if p.Contains(a) && p.Bits() > bits {
					best, bits = i, p.Bits()
				}
			}
		}
	}
	if best < 0 {
		return nil
	}
	return &routes[best]
}

// CandidatesFor returns the addresses to try from a machine with these
// local addresses: the satellites of its site first, then the default list,
// then the configured address.
func (c Config) CandidatesFor(addrs []netip.Addr) []string {
	if r := routeFor(c.EndpointRoutes, addrs); r != nil && len(r.URLs) > 0 {
		cc := c
		cc.Endpoints = append(slices.Clone(r.URLs), c.Endpoints...)
		return cc.Candidates()
	}
	return c.Candidates()
}

// localAddrs returns this machine's current addresses: those of the
// interfaces that are up, without loopback and link-local ones (as in the
// inventory), straight from the system without a detour through strings.
func localAddrs() []netip.Addr {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, v := range addrs {
			ipn, ok := v.(*net.IPNet)
			if !ok || ipn.IP.IsLinkLocalUnicast() || ipn.IP.IsLoopback() {
				continue
			}
			if a, ok := netip.AddrFromSlice(ipn.IP); ok {
				out = append(out, a.Unmap())
			}
		}
	}
	return out
}

// candidates are the addresses to try now, preferred first. The machine's
// addresses are only read when there are routes to match them against.
func (a *Agent) candidates(cfg Config) []string {
	if len(cfg.EndpointRoutes) == 0 {
		return cfg.Candidates()
	}
	addrs := a.LocalAddrs
	if addrs == nil {
		addrs = localAddrs
	}
	return cfg.CandidatesFor(addrs())
}

// shouldRoam decides whether a working session on active moves to the
// preferred address: only when they differ and the agent did not move or
// connect in the last two minutes.
func shouldRoam(active, preferred string, since, now time.Time) bool {
	return preferred != "" && active != preferred && now.Sub(since) >= roamMinStay
}

// roamTarget returns the address the session should move to, or "". The
// preferred address must answer first, so a working session is never left
// for an address that does not work.
func (a *Agent) roamTarget(ctx context.Context, active string, since time.Time) string {
	if time.Since(since) < roamMinStay {
		return "" // too early to move: not even worth reading the config
	}
	cfg, err := LoadConfig(a.ConfigPath)
	if err != nil || !cfg.Enrolled() {
		return ""
	}
	cands := a.candidates(cfg)
	if len(cands) == 0 || !shouldRoam(active, cands[0], since, time.Now()) {
		return ""
	}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, cands[0]+agentproto.PathHello, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "fleetwarden-agent/"+version.Version)
	res, err := (&http.Client{Transport: a.HTTP.Transport}).Do(req)
	if err != nil {
		return ""
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ""
	}
	return cands[0]
}

// saveEndpoints stores the server's address list, pins and routes when they changed.
func (a *Agent) saveEndpoints(ep agentproto.Endpoints) {
	eps := cleanEndpoints(ep.URLs)
	routes := cleanRoutes(ep.Routes)
	all := slices.Clone(eps)
	for _, r := range routes {
		all = append(all, r.URLs...)
	}
	if len(eps) == 0 {
		eps = nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	cfg, err := LoadConfig(a.ConfigPath)
	if err != nil || !cfg.Enrolled() {
		return
	}
	pins := cleanPins(ep.Pins, all, append([]string{cfg.Server}, eps...))
	if slices.Equal(cfg.Endpoints, eps) && maps.Equal(cfg.EndpointPins, pins) && routesEqual(cfg.EndpointRoutes, routes) {
		return
	}
	cfg.Endpoints, cfg.EndpointPins, cfg.EndpointRoutes = eps, pins, routes
	if err := SaveConfig(a.ConfigPath, cfg); err != nil {
		a.Log.Warn("saving server addresses", "err", err)
		return
	}
	a.cfg.Endpoints, a.cfg.EndpointPins, a.cfg.EndpointRoutes = eps, pins, routes
	a.setPins(pins)
	a.Log.Info("server addresses updated", "endpoints", eps, "routes", len(routes))
}

func routesEqual(a, b []agentproto.EndpointRoute) bool {
	return slices.EqualFunc(a, b, func(x, y agentproto.EndpointRoute) bool {
		return slices.Equal(x.Subnets, y.Subnets) && slices.Equal(x.URLs, y.URLs)
	})
}

// ---- certificate pins ----

// pinTransport sends requests to a pinned address with a TLS check that
// accepts the pinned certificate; everything else uses the base transport.
type pinTransport struct {
	base  *http.Transport
	roots *x509.CertPool // nil: the system roots (tests set their own)

	mu     sync.Mutex
	pins   map[string]string // host:port -> sha256
	pinned map[string]*http.Transport
}

func newPinTransport(base *http.Transport) *pinTransport {
	return &pinTransport{base: base, pins: map[string]string{}, pinned: map[string]*http.Transport{}}
}

func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" || u.Scheme == "ws" {
			port = "80"
		}
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

func (t *pinTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	tr := t.pinned[hostPort(req.URL)]
	t.mu.Unlock()
	if tr != nil && (req.URL.Scheme == "https" || req.URL.Scheme == "wss") {
		return tr.RoundTrip(req)
	}
	return t.base.RoundTrip(req)
}

// CloseIdleConnections lets http.Client.CloseIdleConnections reach every transport.
func (t *pinTransport) CloseIdleConnections() {
	t.base.CloseIdleConnections()
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, tr := range t.pinned {
		tr.CloseIdleConnections()
	}
}

// set replaces the pins (endpoint URL -> sha256).
func (t *pinTransport) set(pins map[string]string) {
	byHost := map[string]string{}
	for raw, sum := range pins {
		if u, err := url.Parse(raw); err == nil && u.Scheme == "https" && u.Host != "" {
			byHost[hostPort(u)] = sum
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if maps.Equal(t.pins, byHost) {
		return
	}
	old := t.pinned
	t.pins, t.pinned = byHost, map[string]*http.Transport{}
	for hp, sum := range byHost {
		host, _, _ := net.SplitHostPort(hp)
		tr := t.base.Clone()
		tr.Proxy = nil // satellite servers are on the local network
		tr.TLSClientConfig = pinnedTLS(host, sum, t.roots)
		t.pinned[hp] = tr
	}
	for _, tr := range old {
		tr.CloseIdleConnections()
	}
}

// pinnedTLS accepts a certificate whose SHA-256 is the pin, and otherwise
// verifies it as usual against the CAs and the host name.
func pinnedTLS(host, pin string, roots *x509.CertPool) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, //nolint:gosec // verified below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the server sent no certificate")
			}
			leaf := cs.PeerCertificates[0]
			if distproto.CertSHA256(leaf.Raw) == pin {
				return nil
			}
			inter := x509.NewCertPool()
			for _, c := range cs.PeerCertificates[1:] {
				inter.AddCert(c)
			}
			_, err := leaf.Verify(x509.VerifyOptions{DNSName: host, Intermediates: inter, Roots: roots})
			return err
		}}
}

// setPins hands the pins to the agent's own transport (not to one a caller set).
func (a *Agent) setPins(pins map[string]string) {
	if a.HTTP == nil {
		return
	}
	if t, ok := a.HTTP.Transport.(*pinTransport); ok {
		t.set(pins)
	}
}
