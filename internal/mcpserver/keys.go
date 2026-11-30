package mcpserver

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"

	"github.com/flynn/noise"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Keys derives each grant's Noise key from the service's one secret, so the service stores
// nothing per grant: the same sign-in session always yields the same key, and the machines
// hold only its public half.
type Keys struct{ secret []byte }

// NewKeys wraps the service secret (at least 32 bytes).
func NewKeys(secret []byte) (*Keys, error) {
	if len(secret) < 32 {
		return nil, errors.New("the MCP secret must be at least 32 bytes")
	}
	return &Keys{secret: secret}, nil
}

// For returns the key for one grant: an account (sub), the OAuth client it signed in through
// (azp), and its sign-in session (grant). Two clients sharing one identity-provider session get
// different keys, so approving one does not approve the other.
func (k *Keys) For(sub, client, grant string) (noise.DHKey, error) {
	priv, err := hkdf.Key(sha256.New, k.secret, []byte("outpost-mcp/1"), sub+"\x00"+client+"\x00"+grant, 32)
	if err != nil {
		return noise.DHKey{}, err
	}
	key, err := ecdh.X25519().NewPrivateKey(priv)
	if err != nil {
		return noise.DHKey{}, err
	}
	return noise.DHKey{Private: priv, Public: key.PublicKey().Bytes()}, nil
}

// ClientID is the id a machine knows the key by.
func ClientID(key noise.DHKey) string { return sc.ClientID(key.Public) }
