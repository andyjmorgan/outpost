package desktoprelease

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const v = "v0.1.407"

// The names scripts/package.sh writes, as in the desktop-v0.1.407 release.
var names = []string{
	"Outpost-v0.1.407-macos-universal.dmg",
	"Outpost-v0.1.407-macos-universal.zip",
	"Outpost-v0.1.407-windows-amd64-setup.exe",
	"Outpost-v0.1.407-windows-arm64-setup.exe",
	"outpost-desktop-v0.1.407-windows-amd64.exe",
	"outpost-desktop-v0.1.407-windows-arm64.exe",
	"outpost-desktop-v0.1.407-linux-amd64.deb",
	"outpost-desktop-v0.1.407-linux-arm64.deb",
	"outpost-desktop-v0.1.407-linux-amd64.rpm",
	"outpost-desktop-v0.1.407-linux-arm64.rpm",
	"Outpost-v0.1.407-linux-x86_64.AppImage",
}

func TestClassify(t *testing.T) {
	want := map[string]string{
		names[0]:  "macos universal dmg",
		names[1]:  "macos universal zip",
		names[2]:  "windows amd64 installer",
		names[3]:  "windows arm64 installer",
		names[4]:  "windows amd64 portable",
		names[5]:  "windows arm64 portable",
		names[6]:  "linux amd64 deb",
		names[7]:  "linux arm64 deb",
		names[8]:  "linux amd64 rpm",
		names[9]:  "linux arm64 rpm",
		names[10]: "linux amd64 appimage",
	}
	for name, w := range want {
		o, a, f, err := Classify(name, v)
		if err != nil || o+" "+a+" "+f != w {
			t.Errorf("Classify(%s) = %s %s %s, %v; want %s", name, o, a, f, err, w)
		}
	}
	for _, bad := range []string{
		"Outpost-v0.1.406-macos-universal.dmg", // another version
		"Outpost-v0.1.407-macos-arm64.dmg",
		"Outpost-v0.1.407-linux-amd64.dmg",
		"Outpost-v0.1.407-plan9-amd64.deb",
		"outpost-desktop-v0.1.407-linux-amd64.tar.gz",
		"notes.md",
	} {
		if _, _, _, err := Classify(bad, v); err == nil {
			t.Errorf("Classify(%s) took it", bad)
		}
	}
}

func release(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	var sums strings.Builder
	for i, n := range names {
		body := []byte(fmt.Sprintf("package %d", i))
		if err := os.WriteFile(filepath.Join(dir, n), body, 0o644); err != nil {
			t.Fatal(err)
		}
		d := sha256.Sum256(body)
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(d[:]), n)
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS.sig"), []byte("sig"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestBuild(t *testing.T) {
	dir := release(t)
	when := time.Date(2026, 12, 7, 2, 0, 0, 0, time.FixedZone("x", 3600))
	c, err := Build(dir, v, "https://r.example/", "https://github.com/x/releases/tag/desktop-v0.1.407", when)
	if err != nil {
		t.Fatal(err)
	}
	if c.Released != "2026-12-07T01:00:00Z" || c.Schema != 1 || c.Version != v {
		t.Errorf("header: %+v", c)
	}
	if c.Sums != "https://r.example/desktop/v0.1.407/SHA256SUMS" || c.Signature != "https://r.example/desktop/v0.1.407/SHA256SUMS.sig" {
		t.Errorf("sums %s, signature %s", c.Sums, c.Signature)
	}
	if len(c.Files) != len(names) || c.Files[0].OS != "macos" || c.Files[len(c.Files)-1].OS != "linux" {
		t.Fatalf("files: %+v", c.Files)
	}
	f, ok := c.Find("macos", "arm64", "dmg")
	if !ok || f.URL != "https://r.example/desktop/v0.1.407/Outpost-v0.1.407-macos-universal.dmg" || f.Size != int64(len("package 0")) {
		t.Errorf("macOS dmg: %+v", f)
	}
	if _, ok := c.Find("linux", "arm64", "appimage"); ok {
		t.Error("found an arm64 AppImage")
	}
	data, _ := json.Marshal(c)
	back, err := Parse(data)
	if err != nil || len(back.Files) != len(names) {
		t.Fatalf("Parse: %v", err)
	}
}

func TestBuildRefuses(t *testing.T) {
	for name, spoil := range map[string]func(dir string){
		"a digest that differs": func(dir string) {
			os.WriteFile(filepath.Join(dir, names[0]), []byte("changed"), 0o644)
		},
		"a package not in SHA256SUMS": func(dir string) {
			os.WriteFile(filepath.Join(dir, "Outpost-v0.1.407-linux-arm64.AppImage"), []byte("x"), 0o644)
		},
		"a listed file that is missing": func(dir string) { os.Remove(filepath.Join(dir, names[3])) },
		"a stray file":                  func(dir string) { os.WriteFile(filepath.Join(dir, "notes.md"), nil, 0o644) },
	} {
		dir := release(t)
		spoil(dir)
		if _, err := Build(dir, v, "https://r.example", "", time.Now()); err == nil {
			t.Errorf("%s: built a catalog", name)
		}
	}
	if _, err := Build(release(t), v, "http://r.example", "", time.Now()); err == nil {
		t.Error("took an http base URL")
	}
	if _, err := Build(release(t), "desktop-v0.1.407", "https://r.example", "", time.Now()); err == nil {
		t.Error("took a tag for a version")
	}
}

func TestParseRefuses(t *testing.T) {
	for _, s := range []string{`{"schema":2,"version":"v0.1.1"}`, `{"schema":1,"version":"dev"}`, `nope`} {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("Parse(%s) took it", s)
		}
	}
}
