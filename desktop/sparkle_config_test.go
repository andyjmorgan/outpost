package main

import (
	"encoding/base64"
	"os"
	"regexp"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/update"
)

// A release-key rotation must update the Mac bundle too. Otherwise the release job signs
// updates with a key Sparkle doesn't know (Windows/Linux embed all three release keys).
func TestSparkleReleaseKey(t *testing.T) {
	plist, err := os.ReadFile("build/darwin/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`<key>SUPublicEDKey</key>\s*<string>([^<]+)</string>`).FindSubmatch(plist)
	if len(match) != 2 {
		t.Fatal("Info.plist has no Sparkle public key")
	}
	for _, key := range update.ReleaseKeys() {
		if key.Name == "current" {
			if string(match[1]) != base64.StdEncoding.EncodeToString(key.Key) {
				t.Fatal("Sparkle's public key differs from the current release key")
			}
			return
		}
	}
	t.Fatal("no current release key")
}
