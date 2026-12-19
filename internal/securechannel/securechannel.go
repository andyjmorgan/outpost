// Package securechannel is the Noise layer between a client and a host: the
// handshake, the prologue that binds both identities, and the record layer
// that fragments application messages inside the encryption.
//
// The relay between the two ends carries these frames and holds no keys.
package securechannel

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/flynn/noise"
)

// Outer frame kinds. The relay can read these and nothing inside them
// beyond KindOpen and KindClose.
const (
	KindOpen      byte = 1 // client -> host, cleartext JSON routing metadata
	KindHandshake byte = 2 // Noise handshake message
	KindTransport byte = 3 // Noise transport record
	KindClose     byte = 4 // cleartext reason code
	// KindDial is a machine asking the relay for a channel to another of its owner's machines
	// (host -> relay, cleartext JSON {"target": deviceId}). Machines from before it drop it.
	KindDial byte = 5
)

// DialBit marks the channel ids a machine picks for the channels it dials: the relay numbers
// the channels it opens to a machine from 1 up, so the two never meet.
const DialBit uint32 = 1 << 31

// Close reasons a host gives.
const (
	ReasonUnknownClient    = "unknown_client"
	ReasonApprovalRequired = "approval_required"
	ReasonNotTrusted       = "not_trusted"
	ReasonHandshakeFailed  = "handshake_failed"
	ReasonDecryptFailed    = "decrypt_failed"
	ReasonProtocolError    = "protocol_error"
	ReasonBackpressure     = "backpressure"
	ReasonRevoked          = "revoked"
	ReasonGrantExpired     = "grant_expired"
	ReasonHostGone         = "host_gone"
	// ReasonRelayMoved is the relay's: this path to the machine is closing while the machine
	// stays online (it reconnected, or the relay is being restarted). Connect again at once.
	ReasonRelayMoved = "relay_moved"
	// Reasons the relay gives for refusing or ending a channel of a client's one socket (API v2).
	ReasonHostOffline      = "host_offline"      // no such machine, not the client's, or not connected
	ReasonRelayUnavailable = "relay_unavailable" // the relay could not look the machine up: try again
	ReasonTooManyChannels  = "too_many_channels" // the socket has as many channels as it may
	// Sibling channels (machine to machine).
	ReasonSiblingOff     = "sibling_access_off" // the server's siblingAccess switch is off
	ReasonNotAllowed     = "not_allowed"        // the relay refused the dial (CHECK 1)
	ReasonTargetOffline  = "target_offline"
	ReasonUnknownSibling = "unknown_sibling" // the target does not know the caller's key
	ReasonLevelChanged   = "level_changed"
)

// How the relay tells a machine that it was removed and its sign-in ended with it, so the agent
// deletes the sign-in it saved: the reason of close code 4403 on a live socket, and a header on
// the 403 that answers a connection. Only the relay says either. A 403 without the header, such
// as one from a proxy in front of the relay, means no such thing.
const (
	CloseSignInEnded  = "sign-in ended"
	SignInHeader      = "X-Outpost-Sign-In"
	SignInHeaderEnded = "ended"
)

const (
	// MaxPlaintextRecord keeps every Noise message under the 65535 byte
	// limit once the 16 byte tag is added.
	MaxPlaintextRecord = 48 * 1024
	recordHeader       = 5 // u32 message id + u8 flags
	flagLast           = 1
	// MaxMessage caps one reassembled application message.
	MaxMessage = 32 << 20
	// MaxPartial caps how many messages may be in flight at once in one
	// direction, so interleaving cannot be used to exhaust memory.
	MaxPartial = 16
)

// Suite is fixed: no negotiation, no downgrade.
var Suite = noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256)

// GenerateKeypair makes a static X25519 key.
func GenerateKeypair() (noise.DHKey, error) { return Suite.GenerateKeypair(rand.Reader) }

// ClientID is derived from the client's static key, so a relay cannot make a
// host associate an approved ID with a different key.
func ClientID(pub []byte) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:16])
}

// Prologue binds the protocol version, pattern and both identities into the
// handshake hash. Fields are length-prefixed so the encoding is canonical, for
// fields under 64 KiB: a host id and a 32-character client id are far below it.
func Prologue(pattern, hostID, clientID string) []byte {
	var b []byte
	for _, f := range []string{"outpost/1", pattern, hostID, clientID} {
		b = binary.BigEndian.AppendUint16(b, uint16(len(f)))
		b = append(b, f...)
	}
	return b
}

// SiblingPrologue binds a machine-to-machine channel to both machines' device ids, under a
// label no browser channel uses, so neither kind of handshake can stand in for the other.
func SiblingPrologue(source, target string) []byte {
	var b []byte
	for _, f := range []string{"outpost-sibling/1", "IK", source, target} {
		b = binary.BigEndian.AppendUint16(b, uint16(len(f)))
		b = append(b, f...)
	}
	return b
}

// HandshakeConfig describes one side of a handshake.
type HandshakeConfig struct {
	Pattern    string // "IK" (pairing) or "KK" (paired)
	Initiator  bool
	Static     noise.DHKey
	PeerStatic []byte // required for KK, and for the IK initiator
	Prologue   []byte
}

// NewHandshake starts a handshake.
func NewHandshake(c HandshakeConfig) (*noise.HandshakeState, error) {
	var p noise.HandshakePattern
	switch c.Pattern {
	case "IK":
		p = noise.HandshakeIK
	case "KK":
		p = noise.HandshakeKK
	default:
		return nil, fmt.Errorf("unsupported pattern %q", c.Pattern)
	}
	return noise.NewHandshakeState(noise.Config{
		CipherSuite:   Suite,
		Random:        rand.Reader,
		Pattern:       p,
		Initiator:     c.Initiator,
		Prologue:      c.Prologue,
		StaticKeypair: c.Static,
		PeerStatic:    c.PeerStatic,
	})
}

// Session is the two cipher states of a finished handshake plus the record
// layer. Seal may be called by one goroutine and Open by another; neither is
// safe for concurrent use with itself. Records must reach the wire in the
// order Seal produced them.
type Session struct {
	enc, dec *noise.CipherState
	nextID   uint32
	partial  map[uint32][]byte
	// What Open will hold of the peer's: MaxMessage and MaxPartial unless LimitReceive lowered
	// them.
	maxMessage, maxPartial int
}

// LimitReceive sets what Open will reassemble from the peer: the size of one message and how
// many may be in flight at once. An endpoint that expects only small messages, or does not
// yet know who the peer is, uses it so that no one peer can have it hold MaxPartial messages
// of MaxMessage each. Zero, or a value above the default, means the default, so a later call
// can lift an earlier limit. Call it from the goroutine that calls Open.
func (s *Session) LimitReceive(maxMessage, maxPartial int) {
	s.maxMessage, s.maxPartial = MaxMessage, MaxPartial
	if maxMessage > 0 && maxMessage < MaxMessage {
		s.maxMessage = maxMessage
	}
	if maxPartial > 0 && maxPartial < MaxPartial {
		s.maxPartial = maxPartial
	}
}

// NewSession takes the cipher states in the order flynn/noise returns them:
// cs1 encrypts initiator to responder, cs2 responder to initiator.
func NewSession(initiator bool, cs1, cs2 *noise.CipherState) *Session {
	s := &Session{enc: cs2, dec: cs1, partial: map[uint32][]byte{}, maxMessage: MaxMessage, maxPartial: MaxPartial}
	if initiator {
		s.enc, s.dec = cs1, cs2
	}
	return s
}

// Seal fragments one application message into encrypted records.
func (s *Session) Seal(msg []byte) ([][]byte, error) {
	if len(msg) == 0 || len(msg) > MaxMessage {
		return nil, errors.New("message is empty or too large")
	}
	id := s.nextID
	s.nextID++
	const chunk = MaxPlaintextRecord - recordHeader
	out := make([][]byte, 0, len(msg)/chunk+1)
	for len(msg) > 0 {
		n := min(len(msg), chunk)
		pt := make([]byte, recordHeader, recordHeader+n)
		binary.BigEndian.PutUint32(pt, id)
		if n == len(msg) {
			pt[4] = flagLast
		}
		pt = append(pt, msg[:n]...)
		msg = msg[n:]
		ct, err := s.enc.Encrypt(nil, nil, pt)
		if err != nil {
			return nil, err
		}
		out = append(out, ct)
	}
	return out, nil
}

// Open decrypts one record. msg is non-nil when a whole message is complete.
// Records of different messages may interleave. Any error is fatal for the
// channel: the caller must close it, never skip the record and continue.
func (s *Session) Open(record []byte) (msg []byte, err error) {
	pt, err := s.dec.Decrypt(nil, nil, record)
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	if len(pt) <= recordHeader {
		return nil, errors.New("short record")
	}
	id, last := binary.BigEndian.Uint32(pt), pt[4]&flagLast != 0
	buf, started := s.partial[id]
	if !started && len(s.partial) >= s.maxPartial {
		return nil, errors.New("too many messages in flight")
	}
	if len(buf)+len(pt)-recordHeader > s.maxMessage {
		return nil, errors.New("message too large")
	}
	buf = append(buf, pt[recordHeader:]...)
	if !last {
		s.partial[id] = buf
		return nil, nil
	}
	delete(s.partial, id)
	return buf, nil
}
