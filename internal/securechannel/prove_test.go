package securechannel

import (
	"bytes"
	"errors"
	"testing"
)

func TestProofChecksKeyNonceDeviceAndOwner(t *testing.T) {
	host, _ := GenerateKeypair()
	eph, _ := GenerateKeypair()
	nonce := bytes.Repeat([]byte{7}, 32)
	mac, err := ProveMAC(host.Private, host.Public, eph.Public, nonce, "box1", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyProof(eph.Private, eph.Public, host.Public, nonce, mac, "box1", "alice"); err != nil {
		t.Fatalf("a good proof: %v", err)
	}
	other, _ := GenerateKeypair()
	cases := map[string]error{
		"wrong device": VerifyProof(eph.Private, eph.Public, host.Public, nonce, mac, "box2", "alice"),
		"wrong owner":  VerifyProof(eph.Private, eph.Public, host.Public, nonce, mac, "box1", "bob"),
		"wrong nonce":  VerifyProof(eph.Private, eph.Public, host.Public, bytes.Repeat([]byte{8}, 32), mac, "box1", "alice"),
		"another key":  VerifyProof(eph.Private, eph.Public, other.Public, nonce, mac, "box1", "alice"),
		"short mac":    VerifyProof(eph.Private, eph.Public, host.Public, nonce, mac[:8], "box1", "alice"),
	}
	for name, err := range cases {
		if !errors.Is(err, ErrProof) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A key the machine does not hold cannot be proven: a MAC made with another private key
	// for the claimed public key fails.
	forged, _ := ProveMAC(other.Private, host.Public, eph.Public, nonce, "box1", "alice")
	if VerifyProof(eph.Private, eph.Public, host.Public, nonce, forged, "box1", "alice") == nil {
		t.Fatal("a proof made without the host's private key was accepted")
	}
}

func TestProofRefusesAZeroSharedSecret(t *testing.T) {
	eph, _ := GenerateKeypair()
	nonce := bytes.Repeat([]byte{1}, 32)
	// Low-order points give an all-zero DH result whatever the private key.
	for _, low := range [][]byte{make([]byte, 32), append([]byte{1}, make([]byte, 31)...)} {
		if _, err := ProveMAC(eph.Private, low, low, nonce, "box1", "alice"); !errors.Is(err, ErrProof) {
			t.Fatalf("host side with a low-order ephemeral: %v", err)
		}
		if err := VerifyProof(eph.Private, eph.Public, low, nonce, make([]byte, 32), "box1", "alice"); !errors.Is(err, ErrProof) {
			t.Fatalf("server side with a low-order host key: %v", err)
		}
	}
}
