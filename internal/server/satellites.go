package server

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/distproto"
	"github.com/rhisijmuiden/fleetwarden/internal/gwproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// satelliteRef identifies the satellite server a request was relayed by.
type satelliteRef struct {
	ID   int64
	Name string
}

const satelliteCtxKey ctxKey = 101

func satelliteFrom(r *http.Request) (satelliteRef, bool) {
	v, ok := r.Context().Value(satelliteCtxKey).(satelliteRef)
	return v, ok
}

// tunnelSigKeep is how long a used tunnel signature is remembered: longer
// than the five minutes either way that VerifyRequest accepts.
const tunnelSigKeep = 11 * time.Minute

// usedSigs remembers the tunnel signatures already used, so each opens
// one tunnel only.
type usedSigs struct {
	mu   sync.Mutex
	seen map[string]time.Time // signature -> when it may be forgotten
}

// firstUse records a signature and reports whether it was new.
func (u *usedSigs) firstUse(key string, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.seen == nil {
		u.seen = map[string]time.Time{}
	}
	for k, until := range u.seen {
		if now.After(until) {
			delete(u.seen, k)
		}
	}
	if _, ok := u.seen[key]; ok {
		return false
	}
	u.seen[key] = now.Add(tunnelSigKeep)
	return true
}

// satTunnel is one live tunnel from a satellite server.
type satTunnel struct {
	ref      satelliteRef
	ip       string // the satellite's own address, as the tunnel request came
	sess     *yamux.Session
	since    time.Time
	sockets  atomic.Int64
	requests atomic.Int64
}

// satTunnels tracks the live tunnels, one per satellite server.
type satTunnels struct {
	mu   sync.Mutex
	live map[int64]*satTunnel
	last map[int64]*satTunnel // the latest tunnel per satellite, also after it closed
}

// put registers a tunnel and closes the one it replaces.
func (m *satTunnels) put(t *satTunnel) {
	m.mu.Lock()
	if m.live == nil {
		m.live, m.last = map[int64]*satTunnel{}, map[int64]*satTunnel{}
	}
	old := m.live[t.ref.ID]
	m.live[t.ref.ID], m.last[t.ref.ID] = t, t
	m.mu.Unlock()
	if old != nil {
		_ = old.sess.Close()
	}
}

func (m *satTunnels) remove(t *satTunnel) {
	m.mu.Lock()
	if m.live[t.ref.ID] == t {
		delete(m.live, t.ref.ID)
	}
	m.mu.Unlock()
}

func (m *satTunnels) get(id int64) *satTunnel {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live[id]
}

func (m *satTunnels) latest(id int64) *satTunnel {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last[id]
}

// close drops a tunnel (satellite deleted, disabled or relay switched off).
func (m *satTunnels) close(id int64) {
	if t := m.get(id); t != nil {
		_ = t.sess.Close()
	}
}

// connected reports whether the satellite's tunnel is up.
func (m *satTunnels) connected(id int64) bool {
	t := m.get(id)
	return t != nil && !t.sess.IsClosed()
}

// tunnelView is the tunnel state in the satellite server API.
type tunnelView struct {
	Connected bool       `json:"connected"`
	Since     *time.Time `json:"since"` // nil while disconnected
	Agents    int        `json:"agents"`
	Sockets   int64      `json:"sockets"`
	Requests  int64      `json:"requests"`
}

// tunnelViewOf is nil when the satellite never connected a tunnel since
// the server started.
func (s *Server) tunnelViewOf(id int64, agents map[int64]int) *tunnelView {
	t := s.sats.latest(id)
	if t == nil {
		return nil
	}
	v := &tunnelView{Agents: agents[id], Sockets: t.sockets.Load(), Requests: t.requests.Load()}
	if !t.sess.IsClosed() && s.sats.get(id) == t {
		since := t.since
		v.Connected, v.Since = true, &since
	}
	return v
}

// handleDistTunnel accepts the tunnel of a satellite server and serves the
// agent requests it relays.
func (s *Server) handleDistTunnel(w http.ResponseWriter, r *http.Request) {
	d, ok := s.distFromRequest(w, r)
	if !ok {
		return
	}
	if !d.Enabled || !d.Relay {
		apiError(w, http.StatusForbidden, "relay_off")
		return
	}
	// The signature may sit in a proxy's access log (it travels in the
	// query): it opens one tunnel only, or a replay within its five minutes
	// would replace the satellite's own tunnel.
	if ident, ts, sig, err := agentproto.ParseRequestAuth(distAuthValue(r)); err != nil ||
		!s.tunnelSigs.firstUse(ident+":"+strconv.FormatInt(ts, 10)+":"+hex.EncodeToString(sig), s.now()) {
		s.agentFails.Fail(limiterIPKey(ClientIP(r)))
		s.log.Warn("satellite tunnel: signature used before, refused", "satellite", d.Name, "ip", ClientIP(r))
		apiError(w, http.StatusUnauthorized, "replayed_signature")
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	ws.SetReadLimit(64 << 20)
	ctx, cancel := context.WithCancel(s.bgCtx)
	defer cancel()
	sess, err := yamux.Server(websocket.NetConn(ctx, ws, websocket.MessageBinary), gwproto.MuxConfig())
	if err != nil {
		ws.CloseNow() //nolint:errcheck
		return
	}
	defer sess.Close()
	t := &satTunnel{ref: satelliteRef{ID: d.ID, Name: d.Name}, ip: ClientIP(r), sess: sess, since: s.now().UTC()}
	s.sats.put(t)
	s.log.Info("satellite tunnel connected", "satellite", d.Name, "ip", ClientIP(r))
	go s.broadcastEndpoints(context.WithoutCancel(ctx))
	defer func() {
		s.sats.remove(t)
		s.log.Info("satellite tunnel closed", "satellite", d.Name)
		go s.broadcastEndpoints(s.bgCtx)
	}()
	go func() {
		<-ctx.Done()
		_ = sess.Close()
	}()
	// IdleTimeout ends streams the satellite keeps for reuse but forgot
	// (its own idle timeout is 90 seconds).
	srv := &http.Server{Handler: s.satelliteAgentHandler(t), ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
	_ = srv.Serve(sess) // returns when the session closes
	_ = srv.Close()     // and with it every stream still being served
}

// satelliteCovers reports whether an address lies in the satellite's site
// subnets or its extra networks.
func (s *Server) satelliteCovers(ctx context.Context, id int64, a netip.Addr) bool {
	d, err := s.st.DistributionServerByID(ctx, id)
	if err != nil {
		return false
	}
	for _, v := range d.Networks {
		if p, err := netip.ParsePrefix(v); err == nil && p.Contains(a) {
			return true
		}
	}
	if d.SiteID == nil {
		return false
	}
	sites, err := s.siteNets(ctx)
	if err != nil {
		return false
	}
	for _, st := range sites {
		if st.ID != *d.SiteID {
			continue
		}
		for _, p := range st.Prefixes {
			if p.Contains(a) {
				return true
			}
		}
	}
	return false
}

// relayedClientIP is the client address of a relayed request: the one the
// satellite names in X-Forwarded-For when it lies in the satellite's own
// networks, otherwise the satellite's address. A satellite can so not make
// a request look like it came from elsewhere (another site, the server
// location) to the site matching, the audit log or the failure limits.
func (s *Server) relayedClientIP(ctx context.Context, t *satTunnel, xff string) string {
	a, err := netip.ParseAddr(strings.TrimSpace(firstHeaderValue(xff)))
	if err != nil {
		return t.ip
	}
	a = a.Unmap()
	if !s.satelliteCovers(ctx, t.ref.ID, a) {
		return t.ip
	}
	return a.String()
}

// satelliteAgentHandler serves the agent requests a satellite relays. Only
// agent paths are answered, never the distribution server paths; the
// client address is the one the satellite saw if it lies in the
// satellite's networks. Failure limits of relayed requests count per
// satellite.
func (s *Server) satelliteAgentHandler(t *satTunnel) http.Handler {
	app := s.appHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, gwproto.AgentPrefix) || strings.HasPrefix(r.URL.Path, distproto.DistPrefix) ||
			strings.Contains(r.URL.Path, "..") {
			http.NotFound(w, r)
			return
		}
		ip := s.relayedClientIP(r.Context(), t, r.Header.Get("X-Forwarded-For"))
		host := firstHeaderValue(r.Header.Get("X-Forwarded-Host"))
		if host == "" {
			host = r.Host
		}
		t.requests.Add(1)
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			t.sockets.Add(1)
			defer t.sockets.Add(-1)
		}
		ctx := context.WithValue(r.Context(), clientIPKey, ip)
		ctx = context.WithValue(ctx, schemeKey, "https")
		ctx = context.WithValue(ctx, hostKey, host)
		ctx = context.WithValue(ctx, satelliteCtxKey, t.ref)
		ctx = context.WithValue(ctx, limiterNSKey, "sat:"+strconv.FormatInt(t.ref.ID, 10)+"|")
		app.ServeHTTP(w, r.WithContext(ctx))
	})
}

// relaySatellite reports whether agents may use a satellite as their
// contact point now: online, relay on and its tunnel up.
func (s *Server) relaySatellite(d store.DistributionServer) bool {
	return d.Relay && s.distOnline(d) && s.sats.connected(d.ID)
}
