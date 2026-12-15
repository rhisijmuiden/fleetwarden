package agentproto

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
)

// encryptedPair returns an agent and a server session that agreed on a channel.
func encryptedPair(t *testing.T) (agent, server *Session) {
	t.Helper()
	agentPub, agentKey := keys(t)
	serverPub, serverKey := keys(t)
	nonce := []byte("0123456789abcdef0123456789abcdef")
	agent = NewSession(nonce, agentKey, serverPub, ToServer)
	server = NewSession(nonce, serverKey, agentPub, ToAgent)
	sk, _ := NewChannelKey()
	ak, _ := NewChannelKey()
	if err := server.StartChannel(sk, ak.Public()); err != nil {
		t.Fatal(err)
	}
	if err := agent.StartChannel(ak, sk.Public()); err != nil {
		t.Fatal(err)
	}
	return agent, server
}

func TestChannelRoundTrip(t *testing.T) {
	agent, server := encryptedPair(t)
	if !agent.Encrypted() || !server.Encrypted() {
		t.Fatal("not encrypted")
	}
	report := SecurityReport{Volumes: []SecureVolume{{Mount: "C:", Method: "bitlocker", Keys: []RecoveryKey{{ID: "{A1B2}", Password: "123456-654321-111111-222222-333333-444444-555555-666666"}}}}}
	e, err := agent.Seal(TypeSecurityReport, "req-1", report)
	if err != nil {
		t.Fatal(err)
	}
	wire, _ := json.Marshal(e)
	if e.Type != TypeSealed || bytes.Contains(wire, []byte("654321")) || bytes.Contains(wire, []byte(TypeSecurityReport)) || bytes.Contains(wire, []byte("req-1")) {
		t.Fatalf("readable on the wire: %s", wire)
	}
	var got Envelope
	_ = json.Unmarshal(wire, &got)
	if err := server.Open(&got); err != nil {
		t.Fatalf("open: %v", err)
	}
	var back SecurityReport
	if got.Type != TypeSecurityReport || got.ID != "req-1" || got.Decode(&back) != nil || back.Volumes[0].Keys[0].Password != report.Volumes[0].Keys[0].Password {
		t.Fatalf("round trip: %+v", got)
	}

	// And the other way.
	s1, _ := server.Seal(TypeInventoryRequest, "", nil)
	if err := agent.Open(s1); err != nil || s1.Type != TypeInventoryRequest {
		t.Fatalf("server to agent: %v %+v", err, s1)
	}
}

func TestChannelTamperReplayPlain(t *testing.T) {
	agent, server := encryptedPair(t)
	e1, _ := agent.Seal(TypeHeartbeat, "", Heartbeat{LoggedInUser: "alice"})
	replay := *e1
	replay.Box = bytes.Clone(e1.Box)
	if err := server.Open(e1); err != nil {
		t.Fatal(err)
	}
	if err := server.Open(&replay); err == nil {
		t.Fatal("replayed frame accepted")
	}

	e2, _ := agent.Seal(TypeHeartbeat, "", Heartbeat{LoggedInUser: "bob"})
	e2.Box[len(e2.Box)/2] ^= 1
	if err := server.Open(e2); err == nil {
		t.Fatal("tampered frame accepted")
	}

	// A frame moved to another sequence number fails (the number is the nonce).
	e3, _ := agent.Seal(TypeHeartbeat, "", nil)
	e3.Seq += 5
	if err := server.Open(e3); err == nil {
		t.Fatal("renumbered frame accepted")
	}

	// A plaintext (signed) frame is refused on an encrypted session.
	plainAgent := NewSession(agent.Nonce, agent.key, agent.peer, ToServer)
	plainAgent.sendSeq = 50
	p, _ := plainAgent.Seal(TypeHeartbeat, "", nil)
	if err := server.Open(p); err == nil {
		t.Fatal("plaintext frame accepted on an encrypted session")
	}
	// A sealed frame on a plaintext session too.
	ps := NewSession(agent.Nonce, server.key, server.peer, ToAgent)
	e4, _ := agent.Seal(TypeHeartbeat, "", nil)
	if err := ps.Open(e4); err == nil {
		t.Fatal("sealed frame accepted on a plaintext session")
	}
	// A frame for the other direction cannot be reflected.
	s1, _ := server.Seal(TypeInventoryRequest, "", nil)
	if err := server.Open(s1); err == nil {
		t.Fatal("reflected frame accepted")
	}
}

// A session with other channel keys (same device and server keys, same
// nonce) cannot read the frames.
func TestChannelWrongKey(t *testing.T) {
	agentPub, agentKey := keys(t)
	serverPub, serverKey := keys(t)
	nonce := []byte("0123456789abcdef0123456789abcdef")
	agent := NewSession(nonce, agentKey, serverPub, ToServer)
	server := NewSession(nonce, serverKey, agentPub, ToAgent)
	sk, _ := NewChannelKey()
	ak, _ := NewChannelKey()
	mk, _ := NewChannelKey() // a relay's key
	_ = agent.StartChannel(ak, sk.Public())
	_ = server.StartChannel(sk, mk.Public())
	e, _ := agent.Seal(TypeHeartbeat, "", nil)
	if err := server.Open(e); err == nil {
		t.Fatal("frame opened with other channel keys")
	}
}

func TestTransferCipher(t *testing.T) {
	key := NewTransferKey()
	up, _ := NewTransferCipher(key, "t1", ToAgent)
	plain := bytes.Repeat([]byte("secret file content "), TransferSegment/5) // a few records
	sealed := up.Seal(0, plain)
	if bytes.Contains(sealed, []byte("secret file")) {
		t.Fatal("plaintext in the sealed stream")
	}
	got, err := io.ReadAll(up.Reader(bytes.NewReader(sealed)))
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("reader: %v %d", err, len(got))
	}
	// Exactly one full record, and an empty file.
	for _, n := range []int{TransferSegment, 0} {
		s := up.Seal(0, plain[:n])
		if got, err := io.ReadAll(up.Reader(bytes.NewReader(s))); err != nil || len(got) != n {
			t.Fatalf("%d bytes: %v %d", n, err, len(got))
		}
	}
	// Another transfer, direction or record number fails.
	other, _ := NewTransferCipher(key, "t2", ToAgent)
	back, _ := NewTransferCipher(key, "t1", ToServer)
	if _, err := other.Open(0, sealed); err == nil {
		t.Fatal("opened as another transfer")
	}
	if _, err := back.Open(0, sealed); err == nil {
		t.Fatal("opened in the other direction")
	}
	if _, err := up.Open(1, sealed); err == nil {
		t.Fatal("opened at another record number")
	}
	// Swapped records fail.
	swapped := append(bytes.Clone(sealed[TransferRecord:2*TransferRecord]), sealed[:TransferRecord]...)
	if _, err := up.Open(0, swapped); err == nil {
		t.Fatal("swapped records accepted")
	}
	// A posted chunk fills TransferChunk exactly.
	if n := len(up.Seal(0, make([]byte, TransferSealedChunk))); n != TransferChunk {
		t.Fatalf("sealed chunk: %d", n)
	}
	if _, err := NewTransferCipher(key[:5], "t1", ToAgent); err == nil {
		t.Fatal("short key accepted")
	}
}
