package update

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// A release's SHA256SUMS is signed with Ed25519. The signature covers the release's version and
// the exact bytes of SHA256SUMS, so a file signed for one release cannot be offered as another.
// SHA256SUMS.sig is text:
//
//	outpost-release v1
//	version v0.1.90
//	key <base64 public key>
//	signature <base64 signature>
//
// The key line only says which key signed: a signature is checked against the keys built into
// this binary, never against the key the file names.

// SigName is the signature's file name, beside SHA256SUMS in a release and on a server.
const SigName = "SHA256SUMS.sig"

const sigHeader = "outpost-release v1"

// ReleaseKey is a public key releases may be signed with.
type ReleaseKey struct {
	// Name says what the key is for: current, next or recovery (AGENTS.md "Releases").
	Name string
	Key  ed25519.PublicKey
}

// releaseKeys are the keys this build accepts. The CI secret holds current; next is the planned
// rotation and recovery is for when both are lost or leaked. All three seeds are kept offline.
var releaseKeys = []ReleaseKey{
	{"current", mustKey("nLjHpUpxtsueePZ3FUWsGU6/cDJM41LolO3bcqRmAf0=")},
	{"next", mustKey("4JTRPFez1Q/MxJ3zIqUwap/71XIzNhblBwrlMuh9X0Q=")},
	{"recovery", mustKey("twiyZyrF3L10jMjtIo+SM2iYmohT1jlA91LJvO1kDoM=")},
}

// ReleaseKeys are the keys this build accepts signatures from.
func ReleaseKeys() []ReleaseKey { return append([]ReleaseKey(nil), releaseKeys...) }

func mustKey(b64 string) ed25519.PublicKey {
	k, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(k) != ed25519.PublicKeySize {
		panic("update: bad release key " + b64)
	}
	return ed25519.PublicKey(k)
}

// Fingerprint is how a key is written for people: SHA256:<unpadded base64 of the key's SHA-256>.
func Fingerprint(k ed25519.PublicKey) string {
	s := sha256.Sum256(k)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(s[:])
}

// SignedMessage is what a release signature covers.
func SignedMessage(version string, sums []byte) []byte {
	msg := []byte(sigHeader + "\n" + version + "\n")
	return append(msg, sums...)
}

// Sign signs a release's SHA256SUMS and returns the SHA256SUMS.sig file.
func Sign(key ed25519.PrivateKey, version string, sums []byte) []byte {
	if _, ok := Parse(version); !ok {
		panic("update: signing a release with no release version: " + version)
	}
	sig := ed25519.Sign(key, SignedMessage(version, sums))
	pub := key.Public().(ed25519.PublicKey)
	return fmt.Appendf(nil, "%s\nversion %s\nkey %s\nsignature %s\n", sigHeader, version,
		base64.StdEncoding.EncodeToString(pub), base64.StdEncoding.EncodeToString(sig))
}

// ErrSignature means a release's SHA256SUMS is not signed by a key this build trusts, or not for
// the version it was offered as. Nothing it lists is downloaded.
var ErrSignature = errors.New("release signature")

// VerifySums checks that sig is a signature over sums for version by one of keys, and returns
// the key that made it.
func VerifySums(version string, sums, sig []byte, keys []ReleaseKey) (ReleaseKey, error) {
	fail := func(format string, args ...any) (ReleaseKey, error) {
		return ReleaseKey{}, fmt.Errorf("%w: "+format, append([]any{ErrSignature}, args...)...)
	}
	if len(bytes.TrimSpace(sig)) == 0 {
		return fail("%s is missing or empty", SigName)
	}
	fields := map[string]string{}
	lines := strings.Split(strings.TrimRight(string(sig), "\n"), "\n")
	if lines[0] != sigHeader {
		return fail("%s is not an outpost-release v1 signature", SigName)
	}
	for _, line := range lines[1:] {
		k, v, ok := strings.Cut(line, " ")
		if !ok || fields[k] != "" {
			return fail("%s is malformed", SigName)
		}
		fields[k] = v
	}
	if fields["version"] != version {
		return fail("SHA256SUMS is signed for %q, but was offered as %s", fields["version"], version)
	}
	pub, err := base64.StdEncoding.DecodeString(fields["key"])
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return fail("%s names no key", SigName)
	}
	raw, err := base64.StdEncoding.DecodeString(fields["signature"])
	if err != nil || len(raw) != ed25519.SignatureSize {
		return fail("%s holds no signature", SigName)
	}
	for _, k := range keys {
		if !k.Key.Equal(ed25519.PublicKey(pub)) {
			continue
		}
		if !ed25519.Verify(k.Key, SignedMessage(version, sums), raw) {
			return fail("the signature over SHA256SUMS for %s does not verify (the file was changed after signing)", version)
		}
		return k, nil
	}
	return fail("signed by a key this build does not trust (%s)", Fingerprint(pub))
}
