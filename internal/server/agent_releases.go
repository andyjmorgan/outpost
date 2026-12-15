package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/update"
)

// agentAssets are the binaries every release must carry: the install script offers each.
var agentAssets = []string{"outpost-host-darwin-amd64", "outpost-host-darwin-arm64", "outpost-host-linux-amd64", "outpost-host-linux-arm64"}

// optionalAgentAssets are carried by the releases that have them: the Windows agents, which
// releases older than the Windows port do not. A release is served without them when its signed
// SHA256SUMS does not list them, so a machine can still be pinned to one of those releases.
var optionalAgentAssets = []string{"outpost-host-windows-amd64.exe", "outpost-host-windows-arm64.exe"}

const (
	// agentFetchWait is how long a request waits for a release being fetched before it is
	// answered with the release served until now. The fetch carries on without it.
	agentFetchWait = 20 * time.Second
	// agentFetchTimeout bounds one fetch of a whole release.
	agentFetchTimeout = 10 * time.Minute
	// agentFetchRetry is how long a failed fetch is remembered before it is tried again.
	agentFetchRetry = 30 * time.Second
	// agentRefresh is how often the server looks for a new target or pin to fetch ahead of
	// the first agent that asks for it, and prunes releases nobody is offered any more.
	agentRefresh = 15 * time.Second
	// maxAgentBinary bounds a download, as the agent's own updater does.
	maxAgentBinary = 300 << 20
)

// AgentReleases decides which agent release this server ships, and serves it on
// /api/v1/agent/latest and /download/. The release is a setting in the database (AgentVersions):
// a target for every machine and pins for single machines. A release is fetched from BaseURL the
// first time it is needed, checked against the release keys built into the agent, and kept in
// CacheDir. Nothing is served until its signature and every checksum have been checked.
//
// When no target is set, or the target can't be fetched, the server keeps serving the release
// it served last, then the one baked into its image (Dir), then its own version from BaseURL.
type AgentReleases struct {
	// Dir is the release the image was built with (VERSION, the binaries, SHA256SUMS and its
	// signature). It was checked when the image was built. Optional.
	Dir string
	// BaseURL is where published releases are: <BaseURL>/<version>/<file>. Optional.
	BaseURL string
	// CacheDir is where fetched, verified releases are kept: <CacheDir>/<version>/.
	CacheDir string
	// Versions holds the target and the pins. Nil serves Dir only.
	Versions AgentVersions
	// Auth and Devices recognise a request from an enrolled device, for its pin.
	Auth    Authenticator
	Devices interface {
		Get(ctx context.Context, id string) (*Device, error)
	}
	// ServerVersion is this server's version: the release to offer when nothing else is.
	ServerVersion string
	// Keys are the keys a release must be signed with. Nil means the agent's built-in ones.
	Keys []update.ReleaseKey
	HTTP *http.Client
	Logf func(format string, args ...any)

	baked agentRelease
	once  sync.Once

	mu       sync.Mutex
	ready    map[string]*servedRelease // verified, by version
	fetching map[string]*agentFetch
	failed   map[string]agentFailure
	// lastGood is the target served most recently: what is served while a new target can't be.
	lastGood string
	// lastServed is what the last answer without a pin was, to log changes once.
	lastServed string
}

// servedRelease is a release ready to serve: its manifest and the directory its files are in.
type servedRelease struct {
	rel AgentRelease
	dir string
}

type agentFetch struct {
	done chan struct{}
	got  *servedRelease
	err  error
}

type agentFailure struct {
	at  time.Time
	err error
}

func (a *AgentReleases) logf(format string, args ...any) {
	if a.Logf != nil {
		a.Logf(format, args...)
	}
}

func (a *AgentReleases) init() {
	a.once.Do(func() {
		a.baked.dir = a.Dir
		a.ready = map[string]*servedRelease{}
		a.fetching = map[string]*agentFetch{}
		a.failed = map[string]agentFailure{}
		if a.CacheDir == "" {
			a.CacheDir = filepath.Join(os.TempDir(), "outpost-agent-releases")
		}
	})
}

func (a *AgentReleases) keys() []update.ReleaseKey {
	if a.Keys != nil {
		return a.Keys
	}
	return update.ReleaseKeys()
}

func (a *AgentReleases) client() *http.Client {
	if a.HTTP != nil {
		return a.HTTP
	}
	return update.Client()
}

// Handler serves /install.sh, /install.ps1, /download/{name} and /api/v1/agent/latest.
func (a *AgentReleases) Handler() http.Handler {
	a.init()
	mux := http.NewServeMux()
	// What installed agents ask to keep themselves current. Public, like the binaries.
	mux.HandleFunc("GET /api/v1/agent/latest", func(w http.ResponseWriter, r *http.Request) {
		s := a.pick(r)
		if s == nil {
			http.Error(w, "this server ships no versioned agent", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache")
		_ = json.NewEncoder(w).Encode(s.rel)
	})
	// The address goes into a script people pipe to a shell. A Host header may carry $( ) ;
	// and quotes, so anything but a plain host name or address is refused, not quoted. And
	// no cache keeps a copy: one made for another Host would send people to that server.
	mux.HandleFunc("GET /install.sh", func(w http.ResponseWriter, r *http.Request) {
		serveInstall(w, r, installScript, "text/x-shellscript; charset=utf-8")
	})
	mux.HandleFunc("GET /install.ps1", func(w http.ResponseWriter, r *http.Request) {
		serveInstall(w, r, installPowerShell, "text/plain; charset=utf-8")
	})
	mux.HandleFunc("GET /download/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		// The agents, and the release's signed checksums the updating agents check them against.
		if _, _, agent := agentBinary(name); !agent && name != "SHA256SUMS" && name != update.SigName {
			http.NotFound(w, r)
			return
		}
		s := a.pick(r)
		if s == nil {
			http.NotFound(w, r)
			return
		}
		path := filepath.Join(s.dir, name)
		if _, err := os.Stat(path); err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, path)
	})
	return mux
}

// device is the enrolled device a request comes from: it names itself in X-Device-Id and
// carries its host token, and the device is enrolled to the token's account. "" otherwise.
func (a *AgentReleases) device(r *http.Request) string {
	id := r.Header.Get("X-Device-Id")
	token := bearer(r)
	if id == "" || token == "" || a.Auth == nil || a.Devices == nil || !validDeviceID(id) {
		return ""
	}
	owner, err := a.Auth.HostToken(r.Context(), token)
	if err != nil {
		return ""
	}
	d, err := a.Devices.Get(r.Context(), id)
	if err != nil || d == nil || d.Owner != owner {
		return ""
	}
	return id
}

// agentUpdate lets the owner check the release offered to one machine without running
// host.update, which would install it. Compare against the version from the machine's hello.
func (s *Server) agentUpdate(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	d, err := s.Devices.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.logf("getting device: %v", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if d == nil || d.Owner != owner {
		http.NotFound(w, r)
		return
	}
	var latest string
	if s.AgentReleases != nil {
		name := update.AssetName(d.OS, d.Arch)
		if release := s.AgentReleases.pickFor(r.Context(), d.ID); release != nil &&
			slices.ContainsFunc(release.rel.Assets, func(a AgentAsset) bool { return a.Name == name }) {
			latest = release.rel.Version
		}
	}
	writeJSON(w, map[string]any{"current": d.AgentVersion, "latest": latest, "available": update.Newer(d.AgentVersion, latest)})
}

// pick is the release to answer a request with, or nil when there is none at all.
func (a *AgentReleases) pick(r *http.Request) *servedRelease {
	return a.pickFor(r.Context(), a.device(r))
}

// pickFor accepts only an authenticated device id, or "" for the public release.
func (a *AgentReleases) pickFor(ctx context.Context, id string) *servedRelease {
	a.init()
	var target string
	if a.Versions != nil {
		if id != "" {
			if pin, err := a.Versions.AgentPin(ctx, id); err != nil {
				a.logf("agent releases: reading the pin of %s: %v", id, err)
			} else if pin != "" {
				if s, err := a.release(ctx, pin); err == nil {
					return s
				} else {
					a.logf("agent releases: %s is pinned to %s, which can't be served (%v): offering it the default", id, pin, err)
				}
			}
		}
		var err error
		if target, err = a.Versions.AgentTarget(ctx); err != nil {
			a.logf("agent releases: reading the target version: %v", err)
		}
	}
	s, why := a.fallback(ctx, target)
	a.mu.Lock()
	if s != nil && s.rel.Version != a.lastServed {
		a.lastServed = s.rel.Version
		a.mu.Unlock()
		a.logf("agent releases: offering %s (%s)", s.rel.Version, why)
	} else {
		a.mu.Unlock()
	}
	return s
}

// fallback works down the list: the target, the target served last, the image's own release,
// and the server's own version.
func (a *AgentReleases) fallback(ctx context.Context, target string) (*servedRelease, string) {
	if target != "" {
		s, err := a.release(ctx, target)
		if err == nil {
			a.mu.Lock()
			a.lastGood = target
			a.mu.Unlock()
			return s, "the target version"
		}
		a.logf("agent releases: the target %s can't be served yet: %v", target, err)
	}
	a.mu.Lock()
	last := a.ready[a.lastGood]
	a.mu.Unlock()
	if last != nil {
		return last, "the last target served"
	}
	if rel, ok := a.baked.current(); ok {
		return &servedRelease{rel: rel, dir: a.Dir}, "the release in the image"
	}
	if _, ok := update.Parse(a.ServerVersion); ok && a.BaseURL != "" {
		if s, err := a.release(ctx, a.ServerVersion); err == nil {
			return s, "the server's own version"
		}
	}
	return nil, ""
}

var errNoReleasesURL = errors.New("no releases URL is configured (OUTPOST_AGENT_RELEASES_URL)")

// release is a verified release, fetched now if it has to be. A fetch takes as long as it
// takes; the caller waits for it up to agentFetchWait or its own deadline.
func (a *AgentReleases) release(ctx context.Context, version string) (*servedRelease, error) {
	a.init()
	if _, ok := update.Parse(version); !ok {
		return nil, fmt.Errorf("%q is not a release version", version)
	}
	f, s, err := a.startFetch(version)
	if s != nil || err != nil {
		return s, err
	}
	wait := time.NewTimer(agentFetchWait)
	defer wait.Stop()
	select {
	case <-f.done:
		return f.got, f.err
	case <-wait.C:
	case <-ctx.Done():
	}
	return nil, fmt.Errorf("%s is still being fetched", version)
}

// Prefetch starts fetching a release unless it is ready or on its way. It returns at once.
func (a *AgentReleases) Prefetch(version string) {
	a.init()
	if _, ok := update.Parse(version); ok {
		_, _, _ = a.startFetch(version)
	}
}

func (a *AgentReleases) startFetch(version string) (*agentFetch, *servedRelease, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.ready[version]; s != nil {
		return nil, s, nil
	}
	if f := a.fetching[version]; f != nil {
		return f, nil, nil
	}
	if a.BaseURL == "" {
		return nil, nil, errNoReleasesURL
	}
	if fail, ok := a.failed[version]; ok && time.Since(fail.at) < agentFetchRetry {
		return nil, nil, fail.err
	}
	f := &agentFetch{done: make(chan struct{})}
	a.fetching[version] = f
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), agentFetchTimeout)
		defer cancel()
		got, err := a.fetch(ctx, version)
		a.mu.Lock()
		delete(a.fetching, version)
		if err != nil {
			a.failed[version] = agentFailure{time.Now(), err}
		} else {
			delete(a.failed, version)
			a.ready[version] = got
		}
		a.mu.Unlock()
		if err != nil {
			a.logf("agent releases: fetching %s: %v", version, err)
		} else {
			a.logf("agent releases: %s is fetched and verified", version)
		}
		f.got, f.err = got, err
		close(f.done)
	}()
	return f, nil, nil
}

// fetch makes a release ready: from the cache directory if an earlier process left it there
// (checked again), or else from BaseURL. Either way the signature and every checksum are
// checked before anything is kept.
func (a *AgentReleases) fetch(ctx context.Context, version string) (*servedRelease, error) {
	dir := filepath.Join(a.CacheDir, version)
	if _, err := os.Stat(filepath.Join(dir, update.SigName)); err == nil {
		s, err := a.load(version, dir)
		if err == nil {
			return s, nil
		}
		a.logf("agent releases: the cached %s is not usable (%v): fetching it again", version, err)
	}
	// Whatever is there is not a usable release (an interrupted copy, say): start afresh.
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(a.CacheDir, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(a.CacheDir, ".fetch-"+version+"-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	base := strings.TrimRight(a.BaseURL, "/") + "/" + version + "/"
	sig, err := a.download(ctx, base+update.SigName, 64<<10, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", update.SigName, err)
	}
	sums, err := a.download(ctx, base+"SHA256SUMS", 1<<20, nil)
	if err != nil {
		return nil, fmt.Errorf("SHA256SUMS: %w", err)
	}
	digests, err := a.verifySums(version, sums, sig)
	if err != nil {
		return nil, err
	}
	for _, name := range releaseAssets(digests) {
		f, err := os.OpenFile(filepath.Join(tmp, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		_, err = a.download(ctx, base+name, maxAgentBinary, io.MultiWriter(f, h))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != digests[name] {
			return nil, fmt.Errorf("%w: %s of %s is %s, but its signed SHA256SUMS says %s", update.ErrChecksum, name, version, got, digests[name])
		}
	}
	for name, data := range map[string][]byte{"SHA256SUMS": sums, update.SigName: sig} {
		if err := os.WriteFile(filepath.Join(tmp, name), data, 0o644); err != nil {
			return nil, err
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		// Another process sharing the cache got there first: use (and check) its copy.
		if _, serr := os.Stat(dir); serr != nil {
			return nil, err
		}
	}
	return a.load(version, dir)
}

// releaseAssets are the agents a release carries, from its verified digests: every one of
// agentAssets, then whichever optionalAgentAssets it lists.
func releaseAssets(digests map[string]string) []string {
	names := append([]string{}, agentAssets...)
	for _, name := range optionalAgentAssets {
		if digests[name] != "" {
			names = append(names, name)
		}
	}
	return names
}

// verifySums checks the signature and returns the agents' digests from SHA256SUMS: the four
// every release carries, and the optional ones it lists.
func (a *AgentReleases) verifySums(version string, sums, sig []byte) (map[string]string, error) {
	if _, err := update.VerifySums(version, sums, sig, a.keys()); err != nil {
		return nil, err
	}
	parsed, err := update.ParseSums(bytes.NewReader(sums))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, name := range agentAssets {
		if parsed[name] == "" {
			return nil, fmt.Errorf("the signed SHA256SUMS of %s does not list %s", version, name)
		}
		out[name] = parsed[name]
	}
	for _, name := range optionalAgentAssets {
		if parsed[name] != "" {
			out[name] = parsed[name]
		}
	}
	return out, nil
}

// load checks a release on disk, signature and every binary, and describes it.
func (a *AgentReleases) load(version, dir string) (*servedRelease, error) {
	sums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return nil, err
	}
	sig, err := os.ReadFile(filepath.Join(dir, update.SigName))
	if err != nil {
		return nil, err
	}
	digests, err := a.verifySums(version, sums, sig)
	if err != nil {
		return nil, err
	}
	rel := AgentRelease{Version: version, Assets: []AgentAsset{}}
	for _, name := range releaseAssets(digests) {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		n, err := io.Copy(h, f)
		f.Close()
		if err != nil {
			return nil, err
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != digests[name] {
			return nil, fmt.Errorf("%w: %s of %s", update.ErrChecksum, name, version)
		}
		goos, goarch, _ := agentBinary(name)
		rel.Assets = append(rel.Assets, AgentAsset{Name: name, OS: goos, Arch: goarch, Size: n, SHA256: digests[name]})
	}
	return &servedRelease{rel: rel, dir: dir}, nil
}

// download reads one file of a release into w, or returns it when w is nil.
func (a *AgentReleases) download(ctx context.Context, rawURL string, limit int64, w io.Writer) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "outpost-server/"+a.ServerVersion)
	resp, err := a.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	var buf bytes.Buffer
	if w == nil {
		w = &buf
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if n > limit {
		return nil, errors.New("larger than a release file can be")
	}
	return buf.Bytes(), nil
}

// Run fetches a new target or pin as soon as it is set, so the first agent to ask does not
// wait for it, and drops cached releases nothing offers any more. It returns with ctx.
func (a *AgentReleases) Run(ctx context.Context) {
	a.init()
	if a.Versions == nil || a.BaseURL == "" {
		return
	}
	t := time.NewTicker(agentRefresh)
	defer t.Stop()
	for {
		a.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *AgentReleases) refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	target, err := a.Versions.AgentTarget(ctx)
	if err != nil {
		return
	}
	pins, err := a.Versions.AgentPins(ctx)
	if err != nil {
		return
	}
	keep := map[string]bool{}
	for _, v := range append([]string{target}, slices.Sorted(maps.Values(pins))...) {
		if v != "" {
			keep[v] = true
			a.Prefetch(v)
		}
	}
	a.mu.Lock()
	keep[a.lastGood] = true
	keep[a.ServerVersion] = true
	for v := range a.fetching {
		keep[v] = true
	}
	var drop []string
	for v := range a.ready {
		if !keep[v] {
			drop = append(drop, v)
			delete(a.ready, v)
		}
	}
	a.mu.Unlock()
	// What an earlier process left behind counts too, and so do the scratch directories of
	// fetches that never finished. A download already under way keeps its open file.
	if entries, err := os.ReadDir(a.CacheDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".fetch-") {
				if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 2*agentFetchTimeout {
					_ = os.RemoveAll(filepath.Join(a.CacheDir, name))
				}
				continue
			}
			if _, ok := update.Parse(name); ok && !keep[name] && !slices.Contains(drop, name) {
				drop = append(drop, name)
			}
		}
	}
	for _, v := range drop {
		a.logf("agent releases: dropping %s from the cache: nothing offers it any more", v)
		_ = os.RemoveAll(filepath.Join(a.CacheDir, v))
	}
}

// CheckRelease fetches a release into a scratch directory and verifies it, for
// `outpost agent-release set` to refuse a version no server could serve.
func CheckRelease(ctx context.Context, baseURL, version string, keys []update.ReleaseKey) (AgentRelease, error) {
	scratch, err := os.MkdirTemp("", "outpost-release-check-")
	if err != nil {
		return AgentRelease{}, err
	}
	defer os.RemoveAll(scratch)
	a := &AgentReleases{BaseURL: baseURL, CacheDir: scratch, Keys: keys}
	a.init()
	s, err := a.fetch(ctx, version)
	if err != nil {
		return AgentRelease{}, err
	}
	return s.rel, nil
}
