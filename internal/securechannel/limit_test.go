package securechannel

import (
	"bytes"
	"testing"
)

// limitPair is two ends of a finished KK handshake.
func limitPair(t *testing.T) (initiator, responder *Session) {
	t.Helper()
	a, err := GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	b, err := GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	prologue := Prologue("KK", "host-1", ClientID(a.Public))
	hi, err := NewHandshake(HandshakeConfig{Pattern: "KK", Initiator: true, Static: a, PeerStatic: b.Public, Prologue: prologue})
	if err != nil {
		t.Fatal(err)
	}
	hr, err := NewHandshake(HandshakeConfig{Pattern: "KK", Static: b, PeerStatic: a.Public, Prologue: prologue})
	if err != nil {
		t.Fatal(err)
	}
	m1, _, _, err := hi.WriteMessage(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := hr.ReadMessage(nil, m1); err != nil {
		t.Fatal(err)
	}
	m2, r1, r2, err := hr.WriteMessage(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, i1, i2, err := hi.ReadMessage(nil, m2)
	if err != nil || i1 == nil || r1 == nil {
		t.Fatalf("handshake: %v", err)
	}
	return NewSession(true, i1, i2), NewSession(false, r1, r2)
}

// An endpoint that lowered what it will receive refuses a larger message as soon as it passes
// the limit, and a further message in flight past its count, and takes everything within them.
func TestLimitReceiveBoundsWhatAPeerCanHaveHeld(t *testing.T) {
	from, to := limitPair(t)
	to.LimitReceive(100_000, 2)
	open := func(s *Session, records [][]byte) (msg []byte, err error) {
		for _, r := range records {
			if msg, err = s.Open(r); err != nil {
				return nil, err
			}
		}
		return msg, nil
	}
	within := bytes.Repeat([]byte{7}, 100_000)
	records, err := from.Seal(within)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := open(to, records); err != nil || !bytes.Equal(got, within) {
		t.Fatalf("a message at the limit: %d bytes, %v", len(got), err)
	}
	records, _ = from.Seal(bytes.Repeat([]byte{7}, 100_001))
	if _, err := open(to, records); err == nil {
		t.Fatal("a message past the limit was taken")
	}

	// In flight: two messages left unfinished, and the first record of a third.
	from, to = limitPair(t)
	to.LimitReceive(0, 2)
	to.partial[100], to.partial[101] = []byte{1}, []byte{1}
	records, _ = from.Seal(bytes.Repeat([]byte{1}, 2*MaxPlaintextRecord))
	if len(records) < 2 {
		t.Fatalf("a message of two records' worth made %d", len(records))
	}
	if _, err := to.Open(records[0]); err == nil {
		t.Fatal("a third message in flight was taken past a limit of two")
	}

	// Nothing raises past the defaults, and zero lifts an earlier limit back to them.
	_, def := limitPair(t)
	def.LimitReceive(MaxMessage*2, MaxPartial*2)
	if def.maxMessage != MaxMessage || def.maxPartial != MaxPartial {
		t.Fatalf("limits were raised to %d, %d", def.maxMessage, def.maxPartial)
	}
	def.LimitReceive(1000, 1)
	def.LimitReceive(0, 0)
	if def.maxMessage != MaxMessage || def.maxPartial != MaxPartial {
		t.Fatalf("limits after lifting: %d, %d", def.maxMessage, def.maxPartial)
	}
}
