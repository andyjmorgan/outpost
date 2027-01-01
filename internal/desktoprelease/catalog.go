// Package desktoprelease describes a desktop release in R2: desktop/<version>/ holds the
// packages, SHA256SUMS and SHA256SUMS.sig, and desktop/latest.json names the newest one
// (AGENTS.md "Desktop app"). The public site reads the catalog to offer downloads, and the
// desktop app reads it to find updates.
//
// The catalog is a convenience, not a trust anchor: whoever acts on it checks SHA256SUMS.sig
// against the built-in release keys, and the package against the signed SHA256SUMS.
package desktoprelease

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/update"
)

// Schema is the catalog's format. A reader refuses a catalog with a schema it doesn't know.
const Schema = 1

// Prefix is where desktop releases live in the bucket.
const Prefix = "desktop"

// LatestName is the catalog of the newest release, under Prefix. Each release also carries its
// own copy as <version>/CatalogName.
const (
	LatestName  = "latest.json"
	CatalogName = "catalog.json"
)

// Catalog lists one desktop release.
type Catalog struct {
	Schema   int    `json:"schema"`
	Version  string `json:"version"`
	Released string `json:"released"` // RFC 3339, UTC
	Notes    string `json:"notes"`    // the GitHub release
	// Changes is what is new for the person using the app, a line each, from the release
	// notes of the pull requests since the desktop release before (internal/releasenotes).
	// Like the rest of the catalog it is not signed: show it as plain text only.
	Changes   []string `json:"changes,omitempty"`
	Sums      string   `json:"sums"` // SHA256SUMS
	Signature string   `json:"signature"`
	Files     []File   `json:"files"`
}

// File is one package. Name is its file name in the release, which SHA256SUMS lists.
type File struct {
	OS     string `json:"os"`     // macos, windows, linux
	Arch   string `json:"arch"`   // universal, amd64, arm64
	Format string `json:"format"` // dmg, zip, installer, portable, deb, rpm, appimage
	Name   string `json:"name"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Classify says what a package is from its name, as scripts/package.sh writes it.
func Classify(name, version string) (osName, arch, format string, err error) {
	bad := func() (string, string, string, error) {
		return "", "", "", fmt.Errorf("%s: not a desktop package for %s", name, version)
	}
	var rest string
	switch {
	case strings.HasPrefix(name, "Outpost-"+version+"-"):
		rest = strings.TrimPrefix(name, "Outpost-"+version+"-")
	case strings.HasPrefix(name, "outpost-desktop-"+version+"-"):
		rest = strings.TrimPrefix(name, "outpost-desktop-"+version+"-")
	default:
		return bad()
	}
	ext := filepath.Ext(rest)
	base := strings.TrimSuffix(rest, ext)
	switch ext {
	case ".dmg", ".zip":
		format = ext[1:]
	case ".deb", ".rpm":
		format = ext[1:]
	case ".AppImage":
		format = "appimage"
	case ".exe":
		format = "portable"
		if b, ok := strings.CutSuffix(base, "-setup"); ok {
			base, format = b, "installer"
		}
	default:
		return bad()
	}
	osName, arch, ok := strings.Cut(base, "-")
	if !ok || strings.Contains(arch, "-") {
		return bad()
	}
	if arch == "x86_64" {
		arch = "amd64"
	}
	if arch == "aarch64" {
		arch = "arm64"
	}
	valid := map[string][]string{
		"macos":   {"dmg", "zip"},
		"windows": {"installer", "portable"},
		"linux":   {"deb", "rpm", "appimage"},
	}
	formats, known := valid[osName]
	if !known || !contains(formats, format) || !contains([]string{"universal", "amd64", "arm64"}, arch) {
		return bad()
	}
	if (osName == "macos") != (arch == "universal") {
		return bad()
	}
	return osName, arch, format, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Build makes the catalog for the release in dir, whose files are served from
// <baseURL>/desktop/<version>/. Every package in dir must be listed in SHA256SUMS with its
// actual digest, and every file SHA256SUMS lists must be in dir.
func Build(dir, version, baseURL, notesURL string, released time.Time) (*Catalog, error) {
	if _, ok := update.Parse(version); !ok || !strings.HasPrefix(version, "v") {
		return nil, fmt.Errorf("%q is not a release version", version)
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if !strings.HasPrefix(baseURL, "https://") {
		return nil, fmt.Errorf("the public URL %q must be https", baseURL)
	}
	sumsBytes, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return nil, err
	}
	sums, err := update.ParseSums(bytes.NewReader(sumsBytes))
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	root := baseURL + "/" + Prefix + "/" + version + "/"
	c := &Catalog{
		Schema:    Schema,
		Version:   version,
		Released:  released.UTC().Format(time.RFC3339),
		Notes:     notesURL,
		Sums:      root + "SHA256SUMS",
		Signature: root + update.SigName,
	}
	seen := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == "SHA256SUMS" || name == update.SigName || name == CatalogName || name == LatestName {
			continue
		}
		osName, arch, format, err := Classify(name, version)
		if err != nil {
			return nil, err
		}
		want, ok := sums[name]
		if !ok {
			return nil, fmt.Errorf("%s is not in SHA256SUMS", name)
		}
		got, size, err := digest(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if got != want {
			return nil, fmt.Errorf("%s: SHA-256 %s, but SHA256SUMS says %s", name, got, want)
		}
		seen[name] = true
		c.Files = append(c.Files, File{OS: osName, Arch: arch, Format: format, Name: name,
			URL: root + name, Size: size, SHA256: got})
	}
	for name := range sums {
		if !seen[name] {
			return nil, fmt.Errorf("SHA256SUMS lists %s, which is not in %s", name, dir)
		}
	}
	if len(c.Files) == 0 {
		return nil, errors.New("no packages")
	}
	order := map[string]int{"macos": 0, "windows": 1, "linux": 2}
	sort.Slice(c.Files, func(i, j int) bool {
		a, b := c.Files[i], c.Files[j]
		if a.OS != b.OS {
			return order[a.OS] < order[b.OS]
		}
		return a.Name < b.Name
	})
	return c, nil
}

func digest(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// Parse reads a catalog and checks it is one this build understands.
func Parse(data []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("desktop catalog: %w", err)
	}
	if c.Schema != Schema {
		return nil, fmt.Errorf("desktop catalog: schema %d, want %d", c.Schema, Schema)
	}
	if _, ok := update.Parse(c.Version); !ok {
		return nil, fmt.Errorf("desktop catalog: %q is not a release version", c.Version)
	}
	return &c, nil
}

// Find returns the package for this platform and format, if the release has one.
func (c *Catalog) Find(osName, arch, format string) (File, bool) {
	for _, f := range c.Files {
		if f.OS == osName && f.Format == format && (f.Arch == arch || f.Arch == "universal") {
			return f, true
		}
	}
	return File{}, false
}
