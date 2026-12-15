package server

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/update"
)

// fakeR2 is a bucket of published releases: /<version>/<file>.
type fakeR2 struct {
	mu    sync.Mutex
	files map[string][]byte
	down  atomic.Bool
	gets  atomic.Int32
	srv   *httptest.Server
}

func newFakeR2(t *testing.T) *fakeR2 {
	b := &fakeR2{files: map[string][]byte{}}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.gets.Add(1)
		if b.down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		b.mu.Lock()
		data, ok := b.files[r.URL.Path]
		b.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func agentBody(version, name string) []byte { return []byte("agent " + version + " " + name) }

func hexSum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// publish puts a release signed with key in the bucket: the agents every release carries, and
// any more named.
func (b *fakeR2) publish(key ed25519.PrivateKey, version string, more ...string) {
	var sums strings.Builder
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, name := range append(append([]string{}, agentAssets...), more...) {
		body := agentBody(version, name)
		b.files["/"+version+"/"+name] = body
		sums.WriteString(hexSum(body) + "  " + name + "\n")
	}
	sums.WriteString(hexSum([]byte("server")) + "  outpost-linux-amd64\n")
	b.files["/"+version+"/SHA256SUMS"] = []byte(sums.String())
	b.files["/"+version+"/"+update.SigName] = update.Sign(key, version, []byte(sums.String()))
}

func (b *fakeR2) set(path string, data []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.files[path] = data
}

func trusted(key ed25519.PrivateKey) []update.ReleaseKey {
	return []update.ReleaseKey{{Name: "current", Key: key.Public().(ed25519.PublicKey)}}
}

// pod is one server process's agent releases, with its own cache, on a shared store.
type pod struct {
	t   *testing.T
	a   *AgentReleases
	srv *httptest.Server
}

func newPod(t *testing.T, bucket *fakeR2, store *MemoryStore, key ed25519.PrivateKey, baked string) *pod {
	a := &AgentReleases{Dir: baked, BaseURL: bucket.srv.URL, CacheDir: t.TempDir(), Versions: store,
		Auth: tokenAuth{}, Devices: store, Keys: trusted(key), Logf: t.Logf}
	p := &pod{t: t, a: a, srv: httptest.NewServer(a.Handler())}
	t.Cleanup(p.srv.Close)
	return p
}

func (p *pod) get(path string, header http.Header) (int, []byte) {
	p.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, p.srv.URL+path, nil)
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

// latest is the version /api/v1/agent/latest offers ("" for a 404).
func (p *pod) latest(header http.Header) string {
	p.t.Helper()
	code, body := p.get("/api/v1/agent/latest", header)
	if code == http.StatusNotFound {
		return ""
	}
	var rel AgentRelease
	if code != http.StatusOK || json.Unmarshal(body, &rel) != nil {
		p.t.Fatalf("latest: %d %s", code, body)
	}
	return rel.Version
}

func bakedDir(t *testing.T, version string) string {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "VERSION"), []byte(version+"\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "outpost-host-linux-amd64"), agentBody(version, "outpost-host-linux-amd64"), 0o755)
	return dir
}

func TestAgentReleaseIsFetchedAndVerified(t *testing.T) {
	key := testSigningKey(t)
	bucket := newFakeR2(t)
	store := &MemoryStore{}
	p := newPod(t, bucket, store, key, bakedDir(t, "v0.1.1"))
	ctx := context.Background()

	// A good release: signed, every binary matches.
	bucket.publish(key, "v0.1.2")
	store.SetAgentTarget(ctx, "v0.1.2")
	code, body := p.get("/api/v1/agent/latest", nil)
	var rel AgentRelease
	if code != http.StatusOK || json.Unmarshal(body, &rel) != nil || rel.Version != "v0.1.2" || len(rel.Assets) != 4 {
		t.Fatalf("latest: %d %s", code, body)
	}
	for _, a := range rel.Assets {
		want := agentBody("v0.1.2", a.Name)
		if a.SHA256 != hexSum(want) || a.Size != int64(len(want)) || a.OS == "" || a.Arch == "" {
			t.Errorf("asset %+v", a)
		}
		if code, got := p.get("/download/"+a.Name, nil); code != http.StatusOK || string(got) != string(want) {
			t.Errorf("%s: %d %q", a.Name, code, got)
		}
	}

	// A release signed by a key the agent doesn't trust is never served.
	other := testSigningKey(t)
	bucket.publish(other, "v0.1.3")
	store.SetAgentTarget(ctx, "v0.1.3")
	if v := p.latest(nil); v != "v0.1.2" {
		t.Fatalf("an untrusted signature: offered %s, want the last good v0.1.2", v)
	}
	if _, err := os.Stat(filepath.Join(p.a.CacheDir, "v0.1.3")); err == nil {
		t.Fatal("an untrusted release was cached")
	}

	// A release whose binary was changed after signing is never served either.
	bucket.publish(key, "v0.1.4")
	bucket.set("/v0.1.4/outpost-host-darwin-arm64", []byte("tampered"))
	store.SetAgentTarget(ctx, "v0.1.4")
	if v := p.latest(nil); v != "v0.1.2" {
		t.Fatalf("a checksum mismatch: offered %s", v)
	}
	if _, err := p.a.release(ctx, "v0.1.4"); !errors.Is(err, update.ErrChecksum) {
		t.Fatalf("the mismatch is %v", err)
	}
	if code, got := p.get("/download/outpost-host-darwin-arm64", nil); code != http.StatusOK || string(got) != string(agentBody("v0.1.2", "outpost-host-darwin-arm64")) {
		t.Fatalf("download during a mismatch: %d %q", code, got)
	}

	// A SHA256SUMS signed for another version is refused too.
	bucket.publish(key, "v0.1.5")
	bucket.set("/v0.1.5/"+update.SigName, update.Sign(key, "v0.1.2", []byte("x")))
	if _, err := p.a.release(ctx, "v0.1.5"); !errors.Is(err, update.ErrSignature) {
		t.Fatalf("a signature for another version: %v", err)
	}

	// Clearing the target goes back to the image's release.
	store.SetAgentTarget(ctx, "")
	// The last good target still wins over the image while this process has it.
	if v := p.latest(nil); v != "v0.1.2" {
		t.Fatalf("no target: offered %s", v)
	}
}

// The Windows agents are served from the releases that have them. A release from before the
// Windows port is still served, without them.
func TestAgentReleaseWithAndWithoutTheWindowsAgents(t *testing.T) {
	key := testSigningKey(t)
	bucket := newFakeR2(t)
	store := &MemoryStore{}
	p := newPod(t, bucket, store, key, bakedDir(t, "v0.1.1"))
	ctx := context.Background()
	assets := func() map[string]AgentAsset {
		t.Helper()
		code, body := p.get("/api/v1/agent/latest", nil)
		var rel AgentRelease
		if code != http.StatusOK || json.Unmarshal(body, &rel) != nil {
			t.Fatalf("latest: %d %s", code, body)
		}
		out := map[string]AgentAsset{}
		for _, a := range rel.Assets {
			out[a.Name] = a
		}
		return out
	}

	bucket.publish(key, "v0.1.2")
	store.SetAgentTarget(ctx, "v0.1.2")
	if got := assets(); len(got) != 4 {
		t.Fatalf("a release without the Windows agents: %+v", got)
	}
	if code, _ := p.get("/download/outpost-host-windows-amd64.exe", nil); code != http.StatusNotFound {
		t.Fatalf("a Windows agent the release does not have: status %d", code)
	}

	bucket.publish(key, "v0.1.3", optionalAgentAssets...)
	store.SetAgentTarget(ctx, "v0.1.3")
	got := assets()
	if len(got) != 6 {
		t.Fatalf("a release with the Windows agents: %+v", got)
	}
	for name, arch := range map[string]string{"outpost-host-windows-amd64.exe": "amd64", "outpost-host-windows-arm64.exe": "arm64"} {
		want := agentBody("v0.1.3", name)
		if a := got[name]; a.OS != "windows" || a.Arch != arch || a.SHA256 != hexSum(want) || a.Size != int64(len(want)) {
			t.Errorf("asset %+v", a)
		}
		if code, body := p.get("/download/"+name, nil); code != http.StatusOK || string(body) != string(want) {
			t.Errorf("%s: %d %q", name, code, body)
		}
	}
	// The name is exact: .exe on Windows and only there.
	for _, name := range []string{"outpost-host-windows-amd64", "outpost-host-linux-amd64.exe"} {
		if code, _ := p.get("/download/"+name, nil); code != http.StatusNotFound {
			t.Errorf("%s: status %d", name, code)
		}
	}

	// A Windows agent the signed SHA256SUMS lists is checked like the others.
	bucket.publish(key, "v0.1.4", optionalAgentAssets...)
	bucket.set("/v0.1.4/outpost-host-windows-arm64.exe", []byte("tampered"))
	if _, err := p.a.release(ctx, "v0.1.4"); !errors.Is(err, update.ErrChecksum) {
		t.Fatalf("a changed Windows agent: %v", err)
	}
}

func TestAgentTargetChangeReachesEveryPod(t *testing.T) {
	key := testSigningKey(t)
	bucket := newFakeR2(t)
	store := &MemoryStore{}
	baked := bakedDir(t, "v0.1.1")
	a, b := newPod(t, bucket, store, key, baked), newPod(t, bucket, store, key, baked)
	bucket.publish(key, "v0.1.2")
	bucket.publish(key, "v0.1.3")
	for _, p := range []*pod{a, b} {
		if v := p.latest(nil); v != "v0.1.1" {
			t.Fatalf("no target: %s, want the image's v0.1.1", v)
		}
	}
	ctx := context.Background()
	for _, target := range []string{"v0.1.2", "v0.1.3"} {
		if err := store.SetAgentTarget(ctx, target); err != nil {
			t.Fatal(err)
		}
		for i, p := range []*pod{a, b} {
			if v := p.latest(nil); v != target {
				t.Fatalf("pod %d offers %s after the target moved to %s", i, v, target)
			}
			if _, got := p.get("/download/outpost-host-linux-amd64", nil); string(got) != string(agentBody(target, "outpost-host-linux-amd64")) {
				t.Fatalf("pod %d serves %q", i, got)
			}
		}
	}
}

func TestAgentUpdateForMachine(t *testing.T) {
	ctx := context.Background()
	key := testSigningKey(t)
	bucket := newFakeR2(t)
	store := &MemoryStore{}
	p := newPod(t, bucket, store, key, "")
	s := &Server{Auth: tokenAuth{}, Devices: store, AgentReleases: p.a}
	h := &harness{t, httptest.NewServer(s.Handler())}
	t.Cleanup(h.srv.Close)
	const path = "/api/v1/devices/box/agent-update"
	for _, v := range []string{"v0.1.9", "v0.1.10", "v0.1.11"} {
		bucket.publish(key, v)
	}
	for _, tc := range []struct {
		name, current, platform, target, pin, latest string
		available                                    bool
	}{
		{"no release", "v0.1.9", "linux", "", "", "", false},
		{"newer", "v0.1.9", "linux", "v0.1.10", "", "v0.1.10", true},
		{"current", "v0.1.10", "linux", "v0.1.10", "", "v0.1.10", false},
		{"newer pin", "v0.1.10", "linux", "v0.1.10", "v0.1.11", "v0.1.11", true},
		{"older pin", "v0.1.10", "linux", "v0.1.11", "v0.1.9", "v0.1.9", false},
		{"missing pin falls back", "v0.1.10", "linux", "v0.1.11", "v0.1.12", "v0.1.11", true},
		{"no binary", "v0.1.9", "windows", "v0.1.10", "", "", false},
		{"development build", "dev", "linux", "v0.1.10", "", "v0.1.10", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := store.Enrol(ctx, Device{ID: "box", Owner: "alice", OS: tc.platform, Arch: "amd64", AgentVersion: tc.current}); err != nil {
				t.Fatal(err)
			}
			if err := store.SetAgentTarget(ctx, tc.target); err != nil {
				t.Fatal(err)
			}
			if err := store.SetAgentPin(ctx, "box", tc.pin); err != nil {
				t.Fatal(err)
			}
			code, body := h.do("GET", path, "web:alice", "")
			var got struct {
				Current, Latest string
				Available       bool
			}
			if code != 200 || json.Unmarshal([]byte(body), &got) != nil || got.Current != tc.current || got.Latest != tc.latest || got.Available != tc.available {
				t.Fatalf("agent update: %d %s", code, body)
			}
		})
	}
	for token, want := range map[string]int{"": 401, "host:alice": 401, "web:bob": 404} {
		if code, _ := h.do("GET", path, token, ""); code != want {
			t.Errorf("agent update as %q: %d, want %d", token, code, want)
		}
	}
}

func TestAgentPinIsPerDevice(t *testing.T) {
	key := testSigningKey(t)
	bucket := newFakeR2(t)
	store := &MemoryStore{}
	p := newPod(t, bucket, store, key, "")
	ctx := context.Background()
	bucket.publish(key, "v0.1.2")
	bucket.publish(key, "v0.1.3")
	store.Enrol(ctx, Device{ID: "canary", Owner: "alice", Name: "easternkingdoms"})
	store.Enrol(ctx, Device{ID: "other", Owner: "alice", Name: "kalimdor"})
	store.SetAgentTarget(ctx, "v0.1.2")
	if err := store.SetAgentPin(ctx, "nobody", "v0.1.3"); !errors.Is(err, ErrNotEnrolled) {
		t.Fatalf("pinning a device that isn't enrolled: %v", err)
	}
	if id, err := store.FindDevice(ctx, "EasternKingdoms"); err != nil || id != "canary" {
		t.Fatalf("FindDevice = %q, %v", id, err)
	}
	if err := store.SetAgentPin(ctx, "canary", "v0.1.3"); err != nil {
		t.Fatal(err)
	}
	as := func(id, token string) http.Header {
		return http.Header{"X-Device-Id": {id}, "Authorization": {"Bearer " + token}}
	}
	for _, c := range []struct {
		why    string
		header http.Header
		want   string
	}{
		{"the pinned device", as("canary", "host:alice"), "v0.1.3"},
		{"another device", as("other", "host:alice"), "v0.1.2"},
		{"no identity (install.sh, an older agent)", nil, "v0.1.2"},
		{"an id without a token", http.Header{"X-Device-Id": {"canary"}}, "v0.1.2"},
		{"a bad token", as("canary", "web:alice"), "v0.1.2"},
		{"another account's token", as("canary", "host:bob"), "v0.1.2"},
	} {
		if v := p.latest(c.header); v != c.want {
			t.Errorf("%s: offered %s, want %s", c.why, v, c.want)
		}
	}

	// The agent's side: an identified ServerSource finds the pinned release and installs it.
	srv := httptest.NewServer(p.a.Handler())
	defer srv.Close()
	binary := filepath.Join(t.TempDir(), "outpost-host")
	os.WriteFile(binary, []byte("old"), 0o755)
	u := &update.Updater{Current: "v0.1.1", Binary: binary, GOOS: "linux", GOARCH: "amd64", Keys: trusted(key),
		Source: &update.ServerSource{ControlPlane: srv.URL, HTTP: update.Client(), UserAgent: "test", DeviceID: "canary",
			Token: func(context.Context) (string, error) { return "host:alice", nil }},
		Probe: func(_ context.Context, path string) (string, error) {
			return map[bool]string{true: "v0.1.1", false: "v0.1.3"}[path == binary], nil
		}}
	rel, newer, err := u.Check(ctx)
	if err != nil || !newer || rel.Version != "v0.1.3" {
		t.Fatalf("Check = %+v %v %v", rel, newer, err)
	}
	if err := u.Apply(ctx, rel); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(binary); string(got) != string(agentBody("v0.1.3", "outpost-host-linux-amd64")) {
		t.Fatalf("installed %q", got)
	}

	// A pin to a release that can't be served falls back to the default.
	store.SetAgentPin(ctx, "canary", "v0.1.9")
	if v := p.latest(as("canary", "host:alice")); v != "v0.1.2" {
		t.Fatalf("an unservable pin: %s", v)
	}
	// Unpinned, and removed devices lose their pin.
	store.SetAgentPin(ctx, "canary", "v0.1.3")
	store.Remove(ctx, "alice", "canary")
	if pins, _ := store.AgentPins(ctx); len(pins) != 0 {
		t.Fatalf("pins after the device was removed: %v", pins)
	}
}

func TestAgentReleasesWhenTheBucketIsDown(t *testing.T) {
	key := testSigningKey(t)
	bucket := newFakeR2(t)
	store := &MemoryStore{}
	baked := bakedDir(t, "v0.1.1")
	p := newPod(t, bucket, store, key, baked)
	ctx := context.Background()
	bucket.publish(key, "v0.1.2")
	bucket.publish(key, "v0.1.3")
	store.SetAgentTarget(ctx, "v0.1.2")
	if v := p.latest(nil); v != "v0.1.2" {
		t.Fatalf("offered %s", v)
	}

	// The bucket goes away and the target moves on: the last verified release stays.
	bucket.down.Store(true)
	store.SetAgentTarget(ctx, "v0.1.3")
	if v := p.latest(nil); v != "v0.1.2" {
		t.Fatalf("bucket down: offered %s, want the last verified v0.1.2", v)
	}
	if code, _ := p.get("/download/outpost-host-linux-arm64", nil); code != http.StatusOK {
		t.Fatalf("download with the bucket down: %d", code)
	}
	// A failed fetch is not retried on every request.
	before := bucket.gets.Load()
	p.latest(nil)
	p.latest(nil)
	if bucket.gets.Load() != before {
		t.Fatalf("the bucket was asked %d more times within the retry interval", bucket.gets.Load()-before)
	}

	// A process that restarts with the bucket still down uses what it verified before (checked
	// again) for the target it fetched, and the image's release otherwise.
	restarted := &AgentReleases{Dir: baked, BaseURL: bucket.srv.URL, CacheDir: p.a.CacheDir, Versions: store, Keys: trusted(key)}
	rs := httptest.NewServer(restarted.Handler())
	defer rs.Close()
	rp := &pod{t: t, a: restarted, srv: rs}
	if v := rp.latest(nil); v != "v0.1.1" {
		t.Fatalf("restarted with an unfetchable target: %s, want the image's v0.1.1", v)
	}
	store.SetAgentTarget(ctx, "v0.1.2")
	if v := rp.latest(nil); v != "v0.1.2" {
		t.Fatalf("restarted with the target cached: %s", v)
	}
	// A cached file changed on disk is not served: the release is fetched again, or not at all.
	os.WriteFile(filepath.Join(p.a.CacheDir, "v0.1.2", "outpost-host-linux-amd64"), []byte("changed"), 0o755)
	again := &AgentReleases{Dir: baked, BaseURL: bucket.srv.URL, CacheDir: p.a.CacheDir, Versions: store, Keys: trusted(key)}
	if _, err := again.release(ctx, "v0.1.2"); err == nil {
		t.Fatal("a changed cache was served with the bucket down")
	}
	bucket.down.Store(false)
	again.failed = map[string]agentFailure{}
	if s, err := again.release(ctx, "v0.1.2"); err != nil || s.rel.Version != "v0.1.2" {
		t.Fatalf("fetched again: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(p.a.CacheDir, "v0.1.2", "outpost-host-linux-amd64")); string(got) != string(agentBody("v0.1.2", "outpost-host-linux-amd64")) {
		t.Fatalf("the cache holds %q", got)
	}

	// No bucket, no image release, no target: nothing to offer, and install.sh still works.
	empty := &AgentReleases{Versions: &MemoryStore{}, ServerVersion: "dev"}
	es := httptest.NewServer(empty.Handler())
	defer es.Close()
	ep := &pod{t: t, a: empty, srv: es}
	if v := ep.latest(nil); v != "" {
		t.Fatalf("nothing to offer, yet %s", v)
	}
	if code, _ := ep.get("/install.sh", nil); code != http.StatusOK {
		t.Fatalf("install.sh: %d", code)
	}
	if code, _ := ep.get("/install.ps1", nil); code != http.StatusOK {
		t.Fatalf("install.ps1: %d", code)
	}
}

func TestAgentReleasesOfferTheServersOwnVersion(t *testing.T) {
	key := testSigningKey(t)
	bucket := newFakeR2(t)
	bucket.publish(key, "v0.1.7")
	a := &AgentReleases{BaseURL: bucket.srv.URL, CacheDir: t.TempDir(), Versions: &MemoryStore{}, ServerVersion: "v0.1.7", Keys: trusted(key)}
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	if v := (&pod{t: t, a: a, srv: srv}).latest(nil); v != "v0.1.7" {
		t.Fatalf("no target and no image release: %s, want the server's own v0.1.7", v)
	}
}

func TestInstallAndDownloadSmoke(t *testing.T) {
	key := testSigningKey(t)
	bucket := newFakeR2(t)
	store := &MemoryStore{}
	p := newPod(t, bucket, store, key, bakedDir(t, "v0.1.1"))
	bucket.publish(key, "v0.1.2")
	store.SetAgentTarget(context.Background(), "v0.1.2")
	code, script := p.get("/install.sh", nil)
	if code != http.StatusOK || !strings.Contains(string(script), `SERVER="`+p.srv.URL+`"`) || !strings.Contains(string(script), "/download/outpost-host-$os-$arch") {
		t.Fatalf("install.sh: %d\n%s", code, script)
	}
	code, ps1 := p.get("/install.ps1", nil)
	if code != http.StatusOK || !strings.Contains(string(ps1), "$Server = '"+p.srv.URL+"'") || !strings.Contains(string(ps1), "/download/outpost-host-windows-") {
		t.Fatalf("install.ps1: %d\n%s", code, ps1)
	}
	for _, name := range agentAssets {
		if code, got := p.get("/download/"+name, nil); code != http.StatusOK || string(got) != string(agentBody("v0.1.2", name)) {
			t.Errorf("%s: %d %q", name, code, got)
		}
	}
	_, sums := p.get("/download/SHA256SUMS", nil)
	_, sig := p.get("/download/"+update.SigName, nil)
	if _, err := update.VerifySums("v0.1.2", sums, sig, trusted(key)); err != nil {
		t.Fatalf("the served checksums: %v", err)
	}
	for _, path := range []string{"/download/VERSION", "/download/outpost-linux-amd64", "/download/..%2Fv0.1.2", "/download/outpost-host-windows-amd64"} {
		if code, _ := p.get(path, nil); code != http.StatusNotFound {
			t.Errorf("%s: %d", path, code)
		}
	}
}

func TestAgentReleasesPrunesWhatNothingOffers(t *testing.T) {
	key := testSigningKey(t)
	bucket := newFakeR2(t)
	store := &MemoryStore{}
	p := newPod(t, bucket, store, key, "")
	ctx := context.Background()
	bucket.publish(key, "v0.1.2")
	bucket.publish(key, "v0.1.3")
	bucket.publish(key, "v0.1.4")
	store.Enrol(ctx, Device{ID: "canary", Owner: "alice"})
	store.SetAgentTarget(ctx, "v0.1.2")
	p.latest(nil)
	store.SetAgentPin(ctx, "canary", "v0.1.3")
	store.SetAgentTarget(ctx, "v0.1.4")
	p.a.refresh(ctx)
	// The refresh starts fetching new versions without waiting; wait for them here.
	for _, v := range []string{"v0.1.3", "v0.1.4"} {
		if _, err := p.a.release(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	p.latest(nil) // v0.1.4 is now the last good target
	// What an earlier process left: a release nothing offers, and a fetch that never finished.
	os.MkdirAll(filepath.Join(p.a.CacheDir, "v0.1.1"), 0o755)
	stale := filepath.Join(p.a.CacheDir, ".fetch-v0.1.0-123")
	os.MkdirAll(stale, 0o755)
	old := time.Now().Add(-3 * agentFetchTimeout)
	os.Chtimes(stale, old, old)
	p.a.refresh(ctx)
	if _, err := os.Stat(stale); err == nil {
		t.Error("an abandoned fetch directory was kept")
	}
	for v, want := range map[string]bool{"v0.1.1": false, "v0.1.2": false, "v0.1.3": true, "v0.1.4": true} {
		if _, err := os.Stat(filepath.Join(p.a.CacheDir, v)); (err == nil) != want {
			t.Errorf("%s cached: %v, want %v", v, err == nil, want)
		}
	}
}

func testSigningKey(t *testing.T) ed25519.PrivateKey {
	_, k, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return k
}
