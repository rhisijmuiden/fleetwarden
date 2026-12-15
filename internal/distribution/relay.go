package distribution

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/distproto"
	"github.com/rhisijmuiden/fleetwarden/internal/gwproto"
)

// Relay timing and limits.
const (
	tunnelDialTimeout = 30 * time.Second
	tunnelMaxBackoff  = time.Minute
	tunnelReadLimit   = 64 << 20
	relayMaxBody      = 64 << 20 // agents post small JSON; inventories go over the WebSocket
	relayIdleCheck    = 30 * time.Second
	relayIdleConns    = 64
	relayBufSize      = 32 << 10
)

// relayBuffers reuses the copy buffers of relayed responses.
type relayBuffers struct{}

var relayBufPool = sync.Pool{New: func() any { b := make([]byte, relayBufSize); return &b }}

func (relayBuffers) Get() []byte  { return *relayBufPool.Get().(*[]byte) }
func (relayBuffers) Put(b []byte) { relayBufPool.Put(&b) }

var errTunnelDown = errors.New("the tunnel to the management server is down")

// relayState is the tunnel to the management server: the satellite opens
// one yamux stream per relayed agent request.
type relayState struct {
	sess      atomic.Pointer[yamux.Session]
	since     atomic.Pointer[time.Time]
	lastErr   atomic.Pointer[string]
	requests  atomic.Int64
	sockets   atomic.Int64
	wanted    atomic.Bool // enabled and relay on, from the last report
	transport *http.Transport
	proxy     *httputil.ReverseProxy
}

func (s *Server) initRelay() {
	r := &s.relay
	r.transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			sess := r.sess.Load()
			if sess == nil || sess.IsClosed() {
				return nil, errTunnelDown
			}
			return sess.Open()
		},
		// Streams are cheap, but reusing them spares a round trip per
		// request: keep enough idle ones for a busy site.
		MaxIdleConns:          relayIdleConns,
		MaxIdleConnsPerHost:   relayIdleConns,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute, // remote sessions wait for the agent's consent prompt
		// Pass what the agent asked for as is: no gzip added (and then
		// unpacked here) behind the agent's back.
		DisableCompression: true,
		ReadBufferSize:     relayBufSize,
		WriteBufferSize:    relayBufSize,
	}
	r.proxy = &httputil.ReverseProxy{
		Rewrite:       rewriteRelay,
		Transport:     r.transport,
		FlushInterval: -1,
		BufferPool:    relayBuffers{},
		// Files relayed for agents (those this satellite does not cache)
		// count against the bandwidth limit like its own downloads; the
		// small control traffic does not.
		ModifyResponse: func(res *http.Response) error {
			if res.StatusCode == http.StatusOK && res.Request != nil && distproto.Served(res.Request.URL.Path) {
				res.Body = &pacedBody{ReadCloser: res.Body, lr: limitedReader{ctx: res.Request.Context(), r: res.Body, p: &s.pace}}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			s.log.Warn("relay failed", "path", req.URL.Path, "err", err)
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "server_unavailable"})
		},
	}
}

// rewriteRelay sends the request to the management server with the agent's
// address; the management server trusts it because the tunnel is signed.
func rewriteRelay(pr *httputil.ProxyRequest) {
	ip := ""
	if ap, err := netip.ParseAddrPort(pr.In.RemoteAddr); err == nil {
		ip = ap.Addr().Unmap().String()
	}
	pr.Out.URL.Scheme, pr.Out.URL.Host = "http", "fleetwarden-server"
	pr.Out.Host = pr.In.Host
	pr.Out.Header.Set("X-Forwarded-For", ip)
	pr.Out.Header.Set("X-Forwarded-Proto", "https")
	pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
}

// TunnelConnected reports whether agent traffic can be relayed now.
func (s *Server) TunnelConnected() bool {
	sess := s.relay.sess.Load()
	return sess != nil && !sess.IsClosed()
}

func (s *Server) tunnelStatus() *distproto.Tunnel {
	if !s.relay.wanted.Load() {
		return nil
	}
	t := &distproto.Tunnel{Connected: s.TunnelConnected(), Requests: s.relay.requests.Load()}
	if t.Connected {
		t.Since = s.relay.since.Load()
	} else if e := s.relay.lastErr.Load(); e != nil {
		t.Error = *e
	}
	return t
}

// inManifest reports whether a served path names a file this server keeps
// (by hash, or an agent package by name).
func (s *Server) inManifest(p string) bool {
	name := path.Base(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	return name != "" && s.manifestIdx[name]
}

// handleAgentRequest serves cached files itself and relays everything else
// an agent asks under /agent/ to the management server.
func (s *Server) handleAgentRequest(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if !strings.HasPrefix(p, "/agent/") || strings.HasPrefix(p, distproto.DistPrefix) || strings.Contains(p, "..") ||
		strings.Contains(r.URL.RawPath, "%") || (r.Method != http.MethodGet && r.Method != http.MethodPost && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	cacheable := (r.Method == http.MethodGet || r.Method == http.MethodHead) && distproto.Served(p)
	if cacheable && r.Header.Get(agentproto.HeaderAuth) == "" && r.URL.Query().Get("auth") == "" {
		// Downloads are always signed: refuse unsigned ones here instead of
		// sending them on to the management server.
		http.Error(w, "signature required", http.StatusUnauthorized)
		return
	}
	if cacheable && (s.inManifest(p) || !s.relay.wanted.Load()) {
		s.handleAgent(w, r)
		return
	}
	if !s.relay.wanted.Load() || !s.TunnelConnected() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "server_unavailable"})
		return
	}
	s.relayRequest(w, r)
}

// relayRequest sends one agent request through the tunnel.
func (s *Server) relayRequest(w http.ResponseWriter, r *http.Request) {
	s.relay.requests.Add(1)
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		s.relay.sockets.Add(1)
		defer s.relay.sockets.Add(-1)
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, relayMaxBody)
	}
	s.relay.proxy.ServeHTTP(w, r)
}

// tunnelURL is the WebSocket address of the tunnel, with the signature in
// the query as well.
func tunnelURL(server, auth string) string {
	u := strings.TrimRight(server, "/")
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	return u + distproto.PathTunnel + "?" + agentproto.QueryAuth + "=" + url.QueryEscape(auth)
}

// runTunnel keeps the tunnel open while relay is on, reconnecting with backoff.
func (s *Server) runTunnel(ctx context.Context) {
	wait := 2 * time.Second
	for ctx.Err() == nil {
		if !s.relay.wanted.Load() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		start := time.Now()
		err := s.serveTunnel(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			msg := err.Error()
			s.relay.lastErr.Store(&msg)
			s.log.Warn("relay tunnel", "err", err)
		}
		if time.Since(start) > 2*time.Minute {
			wait = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, tunnelMaxBackoff)
	}
}

// serveTunnel opens one tunnel and keeps it until it breaks or relay is
// switched off.
func (s *Server) serveTunnel(ctx context.Context) error {
	auth := agentproto.SignRequest(s.key, s.id.ID, http.MethodGet, distproto.PathTunnel, time.Now())
	dctx, cancel := context.WithTimeout(ctx, tunnelDialTimeout)
	ws, res, err := websocket.Dial(dctx, tunnelURL(s.cfg.Server, auth), &websocket.DialOptions{
		HTTPClient: s.client, CompressionMode: websocket.CompressionDisabled,
		HTTPHeader: http.Header{agentproto.HeaderAuth: {auth}, "User-Agent": {"fleetwarden-distribution/" + s.version}},
	})
	cancel()
	if res != nil && res.Body != nil {
		res.Body.Close()
	}
	if err != nil {
		return err
	}
	ws.SetReadLimit(tunnelReadLimit)
	sctx, scancel := context.WithCancel(ctx)
	defer scancel()
	sess, err := yamux.Client(websocket.NetConn(sctx, ws, websocket.MessageBinary), gwproto.MuxConfig())
	if err != nil {
		ws.CloseNow() //nolint:errcheck
		return err
	}
	defer sess.Close()
	now := time.Now().UTC()
	s.relay.since.Store(&now)
	s.relay.sess.Store(sess)
	s.relay.transport.CloseIdleConnections() // they belonged to an older tunnel
	s.log.Info("relay tunnel connected", "server", s.cfg.Server)
	defer func() {
		s.relay.sess.CompareAndSwap(sess, nil)
		s.relay.transport.CloseIdleConnections()
		s.log.Info("relay tunnel closed")
	}()
	t := time.NewTicker(relayIdleCheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-sess.CloseChan():
			return errors.New("the tunnel was closed")
		case <-t.C:
			if !s.relay.wanted.Load() {
				return nil // relay switched off
			}
		}
	}
}
