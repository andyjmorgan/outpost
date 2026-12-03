package securechannel

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
)

// ProveLabel names the host.prove construction. A new construction gets a new label.
const ProveLabel = "outpost-host-prove/1"

// ErrProof: a host.prove answer that does not check out.
var ErrProof = errors.New("the machine's key proof does not check out")

// ProveMAC is the host's side of host.prove: it shows the control plane that this machine holds
// the private half of hostStatic, bound to one nonce, device id and owner. The key is
// HKDF-SHA256(DH(host static, ephemeral), salt nonce, info ProveLabel); the MAC covers the label,
// nonce, device id, owner, host public key and ephemeral key, each length-prefixed.
func ProveMAC(hostPriv, hostPub, ephemeral, nonce []byte, deviceID, owner string) ([]byte, error) {
	key, err := proveKey(hostPriv, ephemeral, nonce)
	if err != nil {
		return nil, err
	}
	return proveSum(key, hostPub, ephemeral, nonce, deviceID, owner), nil
}

// VerifyProof is the control plane's side: ephPriv is its ephemeral key for this proof.
func VerifyProof(ephPriv, ephPub, hostPub, nonce, mac []byte, deviceID, owner string) error {
	if len(nonce) < 16 || len(mac) != sha256.Size {
		return ErrProof
	}
	key, err := proveKey(ephPriv, hostPub, nonce)
	if err != nil {
		return ErrProof
	}
	if !hmac.Equal(proveSum(key, hostPub, ephPub, nonce, deviceID, owner), mac) {
		return ErrProof
	}
	return nil
}

// proveKey derives the MAC key from DH(priv, pub). An all-zero shared secret (a low-order
// point) is refused: it would let anyone compute the MAC without the private key.
func proveKey(priv, pub, nonce []byte) ([]byte, error) {
	sk, err := ecdh.X25519().NewPrivateKey(priv)
	if err != nil {
		return nil, ErrProof
	}
	pk, err := ecdh.X25519().NewPublicKey(pub)
	if err != nil {
		return nil, ErrProof
	}
	shared, err := sk.ECDH(pk)
	if err != nil || subtle.ConstantTimeCompare(shared, make([]byte, len(shared))) == 1 {
		return nil, ErrProof
	}
	return hkdf.Key(sha256.New, shared, nonce, ProveLabel, sha256.Size)
}

func proveSum(key, hostPub, ephemeral, nonce []byte, deviceID, owner string) []byte {
	m := hmac.New(sha256.New, key)
	for _, f := range [][]byte{[]byte(ProveLabel), nonce, []byte(deviceID), []byte(owner), hostPub, ephemeral} {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(f)))
		m.Write(n[:])
		m.Write(f)
	}
	return m.Sum(nil)
}
