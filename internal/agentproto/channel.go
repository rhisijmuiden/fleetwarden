package agentproto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"slices"
)

// End-to-end encryption of the agent session.
//
// A satellite server (or any TLS-terminating relay) sits between agent and
// management server and can read everything TLS protects. The session
// therefore carries its own encryption, negotiated so older agents and
// servers keep working:
//
//   - The server's challenge is signed with the server key the agent pinned
//     at enrollment and carries an ephemeral X25519 key (ChannelKey) and the
//     channel version (Channel).
//   - The agent advertises the versions it supports in its signed auth
//     (Channels) and, when the challenge offered one, adds its own ephemeral
//     X25519 key. A server that offered a channel refuses an agent that
//     supports it but sent no key: a relay stripped the offer.
//   - Both sides derive one AES-256-GCM key per direction with HKDF-SHA256
//     over the shared secret, the session nonce and both ephemeral keys.
//     From then on (the welcome onwards) every envelope is signed as before
//     and then sealed whole into an envelope of type TypeSealed; the
//     sequence number is the AEAD nonce (one key per direction, numbers
//     only go up), so a frame cannot be replayed, reordered or altered.
//
// What a relay still sees: that a session exists, which device it is (the
// auth message), the timing and sizes of frames.

// ChannelV1 is the channel version: X25519, HKDF-SHA256, AES-256-GCM.
const ChannelV1 = "e2e-v1"

// TypeSealed is an encrypted envelope; Box holds the sealed signed envelope.
const TypeSealed = "sealed"

// ChannelKey is an ephemeral X25519 key for one session.
type ChannelKey struct{ priv *ecdh.PrivateKey }

// NewChannelKey creates a key.
func NewChannelKey() (*ChannelKey, error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &ChannelKey{priv: k}, nil
}

// Public returns the public key.
func (k *ChannelKey) Public() []byte { return k.priv.PublicKey().Bytes() }

// SupportsChannel reports whether a list of channel versions holds ChannelV1.
func SupportsChannel(versions []string) bool { return slices.Contains(versions, ChannelV1) }

// ErrChannel is returned for a frame that fails decryption or arrives
// unsealed on an encrypted session.
var ErrChannel = errors.New("agentproto: frame failed decryption")

type channel struct {
	send, recv cipher.AEAD
}

func newGCM(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// StartChannel derives the session keys from this side's ephemeral key and
// the peer's public key and switches the session to sealed envelopes: every
// message sealed or opened after this call is encrypted.
func (s *Session) StartChannel(own *ChannelKey, peer []byte) error {
	pub, err := ecdh.X25519().NewPublicKey(peer)
	if err != nil {
		return err
	}
	secret, err := own.priv.ECDH(pub)
	if err != nil {
		return err
	}
	serverPub, agentPub := own.Public(), peer
	if s.out == ToServer { // this is the agent
		serverPub, agentPub = peer, own.Public()
	}
	info := make([]byte, 0, 64+2*len(serverPub))
	info = append(info, "fleetwarden-agent-channel-v1\x00"...)
	info = append(info, serverPub...)
	info = append(info, agentPub...)
	keys, err := hkdf.Key(sha256.New, secret, s.Nonce, string(info), 64)
	if err != nil {
		return err
	}
	toServer, err := newGCM(keys[:32])
	if err != nil {
		return err
	}
	toAgent, err := newGCM(keys[32:])
	if err != nil {
		return err
	}
	ch := &channel{send: toAgent, recv: toServer}
	if s.out == ToServer {
		ch.send, ch.recv = toServer, toAgent
	}
	s.mu.Lock()
	s.ch = ch
	s.mu.Unlock()
	return nil
}

// Encrypted reports whether the session seals its envelopes.
func (s *Session) Encrypted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ch != nil
}

func seqNonce(seq uint64) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint64(b[4:], seq)
	return b
}

func boxAAD(dir Direction, seq uint64) []byte {
	b := append([]byte("fleetwarden-agent-box-v1\x00"), byte(dir))
	return binary.BigEndian.AppendUint64(b, seq)
}

// seal wraps a signed envelope; the caller holds s.mu.
func (c *channel) seal(e *Envelope, dir Direction) (*Envelope, error) {
	plain, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	return &Envelope{Type: TypeSealed, Seq: e.Seq, Box: c.send.Seal(nil, seqNonce(e.Seq), plain, boxAAD(dir, e.Seq))}, nil
}

// open unwraps a sealed envelope; the inner envelope must carry the same
// sequence number. The caller holds s.mu and checks the signature.
func (c *channel) open(e *Envelope, dir Direction) (*Envelope, error) {
	if e.Type != TypeSealed || len(e.Box) == 0 {
		return nil, ErrChannel
	}
	plain, err := c.recv.Open(nil, seqNonce(e.Seq), e.Box, boxAAD(dir, e.Seq))
	if err != nil {
		return nil, ErrChannel
	}
	var inner Envelope
	if err := json.Unmarshal(plain, &inner); err != nil || inner.Seq != e.Seq || inner.Type == TypeSealed || len(inner.Box) != 0 {
		return nil, ErrChannel
	}
	return &inner, nil
}

// ---- file transfers ----
//
// File transfers do not travel over the WebSocket (PathTransfer). On an
// encrypted session the server puts a random key in the manage request
// (TransferKey), which only the agent can read, and the file travels in
// records of TransferRecord bytes: a random 12-byte nonce, then at most
// TransferSegment bytes of the file sealed with AES-256-GCM. The record
// number and the transfer id are authenticated, so records cannot be moved
// or swapped between transfers; the SHA-256 and size in the request or
// result catch a truncated stream.

const (
	transferOverhead = 12 + 16
	// TransferRecord is the size of a full sealed record.
	TransferRecord = 64 << 10
	// TransferSegment is the plaintext in a full record.
	TransferSegment = TransferRecord - transferOverhead
	// TransferSealedChunk is the plaintext of one posted chunk on an
	// encrypted transfer: its sealed records fill TransferChunk exactly.
	TransferSealedChunk = TransferChunk / TransferRecord * TransferSegment
	// TransferKeySize is the size of a transfer key.
	TransferKeySize = 32
)

// TransferCipher seals and opens the records of one transfer.
type TransferCipher struct {
	aead cipher.AEAD
	id   string
	dir  Direction
}

// NewTransferKey returns a random transfer key.
func NewTransferKey() []byte {
	k := make([]byte, TransferKeySize)
	if _, err := rand.Read(k); err != nil {
		panic(err) // crypto/rand does not fail
	}
	return k
}

// NewTransferCipher creates the cipher of a transfer; dir is the direction
// the file travels (ToServer: from the device, ToAgent: to the device).
func NewTransferCipher(key []byte, transferID string, dir Direction) (*TransferCipher, error) {
	if len(key) != TransferKeySize {
		return nil, errors.New("agentproto: bad transfer key")
	}
	a, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	return &TransferCipher{aead: a, id: transferID, dir: dir}, nil
}

func (t *TransferCipher) aad(n uint64) []byte {
	b := append([]byte("fleetwarden-transfer-v1\x00"), byte(t.dir))
	b = binary.BigEndian.AppendUint64(b, n)
	return append(b, t.id...)
}

// Seal seals plain into records numbered from first on.
func (t *TransferCipher) Seal(first uint64, plain []byte) []byte {
	out := make([]byte, 0, len(plain)+(len(plain)/TransferSegment+1)*transferOverhead)
	for n := first; ; n++ {
		seg := plain[:min(len(plain), TransferSegment)]
		plain = plain[len(seg):]
		nonce := make([]byte, 12)
		if _, err := rand.Read(nonce); err != nil {
			panic(err)
		}
		out = append(out, nonce...)
		out = t.aead.Seal(out, nonce, seg, t.aad(n))
		if len(plain) == 0 {
			return out
		}
	}
}

// Open opens records numbered from first on.
func (t *TransferCipher) Open(first uint64, sealed []byte) ([]byte, error) {
	out := make([]byte, 0, len(sealed))
	for n := first; len(sealed) > 0; n++ {
		rec := sealed[:min(len(sealed), TransferRecord)]
		sealed = sealed[len(rec):]
		if len(rec) < transferOverhead {
			return nil, ErrChannel
		}
		var err error
		if out, err = t.aead.Open(out, rec[:12], rec[12:], t.aad(n)); err != nil {
			return nil, ErrChannel
		}
	}
	return out, nil
}

// Reader decrypts a stream of records.
func (t *TransferCipher) Reader(r io.Reader) io.Reader { return &transferReader{t: t, r: r} }

type transferReader struct {
	t    *TransferCipher
	r    io.Reader
	n    uint64
	buf  []byte
	rec  []byte
	done bool
}

func (x *transferReader) Read(p []byte) (int, error) {
	for len(x.buf) == 0 {
		if x.done {
			return 0, io.EOF
		}
		if x.rec == nil {
			x.rec = make([]byte, TransferRecord)
		}
		k, err := io.ReadFull(x.r, x.rec)
		switch {
		case err == io.EOF:
			return 0, io.EOF
		case err == io.ErrUnexpectedEOF:
			x.done = true // the last, shorter record
		case err != nil:
			return 0, err
		}
		plain, oerr := x.t.Open(x.n, x.rec[:k])
		if oerr != nil {
			return 0, oerr
		}
		x.n++
		x.buf = plain
	}
	k := copy(p, x.buf)
	x.buf = x.buf[k:]
	return k, nil
}
