package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"
)

func TestSeedKeyRefusesWhatTheAgentWouldNot(t *testing.T) {
	for secret, why := range map[string]string{
		"":             "not set",
		"  \n":         "not set",
		"bm90IGEga2V5": "32-byte",
		// A well-formed seed for a key the agent does not have built in.
		base64.StdEncoding.EncodeToString(make([]byte, ed25519.SeedSize)): "not a key the agent trusts",
	} {
		if _, _, err := seedKey(secret); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %v, want an error saying %q", secret, err, why)
		}
	}
}
