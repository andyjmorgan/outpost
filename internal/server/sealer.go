package server

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// A Sealer encrypts secrets the server keeps in PostgreSQL (GitHub tokens) so that a dump, a
// backup or the database host's disk does not give them away. It does not protect them from
// whoever runs the server: the key sits beside it.
//
// A sealed value is "v1:" and the base64 of nonce‖AES-256-GCM ciphertext. The associated data
// names the table, column and owner, so a value copied to another row or column does not open.
// The prefix leaves room for a second key: a v2 would be added beside v1, not in place of it.
//
// A sealed value can't be compared in SQL, so a column looked up by value also keeps Lookup's
// keyed hash of it, from a second key derived from the same one.
type Sealer struct {
	aead   cipher.AEAD
	lookup []byte
}

const sealedPrefix = "v1:"

// ErrNoSealer is returned for a sealed value read by a store that has no key.
var ErrNoSealer = errors.New("a sealed value needs OUTPOST_DATA_KEY")

// NewSealer takes the key as standard base64 of 32 random bytes (`openssl rand -base64 32`).
func NewSealer(key string) (*Sealer, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(key))
	if err != nil {
		return nil, fmt.Errorf("data key: not base64: %w", err)
	}
	if len(raw) != 32 {
		return nil, fmt.Errorf("data key: %d bytes, want 32", len(raw))
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	lookup, err := hkdf.Key(sha256.New, raw, nil, "outpost lookup v1", 32)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead, lookup: lookup}, nil
}

// Lookup is a keyed hash (HMAC-SHA256) of plain for the place named by context, for finding a
// row by a sealed column. Without a key it is nil, which matches nothing.
func (s *Sealer) Lookup(plain, context string) []byte {
	if s == nil {
		return nil
	}
	m := hmac.New(sha256.New, s.lookup)
	m.Write([]byte(context))
	m.Write([]byte{0})
	m.Write([]byte(plain))
	return m.Sum(nil)
}

// sealed reports whether v is in the sealed form.
func sealed(v string) bool { return strings.HasPrefix(v, sealedPrefix) }

// Seal encrypts plain for the place named by context. The empty string stays empty, so an unset
// column still reads as unset.
func (s *Sealer) Seal(plain, context string) (string, error) {
	if plain == "" {
		return "", nil
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := s.aead.Seal(nonce, nonce, []byte(plain), []byte(context))
	return sealedPrefix + base64.StdEncoding.EncodeToString(out), nil
}

// Open decrypts v sealed for context. A value not in the sealed form is returned as it is: rows
// written before sealing read until they are sealed.
func (s *Sealer) Open(v, context string) (string, error) {
	if !sealed(v) {
		return v, nil
	}
	if s == nil {
		return "", ErrNoSealer
	}
	raw, err := base64.StdEncoding.DecodeString(v[len(sealedPrefix):])
	if err != nil || len(raw) < s.aead.NonceSize() {
		return "", errors.New("sealed value: malformed")
	}
	n := s.aead.NonceSize()
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], []byte(context))
	if err != nil {
		return "", errors.New("sealed value: does not open with this key")
	}
	return string(plain), nil
}

// seal is Seal for a store that may have no key (tests and the agent-release command, which never
// write secrets): without one the value is stored as it is.
func (s *Sealer) seal(plain, context string) (string, error) {
	if s == nil {
		return plain, nil
	}
	return s.Seal(plain, context)
}
