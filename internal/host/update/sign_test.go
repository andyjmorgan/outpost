package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestBuiltInReleaseKeys(t *testing.T) {
	want := []struct{ name, key string }{
		{"current", "nLjHpUpxtsueePZ3FUWsGU6/cDJM41LolO3bcqRmAf0="},
		{"next", "4JTRPFez1Q/MxJ3zIqUwap/71XIzNhblBwrlMuh9X0Q="},
		{"recovery", "twiyZyrF3L10jMjtIo+SM2iYmohT1jlA91LJvO1kDoM="},
	}
	keys := ReleaseKeys()
	if len(keys) != len(want) {
		t.Fatalf("%d release keys, want %d", len(keys), len(want))
	}
	readme, err := os.ReadFile("../../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range want {
		if keys[i].Name != w.name || base64.StdEncoding.EncodeToString(keys[i].Key) != w.key {
			t.Errorf("key %d is %s %s, want %s %s", i, keys[i].Name, base64.StdEncoding.EncodeToString(keys[i].Key), w.name, w.key)
		}
		// The README lists what a first install can be checked against.
		if fp := Fingerprint(keys[i].Key); !bytes.Contains(readme, []byte(fp)) || !bytes.Contains(readme, []byte(w.key)) {
			t.Errorf("README.md does not list the %s key (%s, %s)", w.name, w.key, fp)
		}
	}
}

func TestVerifySums(t *testing.T) {
	current, next, recovery, stranger := testKey(t), testKey(t), testKey(t), testKey(t)
	trusted := []ReleaseKey{{"current", pub(current)}, {"next", pub(next)}, {"recovery", pub(recovery)}}
	sums := []byte(digest([]byte("agent")) + "  outpost-host-linux-amd64\n")

	for _, k := range []struct {
		name string
		key  ed25519.PrivateKey
	}{{"current", current}, {"next", next}, {"recovery", recovery}} {
		got, err := VerifySums("v0.1.9", sums, Sign(k.key, "v0.1.9", sums), trusted)
		if err != nil || got.Name != k.name {
			t.Errorf("signed by %s: %v, %v", k.name, got.Name, err)
		}
	}

	refused := map[string]struct {
		sums, sig []byte
		why       string
	}{
		"unknown key":     {sums, Sign(stranger, "v0.1.9", sums), "does not trust"},
		"another version": {sums, Sign(current, "v0.1.8", sums), "signed for"},
		"tampered sums": {append([]byte(digest([]byte("evil"))+"  outpost-host-darwin-arm64\n"), sums...),
			Sign(current, "v0.1.9", sums), "does not verify"},
		"missing":   {sums, nil, "missing"},
		"malformed": {sums, []byte("hello\n"), "not an outpost-release"},
		// A stranger's signature that claims to be by a trusted key.
		"lying key line": {sums, bytes.Replace(Sign(stranger, "v0.1.9", sums),
			[]byte(base64.StdEncoding.EncodeToString(pub(stranger))), []byte(base64.StdEncoding.EncodeToString(pub(current))), 1), "does not verify"},
	}
	for name, c := range refused {
		_, err := VerifySums("v0.1.9", c.sums, c.sig, trusted)
		if !errors.Is(err, ErrSignature) || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: %v, want a refusal saying %q", name, err, c.why)
		}
	}
}

// refuse checks that the updater will not take the fixture's release, says why, and fetched
// nothing it was asked to run.
func refuse(t *testing.T, f *fixture, why string) {
	t.Helper()
	u := f.updater("v0.1.7")
	rel, newer, err := u.Check(context.Background())
	if !errors.Is(err, ErrSignature) || !strings.Contains(err.Error(), why) || newer || rel != nil {
		t.Fatalf("Check = %+v, %v, %v; want a signature refusal saying %q", rel, newer, err, why)
	}
	st, _ := LoadState(u.StateDir)
	if st == nil || st.Result != ResultFailed || !strings.Contains(st.Error, why) {
		t.Errorf("status does not say why: %+v", st)
	}
	// Apply on its own refuses too.
	rel = &Release{Version: f.version, Asset: "outpost-host-linux-amd64", URL: f.srv.URL + "/download/outpost-host-linux-amd64",
		SumsURL: f.srv.URL + "/download/SHA256SUMS", SigURL: f.srv.URL + "/download/SHA256SUMS.sig", SHA256: digest(f.body)}
	if err := u.Apply(context.Background(), rel); !errors.Is(err, ErrSignature) {
		t.Errorf("Apply = %v, want a signature refusal", err)
	}
	if f.download.Load() != 0 {
		t.Error("the binary was downloaded")
	}
	if got := f.installed(); got != "old agent" {
		t.Fatalf("binary is %q", got)
	}
	if _, err := os.Stat(PrevPath(f.binary)); err == nil {
		t.Error("a previous binary was kept for an update that did not happen")
	}
}

func TestUnsignedReleasesAreRefused(t *testing.T) {
	t.Run("missing signature", func(t *testing.T) {
		f := newFixture(t, "v0.1.8")
		f.sig = nil
		refuse(t, f, "SHA256SUMS.sig is missing")
	})
	t.Run("unknown key", func(t *testing.T) {
		f := newFixture(t, "v0.1.8")
		f.key = testKey(t)
		f.signRelease()
		refuse(t, f, "does not trust")
	})
	t.Run("tampered sums", func(t *testing.T) {
		f := newFixture(t, "v0.1.8")
		f.body = []byte("new agent v0.1.8 with something extra")
		f.sums = []byte(digest(f.body) + "  outpost-host-linux-amd64\n")
		refuse(t, f, "does not verify")
	})
	t.Run("an older release offered as newer", func(t *testing.T) {
		f := newFixture(t, "v0.1.6")
		f.version = "v0.1.8" // the manifest says v0.1.8; the signature is for v0.1.6
		refuse(t, f, `signed for "v0.1.6"`)
	})
	t.Run("signed but not listing this platform", func(t *testing.T) {
		f := newFixture(t, "v0.1.8")
		f.sums = []byte(digest(f.body) + "  outpost-host-darwin-arm64\n")
		f.sig = Sign(f.key, f.version, f.sums)
		u := f.updater("v0.1.7")
		if _, _, err := u.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "does not list") {
			t.Fatalf("Check = %v", err)
		}
	})
}

func TestEveryTrustedKeyIsAccepted(t *testing.T) {
	for _, name := range []string{"current", "next", "recovery"} {
		f := newFixture(t, "v0.1.8")
		others := []ReleaseKey{{"current", pub(testKey(t))}, {"next", pub(testKey(t))}, {"recovery", pub(testKey(t))}}
		for i := range others {
			if others[i].Name == name {
				others[i].Key = pub(f.key)
			}
		}
		f.trusted = others
		u := f.updater("v0.1.7")
		rel, newer, err := u.Check(context.Background())
		if err != nil || !newer {
			t.Fatalf("%s: Check = %v, %v", name, newer, err)
		}
		if err := u.Apply(context.Background(), rel); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := f.installed(); got != "new agent v0.1.8" {
			t.Fatalf("%s: binary is %q", name, got)
		}
	}
}

func TestTheManifestDigestIsNotTrusted(t *testing.T) {
	// A server that swaps the binary and claims its digest in the manifest is still caught by
	// the signed SHA256SUMS.
	f := newFixture(t, "v0.1.8")
	f.body = []byte("new agent v0.1.8, swapped")
	f.sum = digest(f.body)
	u := f.updater("v0.1.7")
	rel, _, err := u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Apply(context.Background(), rel); !errors.Is(err, ErrChecksum) {
		t.Fatalf("Apply = %v, want a checksum error", err)
	}
	if got := f.installed(); got != "old agent" {
		t.Fatalf("binary is %q", got)
	}
}
