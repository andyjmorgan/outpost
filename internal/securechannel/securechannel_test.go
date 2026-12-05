package securechannel

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/flynn/noise"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func keypair(t *testing.T) noise.DHKey {
	t.Helper()
	k, err := GenerateKeypair()
	must(t, err)
	return k
}

// parties are the two static keys and the identities a handshake binds.
type parties struct {
	client, host noise.DHKey
	hostID       string
}

func newParties(t *testing.T) parties {
	t.Helper()
	return parties{client: keypair(t), host: keypair(t), hostID: "host-test"}
}

func (p parties) clientID() string { return ClientID(p.client.Public) }

// configs are what a client and a host that agree on everything would use.
func (p parties) configs(pattern string) (ini, resp HandshakeConfig) {
	prologue := Prologue(pattern, p.hostID, p.clientID())
	ini = HandshakeConfig{Pattern: pattern, Initiator: true, Static: p.client, PeerStatic: p.host.Public, Prologue: prologue}
	resp = HandshakeConfig{Pattern: pattern, Static: p.host, Prologue: prologue}
	if pattern == "KK" {
		resp.PeerStatic = p.client.Public
	}
	return ini, resp
}

// transcript is one finished handshake: both messages as they crossed the wire, and both ends.
type transcript struct {
	msg1, msg2   []byte
	client, host *Session
	ini, resp    *noise.HandshakeState
}

// shake runs a whole handshake, failing the test on any error.
func shake(t *testing.T, ini, resp HandshakeConfig) transcript {
	t.Helper()
	tr, stage, err := tryShake(ini, resp)
	if err != nil {
		t.Fatalf("handshake failed at %s: %v", stage, err)
	}
	return tr
}

// tryShake runs a handshake and names the step that refused it.
func tryShake(ini, resp HandshakeConfig) (tr transcript, stage string, err error) {
	if tr.ini, err = NewHandshake(ini); err != nil {
		return tr, "initiator setup", err
	}
	if tr.resp, err = NewHandshake(resp); err != nil {
		return tr, "responder setup", err
	}
	if tr.msg1, _, _, err = tr.ini.WriteMessage(nil, nil); err != nil {
		return tr, "initiator write", err
	}
	if _, _, _, err = tr.resp.ReadMessage(nil, tr.msg1); err != nil {
		return tr, "responder read", err
	}
	var h1, h2 *noise.CipherState
	if tr.msg2, h1, h2, err = tr.resp.WriteMessage(nil, nil); err != nil {
		return tr, "responder write", err
	}
	_, c1, c2, err := tr.ini.ReadMessage(nil, tr.msg2)
	if err != nil {
		return tr, "initiator read", err
	}
	if h1 == nil || h2 == nil || c1 == nil || c2 == nil {
		return tr, "split", fmt.Errorf("the handshake finished without transport keys")
	}
	tr.client, tr.host = NewSession(true, c1, c2), NewSession(false, h1, h2)
	return tr, "", nil
}

func pair(t *testing.T, pattern string) (client, host *Session) {
	t.Helper()
	ini, resp := newParties(t).configs(pattern)
	tr := shake(t, ini, resp)
	return tr.client, tr.host
}

// seal1 seals a message that fits one record.
func seal1(t *testing.T, s *Session, msg string) []byte {
	t.Helper()
	recs, err := s.Seal([]byte(msg))
	must(t, err)
	if len(recs) != 1 {
		t.Fatalf("%d records for a %d byte message", len(recs), len(msg))
	}
	return recs[0]
}

func mustOpen(t *testing.T, s *Session, rec []byte, want string) {
	t.Helper()
	got, err := s.Open(rec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if string(got) != want {
		t.Fatalf("opened %q, want %q", got, want)
	}
}

func mustRefuse(t *testing.T, s *Session, rec []byte, what string) {
	t.Helper()
	if got, err := s.Open(rec); err == nil {
		t.Fatalf("%s was accepted (message %q)", what, got)
	}
}

// craft encrypts a record the sender's Seal would never produce, as a peer holding the channel's
// keys could: any message id, any flags, any body.
func craft(t *testing.T, sender *Session, id uint32, flags byte, body []byte) []byte {
	t.Helper()
	pt := make([]byte, recordHeader, recordHeader+len(body))
	binary.BigEndian.PutUint32(pt, id)
	pt[4] = flags
	ct, err := sender.enc.Encrypt(nil, nil, append(pt, body...))
	must(t, err)
	return ct
}

func flip(b []byte, i int) []byte {
	out := bytes.Clone(b)
	out[i] ^= 0x01
	return out
}

var patterns = []string{"IK", "KK"}

func TestHandshakeGivesKeysForBothDirections(t *testing.T) {
	for _, pattern := range patterns {
		t.Run(pattern, func(t *testing.T) {
			p := newParties(t)
			ini, resp := p.configs(pattern)
			tr := shake(t, ini, resp)

			// Each end learned the other's static key, and it is the one that took part.
			if !bytes.Equal(tr.resp.PeerStatic(), p.client.Public) {
				t.Fatal("the host does not name the client's key")
			}
			if !bytes.Equal(tr.ini.PeerStatic(), p.host.Public) {
				t.Fatal("the client does not name the host's key")
			}
			if !bytes.Equal(tr.ini.ChannelBinding(), tr.resp.ChannelBinding()) || len(tr.ini.ChannelBinding()) != 32 {
				t.Fatal("the two ends disagree on the handshake hash")
			}
			// Neither static key crosses the wire in the clear.
			for _, m := range [][]byte{tr.msg1, tr.msg2} {
				if bytes.Contains(m, p.client.Public) || bytes.Contains(m, p.host.Public) {
					t.Fatal("a static public key is readable in a handshake message")
				}
			}
			wantLen := map[string]int{"IK": 32 + 48 + 16, "KK": 32 + 16}[pattern]
			if len(tr.msg1) != wantLen || len(tr.msg2) != 32+16 {
				t.Fatalf("handshake messages are %d and %d bytes", len(tr.msg1), len(tr.msg2))
			}

			for i := range 3 {
				up, down := fmt.Sprintf("client says %d", i), fmt.Sprintf("host says %d", i)
				mustOpen(t, tr.host, seal1(t, tr.client, up), up)
				mustOpen(t, tr.client, seal1(t, tr.host, down), down)
			}
		})
	}
}

// The two directions use different keys: a record reflected back at its sender, or fed to the
// same end that would have sent it, does not open even though the counters line up.
func TestARecordOpensOnlyInItsOwnDirection(t *testing.T) {
	client, host := pair(t, "KK")
	up, down := seal1(t, client, "to the host"), seal1(t, host, "to the client")
	if client.dec.Nonce() != 0 || host.dec.Nonce() != 0 {
		t.Fatal("the receive counters moved before anything was opened")
	}
	mustRefuse(t, client, up, "the client's own record, reflected")
	mustRefuse(t, host, down, "the host's own record, reflected")
	// Refusing them cost nothing: the real records still open.
	mustOpen(t, host, up, "to the host")
	mustOpen(t, client, down, "to the client")
}

func TestATamperedRecordIsRefused(t *testing.T) {
	client, host := pair(t, "KK")
	const msg = "pay alice 10"
	rec := seal1(t, client, msg)
	if len(rec) != recordHeader+len(msg)+16 {
		t.Fatalf("a record is %d bytes for %d of message", len(rec), len(msg))
	}
	tag := len(rec) - 16
	cases := map[string][]byte{
		"a flipped bit in the message id":  flip(rec, 0),
		"a flipped bit in the flags":       flip(rec, 4),
		"a flipped bit in the body":        flip(rec, recordHeader+4),
		"a flipped first bit of the tag":   flip(rec, tag),
		"a flipped last bit of the tag":    flip(rec, len(rec)-1),
		"a record missing its last byte":   rec[:len(rec)-1],
		"a record missing its tag":         rec[:tag],
		"a record cut inside the header":   rec[:3],
		"a record of only a tag":           rec[tag:],
		"a record missing its first byte":  rec[1:],
		"a record with a byte appended":    append(bytes.Clone(rec), 0),
		"a record with a byte prepended":   append([]byte{0}, rec...),
		"an empty record":                  {},
		"no record at all":                 nil,
		"sixteen zero bytes":               make([]byte, 16),
		"a record of the right size, zero": make([]byte, len(rec)),
	}
	for what, bad := range cases {
		mustRefuse(t, host, bad, what)
	}
	// Every bit of the record is covered by the tag.
	for i := range rec {
		for bit := range 8 {
			bad := bytes.Clone(rec)
			bad[i] ^= 1 << bit
			if _, err := host.Open(bad); err == nil {
				t.Fatalf("flipping bit %d of byte %d went unnoticed", bit, i)
			}
		}
	}
	// A forgery does not move the receive counter, so it cannot be used to knock the real
	// stream out of step (the caller closes the channel on any error all the same).
	if n := host.dec.Nonce(); n != 0 {
		t.Fatalf("refused records advanced the receive counter to %d", n)
	}
	mustOpen(t, host, rec, msg)
}

func TestAReplayedRecordIsRefused(t *testing.T) {
	client, host := pair(t, "KK")
	first, second := seal1(t, client, "rm -rf build"), seal1(t, client, "second")
	mustOpen(t, host, first, "rm -rf build")
	mustRefuse(t, host, first, "the same record a second time")
	mustOpen(t, host, second, "second")
	mustRefuse(t, host, first, "the first record after the second")
	mustRefuse(t, host, second, "the second record a second time")
	if n := host.dec.Nonce(); n != 2 {
		t.Fatalf("two records were opened but the receive counter is %d", n)
	}
}

// The record layer has no reordering window: a record is only ever tried at the next counter.
// One that arrives early is refused; it is not lost, and opens once its turn comes.
func TestRecordsOpenOnlyInTheOrderTheyWereSealed(t *testing.T) {
	client, host := pair(t, "KK")
	a, b, c := seal1(t, client, "a"), seal1(t, client, "b"), seal1(t, client, "c")
	mustRefuse(t, host, b, "the second record before the first")
	mustRefuse(t, host, c, "the third record before the first")
	mustOpen(t, host, a, "a")
	// A dropped record is fatal for everything after it.
	mustRefuse(t, host, c, "the third record with the second missing")
	mustOpen(t, host, b, "b")
	mustOpen(t, host, c, "c")
}

// Two handshakes between the same two keys give unrelated transport keys, so a record captured
// on one channel cannot be played into another.
func TestARecordFromAnotherChannelIsRefused(t *testing.T) {
	for _, pattern := range patterns {
		p := newParties(t)
		ini, resp := p.configs(pattern)
		one, two := shake(t, ini, resp), shake(t, ini, resp)
		if bytes.Equal(one.msg1, two.msg1) || bytes.Equal(one.msg2, two.msg2) {
			t.Fatal("two handshakes sent the same message")
		}
		if bytes.Equal(one.ini.ChannelBinding(), two.ini.ChannelBinding()) {
			t.Fatal("two handshakes ended on the same hash")
		}
		if one.client.enc.UnsafeKey() == two.client.enc.UnsafeKey() || one.host.enc.UnsafeKey() == two.host.enc.UnsafeKey() {
			t.Fatal("two handshakes derived the same transport key")
		}
		rec := seal1(t, one.client, "for channel one")
		mustRefuse(t, two.host, rec, pattern+": a record from an earlier channel")
		mustOpen(t, one.host, rec, "for channel one")
	}
}

// A relay can replay a client's first handshake message at the host, and the host will answer
// it: that much is inherent to IK and KK. What the relay cannot do is get a transport record
// accepted afterwards, because the keys depend on the host's fresh ephemeral key. The host
// relies on exactly this to keep a replayed first message from refreshing a key's idle timer.
func TestAReplayedFirstMessageYieldsNoUsableChannel(t *testing.T) {
	for _, pattern := range patterns {
		t.Run(pattern, func(t *testing.T) {
			ini, resp := newParties(t).configs(pattern)
			genuine := shake(t, ini, resp)
			captured := [][]byte{seal1(t, genuine.client, "one"), seal1(t, genuine.client, "two")}

			again, err := NewHandshake(resp)
			must(t, err)
			if _, _, _, err := again.ReadMessage(nil, genuine.msg1); err != nil {
				t.Fatalf("the replayed first message was refused outright (%v); this test documents that it is not", err)
			}
			msg2, cs1, cs2, err := again.WriteMessage(nil, nil)
			must(t, err)
			if bytes.Equal(msg2, genuine.msg2) {
				t.Fatal("the host answered a replay with the same ephemeral key")
			}
			for i, rec := range captured {
				// A fresh session each time: every captured record is tried as the first one.
				host := NewSession(false, cs1, cs2)
				mustRefuse(t, host, rec, fmt.Sprintf("captured record %d on the replayed handshake", i))
				mustRefuse(t, host, genuine.msg1, "the first handshake message as a record")
			}
			// And the genuine client cannot be made to accept the answer to the replay.
			if _, _, _, err := genuine.ini.ReadMessage(nil, msg2); err == nil {
				t.Fatal("a finished handshake read a second answer")
			}
		})
	}
}

func TestWrongKeysFailTheHandshake(t *testing.T) {
	type mod func(t *testing.T, ini, resp *HandshakeConfig)
	cases := []struct {
		name     string
		patterns []string
		mod      mod
		stage    string
	}{
		{"the client expects another host key", patterns, func(t *testing.T, ini, _ *HandshakeConfig) {
			ini.PeerStatic = keypair(t).Public
		}, "responder read"},
		{"another machine answers with its own key", patterns, func(t *testing.T, _, resp *HandshakeConfig) {
			resp.Static = keypair(t)
		}, "responder read"},
		{"the host expects another client key", []string{"KK"}, func(t *testing.T, _, resp *HandshakeConfig) {
			resp.PeerStatic = keypair(t).Public
		}, "responder read"},
		{"a stranger uses a paired client's id", []string{"KK"}, func(t *testing.T, ini, _ *HandshakeConfig) {
			ini.Static = keypair(t) // the prologue still names the paired client
		}, "responder read"},
		{"the host id differs", patterns, func(_ *testing.T, ini, _ *HandshakeConfig) {
			ini.Prologue = Prologue(ini.Pattern, "another-host", ClientID(ini.Static.Public))
		}, "responder read"},
		{"the client id differs", patterns, func(t *testing.T, _, resp *HandshakeConfig) {
			resp.Prologue = Prologue(resp.Pattern, "host-test", ClientID(keypair(t).Public))
		}, "responder read"},
		{"the prologue names the other pattern", patterns, func(_ *testing.T, ini, _ *HandshakeConfig) {
			other := map[string]string{"IK": "KK", "KK": "IK"}[ini.Pattern]
			ini.Prologue = Prologue(other, "host-test", ClientID(ini.Static.Public))
		}, "responder read"},
		{"the prologue is missing", patterns, func(_ *testing.T, ini, _ *HandshakeConfig) {
			ini.Prologue = nil
		}, "responder read"},
		{"the client speaks KK to a host speaking IK", []string{"IK"}, func(_ *testing.T, ini, _ *HandshakeConfig) {
			ini.Pattern = "KK" // same prologue on both sides: the pattern itself must be bound
		}, "responder read"},
		{"the client speaks IK to a host speaking KK", []string{"KK"}, func(_ *testing.T, ini, _ *HandshakeConfig) {
			ini.Pattern = "IK"
		}, "responder read"},
	}
	for _, tc := range cases {
		for _, pattern := range tc.patterns {
			t.Run(pattern+"/"+tc.name, func(t *testing.T) {
				ini, resp := newParties(t).configs(pattern)
				// The control: these two configurations do agree until the case changes one.
				shake(t, ini, resp)
				tc.mod(t, &ini, &resp)
				_, stage, err := tryShake(ini, resp)
				if err == nil {
					t.Fatal("the handshake completed")
				}
				if stage != tc.stage {
					t.Fatalf("refused at %s (%v), want %s", stage, err, tc.stage)
				}
			})
		}
	}
}

// In IK the host does not know the client's key beforehand, so the handshake alone cannot
// refuse a stranger. What it guarantees is that PeerStatic is the key that really took part,
// and that the client id derived from it is not one the stranger can choose.
func TestIKNamesTheKeyThatTookPart(t *testing.T) {
	p := newParties(t)
	stranger := keypair(t)
	// The stranger claims the paired client's id in the prologue, as it could in the open frame.
	prologue := Prologue("IK", p.hostID, p.clientID())
	tr := shake(t,
		HandshakeConfig{Pattern: "IK", Initiator: true, Static: stranger, PeerStatic: p.host.Public, Prologue: prologue},
		HandshakeConfig{Pattern: "IK", Static: p.host, Prologue: prologue})
	got := tr.resp.PeerStatic()
	if !bytes.Equal(got, stranger.Public) {
		t.Fatal("the host does not name the key that completed the handshake")
	}
	if ClientID(got) == p.clientID() {
		t.Fatal("the stranger's key has the paired client's id")
	}
	if ClientID(got) != ClientID(stranger.Public) {
		t.Fatal("a client id is not a function of the key alone")
	}
}

func TestATamperedHandshakeMessageIsRefused(t *testing.T) {
	for _, pattern := range patterns {
		t.Run(pattern, func(t *testing.T) {
			ini, resp := newParties(t).configs(pattern)
			// The host reading the client's message.
			readFirst := func(msg1 []byte) error {
				hs, err := NewHandshake(resp)
				must(t, err)
				_, _, _, err = hs.ReadMessage(nil, msg1)
				return err
			}
			client, err := NewHandshake(ini)
			must(t, err)
			msg1, _, _, err := client.WriteMessage(nil, nil)
			must(t, err)
			must(t, readFirst(msg1)) // the control: untouched, it is accepted
			for i := range msg1 {
				if readFirst(flip(msg1, i)) == nil {
					t.Fatalf("a flipped bit in byte %d of the first message went unnoticed", i)
				}
			}
			for what, bad := range map[string][]byte{
				"empty": nil, "ephemeral key only": msg1[:32], "missing its last byte": msg1[:len(msg1)-1],
				"with a byte appended": append(bytes.Clone(msg1), 0), "all zero": make([]byte, len(msg1)),
			} {
				if readFirst(bad) == nil {
					t.Fatalf("a first message %s was accepted", what)
				}
			}

			// The client reading the host's answer. Each forgery meets a fresh handshake, since a
			// failed read leaves the state unusable.
			answer := func(mangle func(msg1, msg2 []byte) []byte) (*noise.HandshakeState, []byte, *Session) {
				client, err := NewHandshake(ini)
				must(t, err)
				msg1, _, _, err := client.WriteMessage(nil, nil)
				must(t, err)
				host, err := NewHandshake(resp)
				must(t, err)
				_, _, _, err = host.ReadMessage(nil, msg1)
				must(t, err)
				msg2, h1, h2, err := host.WriteMessage(nil, nil)
				must(t, err)
				return client, mangle(msg1, msg2), NewSession(false, h1, h2)
			}
			client, msg2, host := answer(func(_, msg2 []byte) []byte { return msg2 })
			_, c1, c2, err := client.ReadMessage(nil, msg2) // the control
			must(t, err)
			mustOpen(t, host, seal1(t, NewSession(true, c1, c2), "fine"), "fine")
			for i := range msg2 {
				client, bad, _ := answer(func(_, msg2 []byte) []byte { return flip(msg2, i) })
				if _, _, _, err := client.ReadMessage(nil, bad); err == nil {
					t.Fatalf("a flipped bit in byte %d of the answer went unnoticed", i)
				}
			}
			for what, mangle := range map[string]func(msg1, msg2 []byte) []byte{
				"empty":                    func(_, _ []byte) []byte { return nil },
				"ephemeral key only":       func(_, msg2 []byte) []byte { return msg2[:32] },
				"missing its last byte":    func(_, msg2 []byte) []byte { return msg2[:len(msg2)-1] },
				"with a byte appended":     func(_, msg2 []byte) []byte { return append(bytes.Clone(msg2), 0) },
				"all zero":                 func(_, msg2 []byte) []byte { return make([]byte, len(msg2)) },
				"the client's own message": func(msg1, _ []byte) []byte { return msg1 },
			} {
				client, bad, _ := answer(mangle)
				if _, _, _, err := client.ReadMessage(nil, bad); err == nil {
					t.Fatalf("an answer %s was accepted", what)
				}
			}
		})
	}
}

// The suite is fixed and there is nothing to negotiate: anything but the two patterns is
// refused before a byte is sent, and a side missing a key its pattern needs cannot finish.
func TestOnlyTheTwoPatternsWithTheirKeys(t *testing.T) {
	p := newParties(t)
	for _, pattern := range []string{"", "ik", "XX", "NN", "NK", "IKpsk2", "KK "} {
		if _, err := NewHandshake(HandshakeConfig{Pattern: pattern, Initiator: true, Static: p.client, PeerStatic: p.host.Public}); err == nil {
			t.Fatalf("pattern %q was accepted", pattern)
		}
	}
	if got := string(Suite.Name()); got != "25519_ChaChaPoly_SHA256" {
		t.Fatalf("the suite is %s", got)
	}
	// A side missing a key it needs gets nowhere (and does not panic on the way).
	for name, drop := range map[string]func(ini, resp *HandshakeConfig){
		"IK/a client without the host's key": func(ini, _ *HandshakeConfig) { ini.PeerStatic = nil },
		"KK/a client without the host's key": func(ini, _ *HandshakeConfig) { ini.PeerStatic = nil },
		"KK/a host without the client's key": func(_, resp *HandshakeConfig) { resp.PeerStatic = nil },
		"IK/a client without its own key":    func(ini, _ *HandshakeConfig) { ini.Static = noise.DHKey{} },
		"KK/a client without its own key":    func(ini, _ *HandshakeConfig) { ini.Static = noise.DHKey{} },
		"IK/a host without its own key":      func(_, resp *HandshakeConfig) { resp.Static = noise.DHKey{} },
		"KK/a host without its own key":      func(_, resp *HandshakeConfig) { resp.Static = noise.DHKey{} },
	} {
		ini, resp := p.configs(name[:2])
		drop(&ini, &resp)
		if _, _, err := tryShake(ini, resp); err == nil {
			t.Fatalf("%s completed a handshake", name)
		}
	}
}

func TestCountersAdvanceAndNeverRepeat(t *testing.T) {
	client, host := pair(t, "KK")
	const n = 200
	seen := map[string]bool{}
	for i := range n {
		if got := client.enc.Nonce(); got != uint64(i) {
			t.Fatalf("before record %d the send counter is %d", i, got)
		}
		// The same plaintext every time: only the counter and the message id differ.
		rec := seal1(t, client, "same")
		if seen[string(rec)] {
			t.Fatalf("record %d repeats an earlier ciphertext", i)
		}
		seen[string(rec)] = true
		if got := host.dec.Nonce(); got != uint64(i) {
			t.Fatalf("before opening record %d the receive counter is %d", i, got)
		}
		mustOpen(t, host, rec, "same")
	}
	if client.enc.Nonce() != n || host.dec.Nonce() != n || client.nextID != n {
		t.Fatalf("after %d records: send %d, receive %d, next id %d", n, client.enc.Nonce(), host.dec.Nonce(), client.nextID)
	}
	// The other direction has its own counter and has not moved.
	if host.enc.Nonce() != 0 || client.dec.Nonce() != 0 {
		t.Fatal("sending one way advanced the other way's counter")
	}
	// A fragmented message uses one counter value per record and one message id.
	big := bytes.Repeat([]byte{7}, 3*MaxPlaintextRecord)
	recs, err := client.Seal(big)
	must(t, err)
	if got := client.enc.Nonce(); got != n+uint64(len(recs)) || client.nextID != n+1 {
		t.Fatalf("after %d fragments: send counter %d, next id %d", len(recs), got, client.nextID)
	}
	// A counter at its limit refuses to wrap round to a nonce already used.
	client.enc.SetNonce(noise.MaxNonce + 1)
	if _, err := client.Seal([]byte("x")); err == nil {
		t.Fatal("sealed with an exhausted counter")
	}
	host.dec.SetNonce(noise.MaxNonce + 1)
	if _, err := host.Open(recs[0]); err == nil {
		t.Fatal("opened with an exhausted counter")
	}
}

func TestMessageSizes(t *testing.T) {
	client, host := pair(t, "KK")
	if _, err := client.Seal(nil); err == nil {
		t.Fatal("sealed no message")
	}
	if _, err := client.Seal([]byte{}); err == nil {
		t.Fatal("sealed an empty message")
	}
	if _, err := client.Seal(make([]byte, MaxMessage+1)); err == nil {
		t.Fatal("sealed a message over the limit")
	}
	if client.enc.Nonce() != 0 || client.nextID != 0 {
		t.Fatal("a refused message used up a counter or a message id")
	}

	const chunk = MaxPlaintextRecord - recordHeader
	for _, tc := range []struct{ size, records int }{
		{1, 1}, {chunk - 1, 1}, {chunk, 1}, {chunk + 1, 2}, {2 * chunk, 2}, {2*chunk + 1, 3}, {5*chunk + 123, 6},
	} {
		msg := make([]byte, tc.size)
		for i := range msg {
			msg[i] = byte(i*7 + tc.size)
		}
		recs, err := client.Seal(msg)
		must(t, err)
		if len(recs) != tc.records {
			t.Fatalf("%d bytes became %d records, want %d", tc.size, len(recs), tc.records)
		}
		var got []byte
		for i, rec := range recs {
			// Noise caps a message at 65535 bytes; the record size is chosen to stay under it.
			if len(rec) > 65535 || len(rec) > MaxPlaintextRecord+16 {
				t.Fatalf("record %d is %d bytes", i, len(rec))
			}
			got, err = host.Open(rec)
			must(t, err)
			if (got != nil) != (i == len(recs)-1) {
				t.Fatalf("record %d of %d: message returned %v", i+1, len(recs), got != nil)
			}
		}
		if !bytes.Equal(got, msg) {
			t.Fatalf("a %d byte message did not survive the round trip", tc.size)
		}
		if len(host.partial) != 0 {
			t.Fatal("a finished message left a partial behind")
		}
	}
}

// Seal never produces these, but a peer holding the channel's keys can. None may panic, and each
// is an error the caller closes the channel on.
func TestMalformedRecordsFromAKeyHolder(t *testing.T) {
	t.Run("too short for a header and a body", func(t *testing.T) {
		for n := range recordHeader + 1 {
			client, host := pair(t, "KK")
			ct, err := client.enc.Encrypt(nil, nil, make([]byte, n))
			must(t, err)
			mustRefuse(t, host, ct, fmt.Sprintf("an authentic record of %d plaintext bytes", n))
		}
		client, host := pair(t, "KK")
		mustRefuse(t, host, craft(t, client, 0, flagLast, nil), "a last record with no body")
	})

	t.Run("fragments of different messages interleave", func(t *testing.T) {
		client, host := pair(t, "KK")
		steps := []struct {
			id    uint32
			flags byte
			body  string
			want  string
		}{
			{1, 0, "he", ""}, {2, 0, "wor", ""}, {1, 0, "l", ""}, {2, flagLast, "ld", "world"}, {1, flagLast, "lo", "hello"},
			// An id is free again once its message is complete.
			{1, flagLast, "again", "again"},
			// Flag bits other than "last" are ignored.
			{3, 0xfe, "not ", ""}, {3, 0xff, "last", "not last"},
		}
		for i, s := range steps {
			got, err := host.Open(craft(t, client, s.id, s.flags, []byte(s.body)))
			must(t, err)
			if string(got) != s.want {
				t.Fatalf("step %d returned %q, want %q", i, got, s.want)
			}
		}
		if len(host.partial) != 0 {
			t.Fatalf("%d messages still partial", len(host.partial))
		}
	})

	t.Run("no more than MaxPartial messages in flight", func(t *testing.T) {
		client, host := pair(t, "KK")
		for id := range uint32(MaxPartial) {
			got, err := host.Open(craft(t, client, id, 0, []byte("x")))
			if err != nil || got != nil {
				t.Fatalf("partial %d: %q %v", id, got, err)
			}
		}
		// Messages already started may continue and finish, which frees a slot.
		got, err := host.Open(craft(t, client, 3, flagLast, []byte("y")))
		if err != nil || string(got) != "xy" {
			t.Fatalf("finishing a started message: %q %v", got, err)
		}
		if _, err := host.Open(craft(t, client, 100, 0, []byte("x"))); err != nil {
			t.Fatalf("a message in the freed slot: %v", err)
		}
		mustRefuse(t, host, craft(t, client, 101, 0, []byte("x")), "one message more than MaxPartial")
		// Even a complete single-record message counts against the limit.
		client, host = pair(t, "KK")
		for id := range uint32(MaxPartial) {
			_, err := host.Open(craft(t, client, id, 0, []byte("x")))
			must(t, err)
		}
		mustRefuse(t, host, craft(t, client, 999, flagLast, []byte("whole")), "a new message with MaxPartial in flight")
		if len(host.partial) != MaxPartial {
			t.Fatalf("%d partials held", len(host.partial))
		}
	})

	t.Run("a message cannot grow past MaxMessage", func(t *testing.T) {
		client, host := pair(t, "KK")
		body := make([]byte, MaxPlaintextRecord-recordHeader)
		whole := MaxMessage / len(body)
		for i := range whole {
			got, err := host.Open(craft(t, client, 9, 0, body))
			if err != nil || got != nil {
				t.Fatalf("fragment %d of %d: %v", i, whole, err)
			}
		}
		rest := MaxMessage - whole*len(body)
		// One byte over is refused, whether or not it claims to be the last fragment.
		mustRefuse(t, host, craft(t, client, 9, 0, make([]byte, rest+1)), "a fragment taking the message one byte over")
		mustRefuse(t, host, craft(t, client, 9, flagLast, make([]byte, rest+1)), "a last fragment taking the message one byte over")
		if got := len(host.partial[9]); got != whole*len(body) {
			t.Fatalf("the refused fragments were kept: %d bytes buffered", got)
		}
		// Exactly the limit is a message.
		got, err := host.Open(craft(t, client, 9, flagLast, make([]byte, rest)))
		if err != nil || len(got) != MaxMessage {
			t.Fatalf("a message of exactly MaxMessage: %d bytes, %v", len(got), err)
		}
	})

	t.Run("one oversize record does not get round MaxMessage", func(t *testing.T) {
		client, host := pair(t, "KK")
		mustRefuse(t, host, craft(t, client, 0, flagLast, make([]byte, MaxMessage+1)), "a single record larger than any message")
		if len(host.partial) != 0 {
			t.Fatal("the refused record was buffered")
		}
	})
}

// The id a host files a client under comes from the key and nothing else.
func TestClientID(t *testing.T) {
	// SHA-256 of 32 zero bytes begins 66687aad f862bd77 6c8fc18b 8e9f8e20.
	if got := ClientID(make([]byte, 32)); got != "66687aadf862bd776c8fc18b8e9f8e20" {
		t.Fatalf("client id of the zero key is %s", got)
	}
	a, b := keypair(t), keypair(t)
	ida, idb := ClientID(a.Public), ClientID(b.Public)
	if ida == idb {
		t.Fatal("two keys share a client id")
	}
	// The host insists on exactly 32 characters in the open frame.
	if len(ida) != 32 || strings.ToLower(ida) != ida {
		t.Fatalf("client id %q is not 32 lower-case hex characters", ida)
	}
	if _, err := hex.DecodeString(ida); err != nil {
		t.Fatal(err)
	}
	if ClientID(a.Public) != ida {
		t.Fatal("a client id is not stable")
	}
	if len(a.Public) != 32 || len(a.Private) != 32 || bytes.Equal(a.Private, b.Private) {
		t.Fatal("GenerateKeypair did not make two distinct X25519 keys")
	}
}

// The exact bytes both implementations must hash (web/src/outpost/connection.ts builds the same).
func TestPrologueEncoding(t *testing.T) {
	got := Prologue("IK", "h1", "c")
	want := "\x00\x09outpost/1" + "\x00\x02IK" + "\x00\x02h1" + "\x00\x01c"
	if string(got) != want {
		t.Fatalf("prologue is %q, want %q", got, want)
	}
	// Length prefixes keep field boundaries: moving a byte from one field to the next changes it.
	distinct := map[string]string{}
	for _, f := range [][3]string{
		{"IK", "ab", "c"}, {"IK", "a", "bc"}, {"IK", "abc", ""}, {"IK", "", "abc"}, {"I", "Kab", "c"},
		{"KK", "ab", "c"}, {"IK", "ab", "C"}, {"IKa", "b", "c"},
	} {
		p := string(Prologue(f[0], f[1], f[2]))
		if prev, dup := distinct[p]; dup {
			t.Fatalf("%v and %s encode the same", f, prev)
		}
		distinct[p] = fmt.Sprint(f)
	}
}
