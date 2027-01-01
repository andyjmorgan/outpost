// Command desktopcatalog writes the catalog of a desktop release, the JSON the public site and
// the desktop app read from R2 (AGENTS.md "Desktop app"). CI runs it; it is not shipped.
//
//	desktopcatalog -dir packages -version v0.1.408 -base https://releases.example \
//	  -notes https://github.com/andyjmorgan/outpost/releases/tag/desktop-v0.1.408 \
//	  -released 2026-12-07T02:00:00Z -changes changes.json -out catalog.json
//
// dir holds the packages and SHA256SUMS. Every package must be listed in SHA256SUMS with its
// actual digest. -changes is what is new, a JSON array of lines as releasenotes collect writes
// it. -appcast also writes Sparkle's feed, signing the macOS disk image directly
// with the Ed25519 seed in OUTPOST_RELEASE_SIGNING_KEY. The feed stays outside dir.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/desktoprelease"
	"github.com/andyjmorgan/outpost/internal/host/update"
)

func main() {
	dir := flag.String("dir", "", "the packages and SHA256SUMS")
	version := flag.String("version", "", "the release's version, v0.1.N")
	base := flag.String("base", "", "the bucket's public URL")
	notes := flag.String("notes", "", "the release's page on GitHub")
	released := flag.String("released", "", "when the release was published, RFC 3339 (default now)")
	changes := flag.String("changes", "", "what is new: a JSON array of lines")
	out := flag.String("out", "", "where to write the catalog")
	appcast := flag.String("appcast", "", "also write a Sparkle appcast, signed with OUTPOST_RELEASE_SIGNING_KEY")
	flag.Parse()
	if err := run(*dir, *version, *base, *notes, *released, *changes, *out, *appcast); err != nil {
		fmt.Fprintln(os.Stderr, "desktopcatalog:", err)
		os.Exit(1)
	}
}

func run(dir, version, base, notes, released, changes, out, appcast string) error {
	if dir == "" || out == "" {
		return fmt.Errorf("-dir and -out are required")
	}
	when := time.Now()
	if released != "" {
		t, err := time.Parse(time.RFC3339, released)
		if err != nil {
			return fmt.Errorf("-released: %w", err)
		}
		when = t
	}
	c, err := desktoprelease.Build(dir, version, base, notes, when)
	if err != nil {
		return err
	}
	if changes != "" {
		data, err := os.ReadFile(changes)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &c.Changes); err != nil {
			return fmt.Errorf("-changes %s: %w", changes, err)
		}
	}
	if appcast != "" {
		key, err := sparkleKey(os.Getenv("OUTPOST_RELEASE_SIGNING_KEY"))
		if err != nil {
			return err
		}
		feed, err := desktoprelease.Appcast(dir, c, key)
		if err != nil {
			return err
		}
		if err := os.WriteFile(appcast, feed, 0o644); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, append(data, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %d packages for %s\n", out, len(c.Files), version)
	return nil
}

// Sparkle embeds the current release key in Info.plist. Refuse a different key instead of
// publishing a feed whose updates the installed app cannot verify.
func sparkleKey(secret string) (ed25519.PrivateKey, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(secret))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("OUTPOST_RELEASE_SIGNING_KEY must be the base64 of a 32-byte Ed25519 seed")
	}
	key := ed25519.NewKeyFromSeed(seed)
	for _, trusted := range update.ReleaseKeys() {
		if trusted.Name == "current" && trusted.Key.Equal(key.Public()) {
			return key, nil
		}
	}
	return nil, fmt.Errorf("OUTPOST_RELEASE_SIGNING_KEY is not the current release key")
}
