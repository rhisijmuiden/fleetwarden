package agentproto

import (
	"crypto/ed25519"
	"errors"
	"sync"
)

// Session signs outgoing and verifies incoming envelopes of one WebSocket
// session. It is safe for concurrent use.
type Session struct {
	Nonce []byte

	key     ed25519.PrivateKey
	peer    ed25519.PublicKey
	out, in Direction
	mu      sync.Mutex
	sendSeq uint64
	recvSeq uint64
	ch      *channel // nil: plaintext session (older peer)
}

// NewSession creates a session. own signs outgoing messages, peer verifies
// incoming ones; out is the direction of the messages this side sends.
func NewSession(nonce []byte, own ed25519.PrivateKey, peer ed25519.PublicKey, out Direction) *Session {
	in := ToServer
	if out == ToServer {
		in = ToAgent
	}
	return &Session{Nonce: nonce, key: own, peer: peer, out: out, in: in}
}

// Seal builds and signs the next outgoing message.
func (s *Session) Seal(typ, id string, v any) (*Envelope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := NewEnvelope(typ, id, s.sendSeq+1, v)
	if err != nil {
		return nil, err
	}
	e.Sign(s.key, s.Nonce, s.out)
	if s.ch != nil {
		if e, err = s.ch.seal(e, s.out); err != nil {
			return nil, err
		}
	}
	s.sendSeq++
	return e, nil
}

// ErrBadSignature is returned for a message that fails verification.
var ErrBadSignature = errors.New("agentproto: bad signature or sequence")

// Open verifies an incoming message: a valid signature and a sequence number
// above the previous one. On an encrypted session the message must be
// sealed; Open replaces it with the decrypted, verified envelope.
func (s *Session) Open(e *Envelope) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Seq <= s.recvSeq {
		return ErrBadSignature
	}
	in := e
	if s.ch != nil {
		var err error
		if in, err = s.ch.open(e, s.in); err != nil {
			return err
		}
	} else if e.Type == TypeSealed || len(e.Box) != 0 {
		return ErrBadSignature
	}
	if !in.Verify(s.peer, s.Nonce, s.in) {
		return ErrBadSignature
	}
	s.recvSeq = e.Seq
	*e = *in
	return nil
}
