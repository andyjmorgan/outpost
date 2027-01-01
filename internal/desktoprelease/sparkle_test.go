package desktoprelease

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Decode by namespace, as Sparkle does, rather than by our encoder's struct tags.
type readAppcast struct {
	Item struct {
		Version string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle version"`
		Minimum string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle minimumSystemVersion"`
		Date    string `xml:"pubDate"`
		Link    string `xml:"link"`
		Notes   struct {
			Format string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle format,attr"`
			Text   string `xml:",chardata"`
		} `xml:"description"`
		Full string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle fullReleaseNotesLink"`
		File struct {
			URL       string `xml:"url,attr"`
			Length    int64  `xml:"length,attr"`
			Signature string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle edSignature,attr"`
		} `xml:"enclosure"`
	} `xml:"channel>item"`
}

func TestAppcast(t *testing.T) {
	dir := release(t)
	when := time.Date(2026, 12, 10, 12, 30, 0, 0, time.UTC)
	c, err := Build(dir, v, "https://releases.example", "https://example/notes?a=1&b=2", when)
	if err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	// Without changes the feed carries no release notes, only the link to them.
	bare, err := Appcast(dir, c, key)
	if err != nil || strings.Contains(string(bare), "<description") {
		t.Fatalf("appcast without changes: %v\n%s", err, bare)
	}
	c.Changes = []string{"Enter opens the typed folder.", " ", "Tabs & <b>panes</b>"}
	feed, err := Appcast(dir, c, key)
	if err != nil {
		t.Fatal(err)
	}
	var got readAppcast
	if err := xml.Unmarshal(feed, &got); err != nil {
		t.Fatal(err)
	}
	// Sparkle shows the notes as plain text, so a change can never be markup.
	if want := "\u2022 Enter opens the typed folder.\n\u2022 Tabs & <b>panes</b>"; got.Item.Notes.Text != want ||
		got.Item.Notes.Format != "plain-text" || got.Item.Full != c.Notes {
		t.Fatalf("appcast release notes: %+v, full notes %q", got.Item.Notes, got.Item.Full)
	}
	f, _ := c.Find("macos", "arm64", "dmg")
	if got.Item.Version != "0.1.407" || got.Item.Minimum != "12.0" || got.Item.Date != when.Format(time.RFC1123Z) || got.Item.Link != c.Notes {
		t.Fatalf("appcast metadata: %+v", got.Item)
	}
	if got.Item.File.URL != f.URL || got.Item.File.Length != f.Size {
		t.Fatalf("appcast enclosure: %+v", got.Item.File)
	}
	sig, err := base64.StdEncoding.DecodeString(got.Item.File.Signature)
	if err != nil || !ed25519.Verify(pub, []byte("package 0"), sig) {
		t.Fatal("signature is not Ed25519 over the exact disk image bytes")
	}
	if ed25519.Verify(pub, []byte("package 1"), sig) {
		t.Fatal("accepted a changed archive")
	}

	// On the macOS CI runner, prove that Sparkle itself accepts our signatures. The key is
	// generated for this test only. Sparkle's key file holds the 32-byte seed, not Go's
	// 64-byte private key (seed plus public key).
	if verifier := os.Getenv("OUTPOST_SPARKLE_SIGN_UPDATE"); verifier != "" {
		keyPath := filepath.Join(t.TempDir(), "test-key")
		if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(key.Seed())), 0o600); err != nil {
			t.Fatal(err)
		}
		verify := func(file string) error {
			cmd := exec.Command(verifier, "--verify", "--ed-key-file", keyPath, filepath.Join(dir, file), got.Item.File.Signature)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Logf("Sparkle verifier: %s", out)
			}
			return err
		}
		if err := verify(f.Name); err != nil {
			t.Fatalf("Sparkle rejected the signature: %v", err)
		}
		if err := verify(names[1]); err == nil {
			t.Fatal("Sparkle accepted the signature for a different file")
		}
	}
}

func TestAppcastRefuses(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	for name, spoil := range map[string]func(*Catalog, string){
		"changed archive": func(_ *Catalog, dir string) { os.WriteFile(filepath.Join(dir, names[0]), []byte("package x"), 0o644) },
		"missing archive": func(_ *Catalog, dir string) { os.Remove(filepath.Join(dir, names[0])) },
		"wrong size":      func(c *Catalog, _ string) { c.Files[0].Size++ },
		"missing dmg":     func(c *Catalog, _ string) { c.Files = c.Files[1:] },
		"plain http":      func(c *Catalog, _ string) { c.Files[0].URL = "http://example/app.dmg" },
		"outside release": func(c *Catalog, _ string) { c.Files[0].Name = "../../app.dmg" },
		"invalid version": func(c *Catalog, _ string) { c.Version = "dev" },
		"invalid date":    func(c *Catalog, _ string) { c.Released = "today" },
	} {
		t.Run(name, func(t *testing.T) {
			dir := release(t)
			c, err := Build(dir, v, "https://releases.example", "", time.Now())
			if err != nil {
				t.Fatal(err)
			}
			spoil(c, dir)
			if _, err := Appcast(dir, c, key); err == nil {
				t.Fatal("published an invalid appcast")
			}
		})
	}
	if _, err := Appcast("", &Catalog{}, nil); err == nil || !strings.Contains(err.Error(), "signing key") {
		t.Fatalf("missing signing key: %v", err)
	}
}
