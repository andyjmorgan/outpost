package securechannel

import (
	"bytes"
	"testing"
)

// The bytes are the contract (docs/contract.md section 14): channel as four bytes, most
// significant first, then the kind, then the payload.
func TestAFrameIsChannelKindPayload(t *testing.T) {
	want := []byte{0x80, 0x00, 0x01, 0x02, KindTransport, 'h', 'i'}
	if got := Frame(DialBit|0x102, KindTransport, []byte("hi")); !bytes.Equal(got, want) {
		t.Fatalf("Frame: % x, want % x", got, want)
	}
	if got := OnChannel(DialBit|0x102, []byte{KindTransport, 'h', 'i'}); !bytes.Equal(got, want) {
		t.Fatalf("OnChannel: % x, want % x", got, want)
	}
	ch, kind, payload, ok := SplitFrame(want)
	if !ok || ch != DialBit|0x102 || kind != KindTransport || string(payload) != "hi" {
		t.Fatalf("SplitFrame: %d %d %q %v", ch, kind, payload, ok)
	}
	ch, rest, ok := OffChannel(want)
	if !ok || ch != DialBit|0x102 || !bytes.Equal(rest, want[4:]) {
		t.Fatalf("OffChannel: %d % x %v", ch, rest, ok)
	}
}

func TestAFrameMayHaveNoPayload(t *testing.T) {
	for _, payload := range [][]byte{nil, {}} {
		b := Frame(7, KindClose, payload)
		if !bytes.Equal(b, []byte{0, 0, 0, 7, KindClose}) {
			t.Fatalf("Frame: % x", b)
		}
		ch, kind, got, ok := SplitFrame(b)
		if !ok || ch != 7 || kind != KindClose || len(got) != 0 {
			t.Fatalf("SplitFrame: %d %d %q %v", ch, kind, got, ok)
		}
		if ch, rest, ok := OffChannel(b); !ok || ch != 7 || !bytes.Equal(rest, []byte{KindClose}) {
			t.Fatalf("OffChannel: %d % x %v", ch, rest, ok)
		}
	}
}

func TestAFrameTooShortForAKindIsNotSplit(t *testing.T) {
	for n := range 5 {
		b := []byte{0, 0, 0, 1}[:min(n, 4)]
		if _, _, _, ok := SplitFrame(b); ok {
			t.Fatalf("SplitFrame took %d bytes for a frame", len(b))
		}
		if _, _, ok := OffChannel(b); ok {
			t.Fatalf("OffChannel took %d bytes for a frame", len(b))
		}
	}
}

// A frame is built in one allocation, and its caller's bytes are not written to.
func TestAFrameIsACopyMadeInOneAllocation(t *testing.T) {
	payload := bytes.Repeat([]byte{'x'}, 1024)
	rest := append([]byte{KindTransport}, payload...)
	if n := testing.AllocsPerRun(100, func() { _ = Frame(1, KindTransport, payload) }); n != 1 {
		t.Fatalf("Frame allocates %v times", n)
	}
	if n := testing.AllocsPerRun(100, func() { _ = OnChannel(1, rest) }); n != 1 {
		t.Fatalf("OnChannel allocates %v times", n)
	}
	b := Frame(1, KindTransport, payload)
	b[5] = 'y'
	if payload[0] != 'x' {
		t.Fatal("Frame shares the payload's bytes")
	}
	// What SplitFrame gives is the frame's own bytes.
	if _, _, got, _ := SplitFrame(b); got[0] != 'y' {
		t.Fatal("SplitFrame copied the payload")
	}
}
