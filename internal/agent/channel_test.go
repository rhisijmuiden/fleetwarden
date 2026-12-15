package agent

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// fakeServer plays the management server's side of a session. offer adds a
// channel offer to the challenge; badSig signs it with another key.
func fakeServer(t *testing.T, serverKey ed25519.PrivateKey, devPub ed25519.PublicKey, offer, badSig bool, got chan<- *agentproto.Auth, inv chan<- bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ctx := r.Context()
		nonce := []byte("0123456789abcdef0123456789abcdef")
		c := agentproto.Challenge{Nonce: nonce, ServerTime: time.Now(), ProtocolVersion: agentproto.Version}
		ck, _ := agentproto.NewChannelKey()
		if offer {
			c.Channel, c.ChannelKey = agentproto.ChannelV1, ck.Public()
		}
		ch, _ := agentproto.NewEnvelope(agentproto.TypeChallenge, "", 0, c)
		if offer {
			key := serverKey
			if badSig {
				_, key, _ = ed25519.GenerateKey(nil)
			}
			ch.Sign(key, nonce, agentproto.ToAgent)
		}
		if writeEnvelope(ctx, ws, ch) != nil {
			return
		}
		first, err := readEnvelope(ctx, ws, 5*time.Second)
		if err != nil {
			return
		}
		sess := agentproto.NewSession(nonce, serverKey, devPub, agentproto.ToAgent)
		var a agentproto.Auth
		if sess.Open(first) != nil || first.Decode(&a) != nil {
			return
		}
		got <- &a
		if offer && len(a.ChannelKey) > 0 {
			if sess.StartChannel(ck, a.ChannelKey) != nil {
				return
			}
		}
		wel, _ := sess.Seal(agentproto.TypeWelcome, "", agentproto.Welcome{DeviceID: a.DeviceID, HeartbeatSeconds: 60, InventoryMinutes: 60, InventoryRequired: true})
		if writeEnvelope(ctx, ws, wel) != nil {
			return
		}
		for {
			e, err := readEnvelope(ctx, ws, 10*time.Second)
			if err != nil || sess.Open(e) != nil {
				return
			}
			if e.Type == agentproto.TypeInventory {
				inv <- sess.Encrypted()
				return
			}
		}
	}))
}

func channelAgent(t *testing.T, server string, serverPub ed25519.PublicKey) (*Agent, ed25519.PublicKey) {
	t.Helper()
	devPub, devKey, _ := ed25519.GenerateKey(nil)
	path := filepath.Join(t.TempDir(), "agent.json")
	if err := SaveConfig(path, Config{Server: server, DeviceID: "dev-1", PrivateKey: devKey.Seed(), ServerPublicKey: serverPub}); err != nil {
		t.Fatal(err)
	}
	return &Agent{ConfigPath: path, StateDir: t.TempDir(), Once: true,
		Collect: func(context.Context) (agentproto.Inventory, error) { return agentproto.Inventory{Hostname: "PC"}, nil }}, devPub
}

func TestChannelNegotiation(t *testing.T) {
	serverPub, serverKey, _ := ed25519.GenerateKey(nil)
	for _, tc := range []struct {
		name      string
		offer     bool
		encrypted bool
	}{
		{"older server: plaintext", false, false},
		{"newer server: encrypted", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, inv := make(chan *agentproto.Auth, 4), make(chan bool, 4)
			// The device key is only known after the agent exists.
			a, devPub := channelAgent(t, "http://placeholder", serverPub)
			ts := fakeServer(t, serverKey, devPub, tc.offer, false, got, inv)
			defer ts.Close()
			cfg, _ := LoadConfig(a.ConfigPath)
			cfg.Server = ts.URL
			_ = SaveConfig(a.ConfigPath, cfg)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			go a.Run(ctx) //nolint:errcheck
			select {
			case au := <-got:
				if !agentproto.SupportsChannel(au.Channels) || (len(au.ChannelKey) > 0) != tc.offer {
					t.Fatalf("auth: %+v", au)
				}
			case <-ctx.Done():
				t.Fatal("no auth")
			}
			select {
			case enc := <-inv:
				if enc != tc.encrypted {
					t.Fatalf("encrypted %v, want %v", enc, tc.encrypted)
				}
			case <-ctx.Done():
				t.Fatal("no inventory")
			}
		})
	}
}

// An offer that is not signed with the pinned server key is refused: the
// agent sends no auth at all.
func TestChannelOfferBadSignature(t *testing.T) {
	serverPub, serverKey, _ := ed25519.GenerateKey(nil)
	got, inv := make(chan *agentproto.Auth, 4), make(chan bool, 4)
	a, devPub := channelAgent(t, "http://placeholder", serverPub)
	ts := fakeServer(t, serverKey, devPub, true, true, got, inv)
	defer ts.Close()
	cfg, _ := LoadConfig(a.ConfigPath)
	cfg.Server = ts.URL
	_ = SaveConfig(a.ConfigPath, cfg)
	a.init()
	err := a.session(context.Background(), cfg, false)
	if err == nil {
		t.Fatal("session with a forged offer")
	}
	select {
	case au := <-got:
		raw, _ := json.Marshal(au)
		t.Fatalf("auth sent after a forged offer: %s", raw)
	default:
	}
}
