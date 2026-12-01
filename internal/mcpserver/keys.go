package mcpserver

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"

	"github.com/flynn/noise"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Keys derives each account's Noise key from the service's one secret, so the service stores
// nothing per account: the same account always yields the same key, and the machines hold only
// its public half.
type Keys struct{ secret []byte }

// NewKeys wraps the service secret (at least 32 bytes).
func NewKeys(secret []byte) (*Keys, error) {
	if len(secret) < 32 {
		return nil, errors.New("the MCP secret must be at least 32 bytes")
	}
	return &Keys{secret: secret}, nil
}

// keyInfo is the HKDF label. It changed from outpost-mcp/1 (one key per account, OAuth client and
// sign-in session) when the key became one per account.
const keyInfo = "outpost-mcp/2"

// For returns the account's (sub's) one MCP key. Every MCP client that signs in as the account,
// whichever OAuth client or sign-in session it uses, acts with this key.
func (k *Keys) For(sub string) (noise.DHKey, error) {
	if sub == "" {
		return noise.DHKey{}, errors.New("no account")
	}
	priv, err := hkdf.Key(sha256.New, k.secret, []byte(keyInfo), sub, 32)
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
