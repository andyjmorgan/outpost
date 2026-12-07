// Command desktopcatalog writes the catalog of a desktop release, the JSON the public site and
// the desktop app read from R2 (docs/desktop.md#releases). CI runs it; it is not shipped.
//
//	desktopcatalog -dir packages -version v0.1.408 -base https://releases.example \
//	  -notes https://github.com/andyjmorgan/outpost/releases/tag/desktop-v0.1.408 \
//	  -released 2026-12-07T02:00:00Z -out catalog.json
//
// dir holds the packages and SHA256SUMS. Every package must be listed in SHA256SUMS with its
// actual digest.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/andyjmorgan/outpost/internal/desktoprelease"
)

func main() {
	dir := flag.String("dir", "", "the packages and SHA256SUMS")
	version := flag.String("version", "", "the release's version, v0.1.N")
	base := flag.String("base", "", "the bucket's public URL")
	notes := flag.String("notes", "", "the release's page on GitHub")
	released := flag.String("released", "", "when the release was published, RFC 3339 (default now)")
	out := flag.String("out", "", "where to write the catalog")
	flag.Parse()
	if err := run(*dir, *version, *base, *notes, *released, *out); err != nil {
		fmt.Fprintln(os.Stderr, "desktopcatalog:", err)
		os.Exit(1)
	}
}

func run(dir, version, base, notes, released, out string) error {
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
