package securechannel

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"testing"

	"github.com/flynn/noise"
)

// browserInitiator is the handshake written out step by step, the way the browser's own
// implementation (web/src/outpost/noise.ts) does it, sharing nothing with flynn/noise's state
// machine: only X25519, HMAC-SHA256 and SHA-256 from the standard library, and the bare AEAD.
// If the Go side ever drifts from what is written here (the protocol name, the order the
// prologue and keys are hashed in, the key derivation, the record header), browsers stop
// connecting, and this is the test that says so.
type browserInitiator struct {
	t      *testing.T
	h, ck  []byte
	k      [32]byte
	n      uint64
	e, s   *ecdh.PrivateKey
	k1, k2 [32]byte
}

func (b *browserInitiator) mixHash(d []byte) {
	sum := sha256.Sum256(append(bytes.Clone(b.h), d...))
	b.h = sum[:]
}

func hkdf2(ck, ikm []byte) (o1, o2 []byte) {
	mac := func(key []byte, parts ...[]byte) []byte {
		m := hmac.New(sha256.New, key)
		for _, p := range parts {
			m.Write(p)
		}
		return m.Sum(nil)
	}
	temp := mac(ck, ikm)
	o1 = mac(temp, []byte{1})
	return o1, mac(temp, o1, []byte{2})
}

func (b *browserInitiator) mixKey(ikm []byte) {
	var k []byte
	b.ck, k = hkdf2(b.ck, ikm)
	b.k, b.n = [32]byte(k), 0
}

func (b *browserInitiator) dh(priv *ecdh.PrivateKey, pub []byte) []byte {
	b.t.Helper()
	p, err := ecdh.X25519().NewPublicKey(pub)
	must(b.t, err)
	out, err := priv.ECDH(p)
	must(b.t, err)
	return out
}

func (b *browserInitiator) encryptAndHash(pt []byte) []byte {
	ct := noise.CipherChaChaPoly.Cipher(b.k).Encrypt(nil, b.n, b.h, pt)
	b.n++
	b.mixHash(ct)
	return ct
}

// first builds "-> e, es, [s,] ss" with no payload.
func (b *browserInitiator) first(pattern string, static noise.DHKey, rs, prologue []byte) []byte {
	b.t.Helper()
	var err error
	b.s, err = ecdh.X25519().NewPrivateKey(static.Private)
	must(b.t, err)
	if !bytes.Equal(b.s.PublicKey().Bytes(), static.Public) {
		b.t.Fatal("the standard library derives another public key from the same private key")
	}
	name := []byte("Noise_" + pattern + "_25519_ChaChaPoly_SHA256")
	if len(name) > 32 {
		b.t.Fatalf("protocol name %q needs hashing", name)
	}
	b.h = append(name, make([]byte, 32-len(name))...)
	b.ck = bytes.Clone(b.h)
	b.mixHash(prologue)
	if pattern == "KK" {
		b.mixHash(static.Public) // pre-message: -> s
	}
	b.mixHash(rs) // pre-message: <- s

	b.e, err = ecdh.X25519().GenerateKey(rand.Reader)
	must(b.t, err)
	msg := b.e.PublicKey().Bytes()
	b.mixHash(msg)
	b.mixKey(b.dh(b.e, rs))
	if pattern == "IK" {
		msg = append(msg, b.encryptAndHash(static.Public)...)
	}
	b.mixKey(b.dh(b.s, rs))
	return append(msg, b.encryptAndHash(nil)...)
}

// finish reads "<- e, ee, se" and splits the transport keys.
func (b *browserInitiator) finish(reply []byte) {
	b.t.Helper()
	if len(reply) != 32+16 {
		b.t.Fatalf("the host's answer is %d bytes", len(reply))
	}
	re := reply[:32]
	b.mixHash(re)
	b.mixKey(b.dh(b.e, re))
	b.mixKey(b.dh(b.s, re))
	pt, err := noise.CipherChaChaPoly.Cipher(b.k).Decrypt(nil, b.n, b.h, reply[32:])
	if err != nil || len(pt) != 0 {
		b.t.Fatalf("the host's answer does not verify: %v", err)
	}
	b.mixHash(reply[32:])
	k1, k2 := hkdf2(b.ck, nil)
	b.k1, b.k2 = [32]byte(k1), [32]byte(k2)
}

func TestAnInitiatorWrittenLikeTheBrowsersInteroperates(t *testing.T) {
	for _, pattern := range patterns {
		t.Run(pattern, func(t *testing.T) {
			p := newParties(t)
			_, resp := p.configs(pattern)
			host, err := NewHandshake(resp)
			must(t, err)

			b := &browserInitiator{t: t}
			msg1 := b.first(pattern, p.client, p.host.Public, Prologue(pattern, p.hostID, p.clientID()))
			payload, _, _, err := host.ReadMessage(nil, msg1)
			if err != nil {
				t.Fatalf("the host refused the first message: %v", err)
			}
			if len(payload) != 0 || !bytes.Equal(host.PeerStatic(), p.client.Public) {
				t.Fatal("the host read another key or a payload from the first message")
			}
			msg2, cs1, cs2, err := host.WriteMessage(nil, nil)
			must(t, err)
			b.finish(msg2)
			if !bytes.Equal(b.h, host.ChannelBinding()) {
				t.Fatal("the two ends disagree on the handshake hash")
			}
			if b.k1 != cs1.UnsafeKey() || b.k2 != cs2.UnsafeKey() {
				t.Fatal("the two ends derived different transport keys")
			}

			// The record layer: u32 message id, u8 flags (1 = last), then the body; the nonce is
			// the record's position in its direction.
			sess := NewSession(false, cs1, cs2)
			tx, rx := noise.CipherChaChaPoly.Cipher(b.k1), noise.CipherChaChaPoly.Cipher(b.k2)
			record := func(n uint64, id uint32, flags byte, body string) []byte {
				pt := append(binary.BigEndian.AppendUint32(nil, id), flags)
				return tx.Encrypt(nil, n, nil, append(pt, body...))
			}
			if got, err := sess.Open(record(0, 0, 0, `{"jsonrpc":`)); err != nil || got != nil {
				t.Fatalf("first fragment from the browser: %q %v", got, err)
			}
			got, err := sess.Open(record(1, 0, 1, `"2.0"}`))
			if err != nil || string(got) != `{"jsonrpc":"2.0"}` {
				t.Fatalf("message from the browser: %q %v", got, err)
			}
			for n, msg := range []string{"first answer", "second answer"} {
				recs, err := sess.Seal([]byte(msg))
				must(t, err)
				pt, err := rx.Decrypt(nil, uint64(n), nil, recs[0])
				if err != nil {
					t.Fatalf("the browser could not open record %d: %v", n, err)
				}
				want := append(binary.BigEndian.AppendUint32(nil, uint32(n)), 1)
				if !bytes.Equal(pt, append(want, msg...)) {
					t.Fatalf("record %d decrypts to %q", n, pt)
				}
			}
		})
	}
}
