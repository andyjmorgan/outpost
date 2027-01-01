package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/desktoprelease"
	"github.com/andyjmorgan/outpost/internal/host/update"
)

// fakeRelease serves a desktop release the way R2 does: the catalog, SHA256SUMS, its
// signature and the packages.
type fakeRelease struct {
	srv         *httptest.Server
	files       map[string][]byte
	key         ed25519.PrivateKey
	pub         ed25519.PublicKey
	revalidated atomic.Int32
}

func newFakeRelease(t *testing.T, version string) *fakeRelease {
	t.Helper()
	pub, key, _ := ed25519.GenerateKey(nil)
	r := &fakeRelease{files: map[string][]byte{}, key: key, pub: pub}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/desktop/latest.json" && req.Header.Get("Cache-Control") == "no-cache" {
			r.revalidated.Add(1)
		}
		body, ok := r.files[strings.TrimPrefix(req.URL.Path, "/")]
		if !ok {
			http.NotFound(w, req)
			return
		}
		w.Write(body)
	}))
	t.Cleanup(r.srv.Close)
	pkgs := map[string]string{
		"Outpost-" + version + "-macos-universal.dmg":       "dmg",
		"Outpost-" + version + "-linux-x86_64.AppImage":     "appimage",
		"outpost-desktop-" + version + "-linux-amd64.deb":   "deb",
		"Outpost-" + version + "-windows-amd64-setup.exe":   "setup",
		"outpost-desktop-" + version + "-windows-arm64.exe": "portable",
	}
	var sums strings.Builder
	c := desktoprelease.Catalog{Schema: 1, Version: version, Released: "2026-12-07T00:00:00Z",
		Sums: r.srv.URL + "/desktop/" + version + "/SHA256SUMS", Signature: r.srv.URL + "/desktop/" + version + "/SHA256SUMS.sig"}
	for name, body := range pkgs {
		d := sha256.Sum256([]byte(body))
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(d[:]), name)
		r.files["desktop/"+version+"/"+name] = []byte(body)
		o, a, f, err := desktoprelease.Classify(name, version)
		if err != nil {
			t.Fatal(err)
		}
		c.Files = append(c.Files, desktoprelease.File{OS: o, Arch: a, Format: f, Name: name,
			URL: r.srv.URL + "/desktop/" + version + "/" + name, Size: int64(len(body)), SHA256: hex.EncodeToString(d[:])})
	}
	r.files["desktop/"+version+"/SHA256SUMS"] = []byte(sums.String())
	r.files["desktop/"+version+"/SHA256SUMS.sig"] = update.Sign(key, version, []byte(sums.String()))
	r.setCatalog(t, c)
	return r
}

func (r *fakeRelease) setCatalog(t *testing.T, c desktoprelease.Catalog) {
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	r.files["desktop/latest.json"] = data
}

func (r *fakeRelease) catalog(t *testing.T) desktoprelease.Catalog {
	var c desktoprelease.Catalog
	if err := json.Unmarshal(r.files["desktop/latest.json"], &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func (r *fakeRelease) updater(t *testing.T, current, goos, goarch, format string) *updater {
	return &updater{
		catalog: r.srv.URL + "/desktop/latest.json", current: current, goos: goos, goarch: goarch,
		format: format, dir: t.TempDir(), keys: []update.ReleaseKey{{Name: "test", Key: r.pub}},
		client: r.srv.Client(),
	}
}

func TestUpdateCheck(t *testing.T) {
	r := newFakeRelease(t, "v0.1.500")
	o, err := r.updater(t, "v0.1.499", "linux", "amd64", "appimage").check(t.Context())
	if err != nil || o == nil || o.Format != "appimage" || !strings.HasSuffix(o.File.Name, ".AppImage") {
		t.Fatalf("check: %+v, %v", o, err)
	}
	if o, err := r.updater(t, "v0.1.500", "linux", "amd64", "appimage").check(t.Context()); o != nil || err != nil {
		t.Errorf("same version: %+v, %v", o, err)
	}
	if o, err := r.updater(t, "v0.1.501", "linux", "amd64", "appimage").check(t.Context()); o != nil || err != nil {
		t.Errorf("older release offered: %+v, %v", o, err)
	}
	// No arm64 AppImage: offered, but only the download page can help.
	o, err = r.updater(t, "v0.1.499", "linux", "arm64", "appimage").check(t.Context())
	if err != nil || o == nil || o.Format != "" {
		t.Errorf("arm64 AppImage: %+v, %v", o, err)
	}
	o, err = r.updater(t, "v0.1.499", "macos", "arm64", "dmg").check(t.Context())
	if err != nil || o == nil || o.Format != "dmg" {
		t.Errorf("macOS: %+v, %v", o, err)
	}
}

func TestUpdateDownload(t *testing.T) {
	r := newFakeRelease(t, "v0.1.500")
	u := r.updater(t, "v0.1.499", "windows", "amd64", "installer")
	o, err := u.check(t.Context())
	if err != nil || o == nil {
		t.Fatal(o, err)
	}
	path, err := u.download(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "setup" || filepath.Base(path) != "Outpost-v0.1.500-windows-amd64-setup.exe" {
		t.Errorf("downloaded %s: %q", path, got)
	}
	if left, _ := filepath.Glob(filepath.Join(u.dir, ".outpost-update-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestUpdateCheckRefreshesAnExistingOffer(t *testing.T) {
	r := newFakeRelease(t, "v0.1.500")
	u := r.updater(t, "v0.1.499", "windows", "amd64", "installer")
	old, err := u.check(t.Context())
	if err != nil || old.Version() != "v0.1.500" {
		t.Fatal(old, err)
	}
	// Another release appears while the old update is offered. A new check must get the
	// current catalog and its signed package, skipping the earlier offer altogether.
	newest := newFakeRelease(t, "v0.1.502")
	r.files["desktop/latest.json"] = newest.files["desktop/latest.json"]
	u.keys = append(u.keys, update.ReleaseKey{Name: "newest", Key: newest.pub})
	o, err := u.check(t.Context())
	if err != nil || o.Version() != "v0.1.502" || r.revalidated.Load() != 2 {
		t.Fatalf("refreshed offer: %+v, %v; revalidations %d", o, err, r.revalidated.Load())
	}
	path, err := u.download(t.Context(), o)
	if err != nil || filepath.Base(path) != "Outpost-v0.1.502-windows-amd64-setup.exe" {
		t.Fatalf("downloaded %q: %v", path, err)
	}
	if _, err := os.Stat(filepath.Join(u.dir, old.File.Name)); !os.IsNotExist(err) {
		t.Fatal("downloaded the stale offer")
	}
	// A withdrawn release clears the offer; a failed check must not fall back to it.
	c := r.catalog(t)
	c.Version = u.current
	r.setCatalog(t, c)
	if o, err := u.check(t.Context()); err != nil || o != nil {
		t.Fatalf("withdrawn offer: %+v, %v", o, err)
	}
	delete(r.files, "desktop/latest.json")
	if o, err := u.check(t.Context()); err == nil || o != nil {
		t.Fatalf("unreachable catalog: %+v, %v", o, err)
	}
}

func TestUpdateRefuses(t *testing.T) {
	const v = "v0.1.500"
	dir := "desktop/" + v + "/"
	setup := "Outpost-v0.1.500-windows-amd64-setup.exe"
	for name, spoil := range map[string]func(t *testing.T, r *fakeRelease){
		"a package that differs from SHA256SUMS": func(t *testing.T, r *fakeRelease) {
			r.files[dir+setup] = []byte("evil")
		},
		"SHA256SUMS changed after signing": func(t *testing.T, r *fakeRelease) {
			d := sha256.Sum256([]byte("evil"))
			r.files[dir+setup] = []byte("evil")
			r.files[dir+"SHA256SUMS"] = []byte(hex.EncodeToString(d[:]) + "  " + setup + "\n")
		},
		"a signature by another key": func(t *testing.T, r *fakeRelease) {
			_, other, _ := ed25519.GenerateKey(nil)
			r.files[dir+"SHA256SUMS.sig"] = update.Sign(other, v, r.files[dir+"SHA256SUMS"])
		},
		"a signature for another version": func(t *testing.T, r *fakeRelease) {
			r.files[dir+"SHA256SUMS.sig"] = update.Sign(r.key, "v0.1.400", r.files[dir+"SHA256SUMS"])
		},
		"no signature": func(t *testing.T, r *fakeRelease) { delete(r.files, dir+"SHA256SUMS.sig") },
		"a package name with a path": func(t *testing.T, r *fakeRelease) {
			c := r.catalog(t)
			for i := range c.Files {
				if c.Files[i].Name == setup {
					c.Files[i].Name = "../" + setup
				}
			}
			r.setCatalog(t, c)
		},
		"another platform's package": func(t *testing.T, r *fakeRelease) {
			c := r.catalog(t)
			for i := range c.Files {
				if c.Files[i].Name == setup {
					c.Files[i].Name = "Outpost-v0.1.500-windows-arm64-setup.exe"
				}
			}
			r.setCatalog(t, c)
		},
		"plain http": func(t *testing.T, r *fakeRelease) {
			c := r.catalog(t)
			for i := range c.Files {
				c.Files[i].URL = strings.Replace(c.Files[i].URL, "https://", "http://", 1)
			}
			r.setCatalog(t, c)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFakeRelease(t, v)
			spoil(t, r)
			u := r.updater(t, "v0.1.499", "windows", "amd64", "installer")
			o, err := u.check(t.Context())
			if err != nil || o == nil {
				t.Fatal(o, err)
			}
			if path, err := u.download(t.Context(), o); err == nil {
				t.Fatalf("installed %s", path)
			}
			if left, _ := os.ReadDir(u.dir); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

func TestUpdatesOff(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if updatesOff("v0.1.5", env(nil)) != "" {
		t.Error("a release build doesn't update")
	}
	if updatesOff("dev", env(nil)) == "" || updatesOff("abc1234", env(nil)) == "" {
		t.Error("a development build updates")
	}
	if updatesOff("v0.1.5", env(map[string]string{"OUTPOST_UPDATE": "off"})) == "" {
		t.Error("OUTPOST_UPDATE=off is ignored")
	}
	for range 100 {
		if d := nextCheck(); d < 4*time.Hour || d > 8*time.Hour {
			t.Fatalf("nextCheck %v", d)
		}
	}
}

// The catalog is not signed: what it says is new is shown as bounded plain text, and only a
// page among the project's releases on GitHub is opened.
func TestUpdateOfferNotes(t *testing.T) {
	o := &offer{Catalog: &desktoprelease.Catalog{Version: "v0.1.500"}}
	if o.whatsNew() != "" || len(o.changes()) != 0 || updateBody(o.changes()) != "Click to update." {
		t.Errorf("no changes: %q, %q", o.whatsNew(), updateBody(o.changes()))
	}
	o.Catalog.Changes = []string{"  Enter opens\r\n the\ttyped\x00folder.  ", " \n ", strings.Repeat("\u00e9", maxChangeLen+1)}
	got := o.changes()
	if len(got) != 2 || got[0] != "Enter opens the typed folder." ||
		got[1] != strings.Repeat("\u00e9", maxChangeLen-1)+"\u2026" {
		t.Errorf("changes: %q", got)
	}
	if want := "Enter opens the typed folder.\nAnd 1 more. Click to update."; updateBody(got) != want {
		t.Errorf("notification: %q", updateBody(got))
	}
	if want := "One.\nClick to update."; updateBody([]string{"One."}) != want {
		t.Errorf("notification of one change: %q", updateBody([]string{"One."}))
	}
	o.Catalog.Changes = []string{"One.", "Two."}
	if want := "What's new:\n\u2022 One.\n\u2022 Two."; o.whatsNew() != want {
		t.Errorf("what's new: %q", o.whatsNew())
	}
	o.Catalog.Changes = strings.Split("1 2 3 4 5 6", " ")
	if n := strings.Count(o.whatsNew(), "\n"); n != maxChanges || strings.Contains(o.whatsNew(), "more") {
		t.Errorf("%d changes fit: %q", maxChanges, o.whatsNew())
	}
	o.Catalog.Changes = strings.Split("1 2 3 4 5 6 7 8", " ")
	if news := o.whatsNew(); strings.Count(news, "\n") != maxChanges || !strings.HasSuffix(news, "\n\u2022 5\n\u2022 and 3 more") {
		t.Errorf("more changes than fit: %q", news)
	}

	for notes, want := range map[string]bool{
		"https://github.com/andyjmorgan/outpost/releases/tag/desktop-v0.1.500": true,
		"https://github.com/andyjmorgan/outpost/releases/":                     true,
		"": false,
		"http://github.com/andyjmorgan/outpost/releases/tag/desktop-v0.1.500":   false,
		"https://github.com/someone/outpost/releases/tag/desktop-v0.1.500":      false,
		"https://github.com/andyjmorgan/outpost/releases/../../../someone/else": false,
		"https://github.com/andyjmorgan/outpost/releases/%2e%2e/%2e%2e/x":       false,
		"https://github.com.evil.example/andyjmorgan/outpost/releases/tag/x":    false,
		"https://evil.example@github.com/andyjmorgan/outpost/releases/tag/x":    false,
		"https://github.com:444/andyjmorgan/outpost/releases/tag/x":             false,
		"file:///andyjmorgan/outpost/releases/x":                                false,
		"https://github.com/andyjmorgan/outpost/releases":                       false,
	} {
		o.Catalog.Notes = notes
		if got := o.notesURL(); (got != "") != want || (want && got != notes) {
			t.Errorf("notesURL(%q) = %q", notes, got)
		}
	}
}
