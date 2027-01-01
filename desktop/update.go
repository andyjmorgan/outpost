package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/andyjmorgan/outpost/internal/desktoprelease"
	"github.com/andyjmorgan/outpost/internal/host/update"
)

// The app looks for a newer release in the desktop catalog in R2 (AGENTS.md "Desktop app")
// and offers it. Nothing is installed without the person saying so. Before anything is opened
// or run, the release's SHA256SUMS must be signed by a release key built into the app, for
// exactly the version offered, and the package must match it. The catalog itself is not
// trusted.

// catalogURL is the catalog of the newest desktop release. A test build can name another:
// -ldflags "-X main.catalogURL=https://…/desktop/latest.json".
var catalogURL = "https://pub-12769504ce7540c8a369a16dce87dfe8.r2.dev/desktop/latest.json"

const (
	firstCheck    = 2 * time.Minute
	checkInterval = 6 * time.Hour
	// maxPackage bounds a download: the AppImage, the largest, is under 100 MB.
	maxPackage = 512 << 20
)

// updatesOff reports why this copy does not look for updates, or "" when it does. A
// development build stays what it is, as the agent does.
func updatesOff(current string, getenv func(string) string) string {
	if _, ok := update.Parse(current); !ok {
		return "a development build (" + current + ") does not update"
	}
	if update.Off(getenv) {
		return "OUTPOST_UPDATE is off"
	}
	return ""
}

// nextCheck is how long until the check after this one: six hours, give or take a fifth, so
// copies started together don't all ask at once.
func nextCheck() time.Duration {
	return time.Duration(float64(checkInterval) * (0.8 + 0.4*rand.Float64()))
}

// offer is a newer release, and the package that updates this copy, if there is one.
type offer struct {
	Catalog *desktoprelease.Catalog
	File    desktoprelease.File
	// Format is how this copy updates (see installFormat); "" when only the download page
	// can help.
	Format string
}

// Version is the release offered.
func (o *offer) Version() string { return o.Catalog.Version }

const (
	// releasesPath is where the project's releases are on GitHub. The catalog is not
	// signed, so the app opens the notes it names only when they are there.
	releasesPath = "/andyjmorgan/outpost/releases/"
	// A dialog has room for a few short lines.
	maxChanges   = 6
	maxChangeLen = 140
)

// changes is what the release says is new, made safe to show: the catalog is not signed, so
// each line is cut to plain text of a bounded length.
func (o *offer) changes() []string {
	var lines []string
	for _, line := range o.Catalog.Changes {
		line = strings.Join(strings.FieldsFunc(line, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r)
		}), " ")
		if r := []rune(line); len(r) > maxChangeLen {
			line = string(r[:maxChangeLen-1]) + "\u2026"
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// whatsNew is the changes as a paragraph of a dialog, "" when the release names none.
func (o *offer) whatsNew() string {
	lines := o.changes()
	if len(lines) == 0 {
		return ""
	}
	more := 0
	if len(lines) > maxChanges {
		more, lines = len(lines)-(maxChanges-1), lines[:maxChanges-1]
	}
	text := "What's new:"
	for _, line := range lines {
		text += "\n\u2022 " + line
	}
	if more > 0 {
		text += fmt.Sprintf("\n\u2022 and %d more", more)
	}
	return text
}

// notesURL is the release's page on GitHub, "" when the catalog names anything else.
func (o *offer) notesURL() string {
	u, err := url.Parse(o.Catalog.Notes)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil ||
		!strings.HasPrefix(u.Path, releasesPath) || strings.Contains(u.Path, "..") {
		return ""
	}
	return u.String()
}

// updater checks the catalog and fetches packages.
type updater struct {
	catalog string
	current string
	goos    string // macos, windows, linux: the catalog's names
	goarch  string
	format  string
	dir     string // where packages are saved
	keys    []update.ReleaseKey
	client  *http.Client
}

// catalogOS is the catalog's name for an operating system.
func catalogOS(goos string) string {
	if goos == "darwin" {
		return "macos"
	}
	return goos
}

func (u *updater) fetch(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	resp, err := u.get(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than it can be", rawURL)
	}
	return data, nil
}

func (u *updater) get(ctx context.Context, rawURL string) (*http.Response, error) {
	if !strings.HasPrefix(rawURL, "https://") {
		return nil, fmt.Errorf("refusing %q: updates come over https only", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "outpost-desktop/"+u.current)
	if rawURL == u.catalog {
		// A manual check must revalidate the mutable latest catalog at caches, too.
		req.Header.Set("Cache-Control", "no-cache")
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	return resp, nil
}

// check reads the catalog. It returns nil when there is nothing newer.
func (u *updater) check(ctx context.Context) (*offer, error) {
	data, err := u.fetch(ctx, u.catalog, 1<<20)
	if err != nil {
		return nil, err
	}
	c, err := desktoprelease.Parse(data)
	if err != nil {
		return nil, err
	}
	if !update.Newer(u.current, c.Version) {
		return nil, nil
	}
	o := &offer{Catalog: c}
	if u.format != "" {
		if f, ok := c.Find(u.goos, u.goarch, u.format); ok {
			o.File, o.Format = f, u.format
		}
	}
	return o, nil
}

// download fetches the offered package into u.dir and returns its path. It checks the
// release's signature first, then the package against the signed SHA256SUMS.
func (u *updater) download(ctx context.Context, o *offer) (string, error) {
	if o.Format == "" {
		return "", errors.New("this release has no package for this copy of Outpost")
	}
	c, f := o.Catalog, o.File
	// The name is the one SHA256SUMS lists and the one saved on disk, so it must be a plain
	// file name for this release and this platform.
	if osName, arch, format, err := desktoprelease.Classify(f.Name, c.Version); err != nil ||
		filepath.Base(f.Name) != f.Name || osName != u.goos || format != o.Format || (arch != u.goarch && arch != "universal") {
		return "", fmt.Errorf("the catalog offers %q, which is not a %s package for this computer", f.Name, c.Version)
	}
	sums, err := u.fetch(ctx, c.Sums, 64<<10)
	if err != nil {
		return "", fmt.Errorf("SHA256SUMS: %w", err)
	}
	sig, err := u.fetch(ctx, c.Signature, 64<<10)
	if err != nil {
		return "", fmt.Errorf("%s: %w", update.SigName, err)
	}
	if _, err := update.VerifySums(c.Version, sums, sig, u.keys); err != nil {
		return "", err
	}
	listed, err := update.ParseSums(bytes.NewReader(sums))
	if err != nil {
		return "", err
	}
	want, ok := listed[f.Name]
	if !ok {
		return "", fmt.Errorf("the signed SHA256SUMS does not list %s", f.Name)
	}
	if err := os.MkdirAll(u.dir, 0o700); err != nil {
		return "", err
	}
	resp, err := u.get(ctx, f.URL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	tmp, err := os.CreateTemp(u.dir, ".outpost-update-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, maxPackage+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if n > maxPackage {
		return "", fmt.Errorf("%s is larger than it can be", f.Name)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return "", fmt.Errorf("%s has SHA-256 %s, but the signed SHA256SUMS says %s", f.Name, got, want)
	}
	mode := os.FileMode(0o644)
	if o.Format == "appimage" || o.Format == "installer" || o.Format == "portable" {
		mode = 0o755
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return "", err
	}
	path := filepath.Join(u.dir, f.Name)
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

// downloadDir is where packages are saved: the Downloads folder (on Linux the one
// user-dirs.dirs names, which may be localized), where a person can find them again and where
// Ubuntu's App Center, a snap, may read a .deb. Else the user's cache.
func downloadDir() string {
	if d := application.Path(application.PathDownload); d != "" && filepath.IsAbs(d) {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return d
		}
	}
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "Outpost", "updates")
	}
	return os.TempDir()
}
