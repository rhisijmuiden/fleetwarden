package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/rhisijmuiden/fleetwarden/internal/agent"
	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// wireTap is a relay between agent and server that records every
// WebSocket message it passes on, as a TLS-terminating satellite could.
type wireTap struct {
	url string
	mu  sync.Mutex
	buf bytes.Buffer
}

func newWireTap(t *testing.T, target string) *wireTap {
	t.Helper()
	w := &wireTap{}
	ts := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		in, err := websocket.Accept(rw, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
		if err != nil {
			return
		}
		defer in.CloseNow()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		out, _, err := websocket.Dial(ctx, "ws://"+strings.TrimPrefix(target, "http://")+r.URL.Path, &websocket.DialOptions{CompressionMode: websocket.CompressionDisabled})
		if err != nil {
			return
		}
		defer out.CloseNow()
		in.SetReadLimit(8 << 20)
		out.SetReadLimit(8 << 20)
		go w.pipe(ctx, cancel, out, in)
		w.pipe(ctx, cancel, in, out)
	}))
	t.Cleanup(ts.Close)
	w.url = ts.URL
	return w
}

func (w *wireTap) pipe(ctx context.Context, cancel context.CancelFunc, dst, src *websocket.Conn) {
	defer cancel()
	for {
		typ, msg, err := src.Read(ctx)
		if err != nil {
			if code := websocket.CloseStatus(err); code > 0 {
				dst.Close(code, "") //nolint:errcheck
			}
			return
		}
		w.mu.Lock()
		w.buf.Write(msg)
		w.mu.Unlock()
		if dst.Write(ctx, typ, msg) != nil {
			return
		}
	}
}

func (w *wireTap) seen(s string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return bytes.Contains(w.buf.Bytes(), []byte(s))
}

// rawAgent is a hand-driven agent session, to play old and new agents.
type rawAgent struct {
	ws   *websocket.Conn
	sess *agentproto.Session
}

type rawMode int

const (
	rawOld      rawMode = iota // no channel support at all (older agent)
	rawNew                     // supports and takes the offer
	rawStripped                // supports, but sends no key (the offer was removed on the way)
)

// enrolledAgent enrolls a device and returns its configuration.
func enrolledAgent(t *testing.T, e *env, admin *client) agent.Config {
	t.Helper()
	_, info := e.createToken(admin, 1)
	a := newTestAgent(t, e, info.Token, "PC-RAW", true)
	if err := a.Enroll(context.Background()); err != nil {
		t.Fatal(err)
	}
	cfg, err := agent.LoadConfig(a.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// dialRaw opens a session; the welcome error is returned, not fatal.
func dialRaw(t *testing.T, base string, cfg agent.Config, mode rawMode) (*rawAgent, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws://"+strings.TrimPrefix(base, "http://")+agentproto.PathWS, &websocket.DialOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	ws.SetReadLimit(4 << 20)
	ch, err := readEnvelope(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	var c agentproto.Challenge
	if err := ch.Decode(&c); err != nil {
		t.Fatal(err)
	}
	if c.Channel != agentproto.ChannelV1 || len(c.ChannelKey) != 32 || !ch.Verify(ed25519.PublicKey(cfg.ServerPublicKey), c.Nonce, agentproto.ToAgent) {
		t.Fatalf("challenge without a signed channel offer: %+v", c)
	}
	sess := agentproto.NewSession(c.Nonce, cfg.Key(), ed25519.PublicKey(cfg.ServerPublicKey), agentproto.ToServer)
	am := agentproto.Auth{DeviceID: cfg.DeviceID, AgentVersion: "1.0.0", ProtocolVersion: agentproto.Version}
	var key *agentproto.ChannelKey
	switch mode {
	case rawNew:
		key, _ = agentproto.NewChannelKey()
		am.Channels, am.ChannelKey = []string{agentproto.ChannelV1}, key.Public()
	case rawStripped:
		am.Channels = []string{agentproto.ChannelV1}
	}
	auth, _ := sess.Seal(agentproto.TypeAuth, "", am)
	if err := writeEnvelope(ctx, ws, auth); err != nil {
		t.Fatal(err)
	}
	if key != nil {
		if err := sess.StartChannel(key, c.ChannelKey); err != nil {
			t.Fatal(err)
		}
	}
	wel, err := readEnvelope(ctx, ws)
	if err != nil {
		return nil, err
	}
	if err := sess.Open(wel); err != nil || wel.Type != agentproto.TypeWelcome {
		t.Fatalf("welcome: %v %s", err, wel.Type)
	}
	return &rawAgent{ws: ws, sess: sess}, nil
}

func (r *rawAgent) send(t *testing.T, e *agentproto.Envelope) {
	t.Helper()
	if err := writeEnvelope(context.Background(), r.ws, e); err != nil {
		t.Fatal(err)
	}
}

// closedWith reads until the server closes the session and returns the code.
func (r *rawAgent) closedWith(t *testing.T) websocket.StatusCode {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		if _, _, err := r.ws.Read(ctx); err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

// drain reads (and checks) what the server sends, so its queue never fills.
func (r *rawAgent) drain() {
	go func() {
		for {
			e, err := readEnvelope(context.Background(), r.ws)
			if err != nil || r.sess.Open(e) != nil {
				return
			}
		}
	}()
}

const testRecoveryPassword = "111111-222222-333333-444444-555555-666666-777777-888888"

func securityReport() agentproto.SecurityReport {
	return agentproto.SecurityReport{CollectedAt: time.Now(), Volumes: []agentproto.SecureVolume{{Mount: "C:", System: true, Method: "bitlocker",
		Protection: "on", Status: "encrypted", Percent: 100, Protectors: []string{"RecoveryPassword"},
		Keys: []agentproto.RecoveryKey{{ID: "{A1B2C3D4-0000-0000-0000-000000000000}", Password: testRecoveryPassword}}}}}
}

func recoveryKeys(t *testing.T, e *env, deviceID string) int {
	keys, err := e.st.ListRecoveryKeys(context.Background(), store.RecoveryKeyQuery{Scope: store.Scope{All: true}, DeviceID: deviceID})
	if err != nil {
		t.Fatal(err)
	}
	return len(keys)
}

// A relay between agent and server sees the BitLocker recovery password of
// an older (plaintext) agent, and not that of an agent on an encrypted
// channel; the server reads both.
func TestChannelRelayCannotRead(t *testing.T) {
	e := newEnv(t)
	t.Cleanup(e.srv.bgCancel)
	admin, _ := e.signedInAdmin()
	cfg := enrolledAgent(t, e, admin)
	tap := newWireTap(t, e.ts.URL)
	relay := tap.url

	// Encrypted.
	ra, err := dialRaw(t, relay, cfg, rawNew)
	if err != nil {
		t.Fatal(err)
	}
	ra.drain()
	waitFor(t, "encrypted session", func() bool { return e.srv.hub.channelEncrypted(cfg.DeviceID) })
	var dev store.Device
	if code := admin.do("GET", "/api/v1/devices/"+cfg.DeviceID, nil, &dev); code != 200 || !dev.ChannelEncrypted {
		t.Fatalf("device: %d %v", code, dev.ChannelEncrypted)
	}
	rep, _ := ra.sess.Seal(agentproto.TypeSecurityReport, "", securityReport())
	ra.send(t, rep)
	waitFor(t, "recovery key stored", func() bool { return recoveryKeys(t, e, cfg.DeviceID) == 1 })
	if tap.seen(testRecoveryPassword[:20]) || tap.seen(agentproto.TypeSecurityReport) || tap.seen(agentproto.TypeAgentConfig) {
		t.Fatal("the relay read the encrypted session")
	}
	ra.ws.Close(websocket.StatusNormalClosure, "")
	waitFor(t, "offline", func() bool { return !e.srv.hub.online(cfg.DeviceID) })

	// An older agent still works, in plaintext.
	old, err := dialRaw(t, relay, cfg, rawOld)
	if err != nil {
		t.Fatalf("old agent: %v", err)
	}
	old.drain()
	waitFor(t, "online", func() bool { return e.srv.hub.online(cfg.DeviceID) })
	if e.srv.hub.channelEncrypted(cfg.DeviceID) {
		t.Fatal("old agent marked encrypted")
	}
	if admin.do("GET", "/api/v1/devices/"+cfg.DeviceID, nil, &dev); dev.ChannelEncrypted {
		t.Fatal("device of an old agent shows an encrypted channel")
	}
	hb, _ := old.sess.Seal(agentproto.TypeHeartbeat, "", agentproto.Heartbeat{LoggedInUser: "plain-user-marker"})
	old.send(t, hb)
	waitFor(t, "plaintext on the wire", func() bool { return tap.seen("plain-user-marker") })
}

func TestChannelTamperReplayStrip(t *testing.T) {
	e := newEnv(t)
	t.Cleanup(e.srv.bgCancel)
	admin, _ := e.signedInAdmin()
	cfg := enrolledAgent(t, e, admin)

	// A sealed frame altered on the way ends the session.
	ra, err := dialRaw(t, e.ts.URL, cfg, rawNew)
	if err != nil {
		t.Fatal(err)
	}
	hb, _ := ra.sess.Seal(agentproto.TypeHeartbeat, "", agentproto.Heartbeat{})
	hb.Box[len(hb.Box)-3] ^= 0x40
	ra.send(t, hb)
	if code := ra.closedWith(t); code != 4401 {
		t.Fatalf("tampered frame: close %d", code)
	}
	waitFor(t, "offline", func() bool { return !e.srv.hub.online(cfg.DeviceID) })

	// A replayed frame too.
	ra, err = dialRaw(t, e.ts.URL, cfg, rawNew)
	if err != nil {
		t.Fatal(err)
	}
	hb, _ = ra.sess.Seal(agentproto.TypeHeartbeat, "", agentproto.Heartbeat{})
	ra.send(t, hb)
	ra.send(t, hb)
	if code := ra.closedWith(t); code != 4401 {
		t.Fatalf("replayed frame: close %d", code)
	}
	waitFor(t, "offline", func() bool { return !e.srv.hub.online(cfg.DeviceID) })

	// A plaintext frame on an encrypted session too.
	ra, err = dialRaw(t, e.ts.URL, cfg, rawNew)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := agentproto.NewEnvelope(agentproto.TypeHeartbeat, "", 2, agentproto.Heartbeat{})
	plain.Sign(cfg.Key(), ra.sess.Nonce, agentproto.ToServer)
	ra.send(t, plain)
	if code := ra.closedWith(t); code != 4401 {
		t.Fatalf("plaintext frame: close %d", code)
	}
	waitFor(t, "offline", func() bool { return !e.srv.hub.online(cfg.DeviceID) })

	// An agent that supports the channel but saw no offer: refused, no
	// plaintext session.
	_, err = dialRaw(t, e.ts.URL, cfg, rawStripped)
	if code := websocket.CloseStatus(err); code != 4401 {
		t.Fatalf("stripped offer: %v", err)
	}
	if e.srv.hub.online(cfg.DeviceID) {
		t.Fatal("online without the channel")
	}
}
