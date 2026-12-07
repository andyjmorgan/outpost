package server

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/update"
)

func TestAgentRelease(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer((&AgentReleases{Dir: dir}).Handler())
	defer srv.Close()
	get := func(path string) (int, []byte) {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}

	// Binaries without a version: nothing for an agent to follow.
	amd, arm := []byte("the linux/amd64 agent"), []byte("the darwin/arm64 agent")
	os.WriteFile(filepath.Join(dir, "outpost-host-linux-amd64"), amd, 0o755)
	os.WriteFile(filepath.Join(dir, "outpost-host-darwin-arm64"), arm, 0o755)
	os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)
	if code, _ := get("/api/v1/agent/latest"); code != http.StatusNotFound {
		t.Fatalf("no VERSION file: status %d, want 404", code)
	}

	os.WriteFile(filepath.Join(dir, "VERSION"), []byte("v0.1.12\n"), 0o644)
	code, body := get("/api/v1/agent/latest")
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	var rel AgentRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		t.Fatal(err)
	}
	if rel.Version != "v0.1.12" || len(rel.Assets) != 2 {
		t.Fatalf("release = %+v", rel)
	}
	want := map[string][]byte{"outpost-host-linux-amd64": amd, "outpost-host-darwin-arm64": arm}
	for _, a := range rel.Assets {
		sum := sha256.Sum256(want[a.Name])
		if want[a.Name] == nil || a.SHA256 != hex.EncodeToString(sum[:]) || a.Size != int64(len(want[a.Name])) {
			t.Errorf("asset %+v", a)
		}
		// The digest is of exactly what /download serves.
		_, served := get("/download/" + a.Name)
		got := sha256.Sum256(served)
		if hex.EncodeToString(got[:]) != a.SHA256 {
			t.Errorf("%s: the download does not match its digest", a.Name)
		}
	}
	if rel.Assets[0].OS == "" || rel.Assets[0].Arch == "" {
		t.Errorf("asset without a platform: %+v", rel.Assets[0])
	}

	// A new deployment: the digest follows the file.
	amd = []byte("the next linux/amd64 agent, longer")
	os.WriteFile(filepath.Join(dir, "outpost-host-linux-amd64"), amd, 0o755)
	os.WriteFile(filepath.Join(dir, "VERSION"), []byte("v0.1.13\n"), 0o644)
	// The release's signed SHA256SUMS, as the image build puts it beside the binaries.
	_, key, _ := ed25519.GenerateKey(nil)
	amdSum := sha256.Sum256(amd)
	sums := []byte(hex.EncodeToString(amdSum[:]) + "  outpost-host-linux-amd64\n")
	os.WriteFile(filepath.Join(dir, "SHA256SUMS"), sums, 0o644)
	os.WriteFile(filepath.Join(dir, "SHA256SUMS.sig"), update.Sign(key, "v0.1.13", sums), 0o644)

	// The agent's side of the same contract: it finds the release, checks its signature and installs it.
	binary := filepath.Join(t.TempDir(), "outpost-host")
	os.WriteFile(binary, []byte("old"), 0o755)
	u := &update.Updater{Current: "v0.1.12", Binary: binary, GOOS: "linux", GOARCH: "amd64",
		Source: &update.ServerSource{ControlPlane: srv.URL, HTTP: update.Client(), UserAgent: "test"},
		Keys:   []update.ReleaseKey{{Name: "current", Key: key.Public().(ed25519.PublicKey)}},
		Probe: func(_ context.Context, path string) (string, error) {
			return map[bool]string{true: "v0.1.12", false: "v0.1.13"}[path == binary], nil
		}}
	found, newer, err := u.Check(context.Background())
	if err != nil || !newer || found.Version != "v0.1.13" {
		t.Fatalf("Check = %+v, %v, %v", found, newer, err)
	}
	if err := u.Apply(context.Background(), found); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(binary); string(got) != string(amd) {
		t.Fatalf("installed %q", got)
	}

	// Nothing but agent binaries and the signed checksums leaves through /download.
	for path, want := range map[string][]byte{"/download/SHA256SUMS": sums, "/download/SHA256SUMS.sig": update.Sign(key, "v0.1.13", sums)} {
		if code, body := get(path); code != http.StatusOK || string(body) != string(want) {
			t.Errorf("%s: status %d, %q", path, code, body)
		}
	}
	for _, path := range []string{"/download/VERSION", "/download/notes.txt", "/download/..%2Fx", "/download/SHA256SUMS.asc"} {
		if code, _ := get(path); code != http.StatusNotFound {
			t.Errorf("%s: status %d", path, code)
		}
	}
}
