package update

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Release is the newest agent binary a source offers for one platform.
type Release struct {
	Version string
	// Asset is the file's name: outpost-host-<os>-<arch>.
	Asset string
	// URL is where the bytes are.
	URL string
	// SumsURL and SigURL are the release's SHA256SUMS and its signature. SigURL is empty when
	// the release has none, and such a release is refused.
	SumsURL, SigURL string
	// SHA256 is the binary's digest from the signed SHA256SUMS. The updater sets it once the
	// signature has verified; it is empty until then.
	SHA256 string
	// verified is true once SHA256 comes from a SHA256SUMS signed for Version by a trusted key.
	verified bool
	// header is sent with every download (GitHub's API needs an Accept, and a token for a private repository).
	header http.Header
	// headerFor, when set, makes the header for each request instead: a download can come hours
	// after the check, and a short-lived token in it must be fresh.
	headerFor func(ctx context.Context) http.Header
}

// requestHeader is what to send with one request for this release.
func (r *Release) requestHeader(ctx context.Context) http.Header {
	if r.headerFor != nil {
		return r.headerFor(ctx)
	}
	return r.header
}

// Source is somewhere releases come from.
type Source interface {
	// Name is a word for logs and `outpost-host status`.
	Name() string
	// Latest is the newest release for a platform.
	Latest(ctx context.Context, goos, goarch string) (*Release, error)
}

// AssetName is the binary's name for a platform, the same in a release and on a server. A
// Windows binary ends in .exe, as Windows needs to run it.
func AssetName(goos, goarch string) string {
	name := "outpost-host-" + goos + "-" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// ErrNoRelease means the source has nothing for this platform (or nothing at all yet).
var ErrNoRelease = errors.New("no release for this platform")

// checkURL allows https anywhere and plain http only to this machine (tests, a dev server).
func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			return nil
		}
	}
	return fmt.Errorf("refusing %s://%s: updates are only fetched over https", u.Scheme, u.Host)
}

// Client is the HTTP client updates use: every hop of a redirect has to pass checkURL too.
func Client() *http.Client {
	return &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return checkURL(req.URL.String())
	}}
}

func get(ctx context.Context, c *http.Client, rawURL string, header http.Header) (*http.Response, error) {
	if err := checkURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("%w (%s answered 404)", ErrNoRelease, req.URL.Host)
		}
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	return resp, nil
}

func getJSON(ctx context.Context, c *http.Client, rawURL string, header http.Header, v any) error {
	resp, err := get(ctx, c, rawURL, header)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v)
}

func validDigest(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 32
}

// ServerSource follows the Outpost server this machine is enrolled with: the agent runs the
// release that server offers. Nothing on the machine needs a token for it, but an agent that
// has its sign-in sends it, with its device id, so the server can offer a machine pinned to
// another release (a canary) that release.
type ServerSource struct {
	// ControlPlane is the server's URL, as in the enrolment.
	ControlPlane string
	HTTP         *http.Client
	UserAgent    string
	// DeviceID and Token, when set, identify this machine to the server (X-Device-Id and its
	// host access token). Without them, or when Token fails, the check goes without: the
	// server then offers its default release.
	DeviceID string
	Token    func(ctx context.Context) (string, error)
}

func (s *ServerSource) Name() string { return "server" }

// header identifies the machine when it can. It is sent to this server only: every path the
// source builds is on it.
func (s *ServerSource) header(ctx context.Context) http.Header {
	h := http.Header{"User-Agent": {s.UserAgent}}
	if s.DeviceID != "" && s.Token != nil {
		if token, err := s.Token(ctx); err == nil && token != "" {
			h.Set("X-Device-Id", s.DeviceID)
			h.Set("Authorization", "Bearer "+token)
		}
	}
	return h
}

// Manifest is what GET /api/v1/agent/latest answers (internal/server writes the same shape).
type Manifest struct {
	Version string          `json:"version"`
	Assets  []ManifestAsset `json:"assets"`
}

// ManifestAsset is one binary the server ships.
type ManifestAsset struct {
	Name   string `json:"name"`
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func (s *ServerSource) Latest(ctx context.Context, goos, goarch string) (*Release, error) {
	base := strings.TrimRight(s.ControlPlane, "/")
	var m Manifest
	if err := getJSON(ctx, s.HTTP, base+"/api/v1/agent/latest", s.header(ctx), &m); err != nil {
		return nil, err
	}
	name := AssetName(goos, goarch)
	for _, a := range m.Assets {
		if a.Name != name {
			continue
		}
		// The download paths are ours to build: the server names a file, never a URL. The
		// manifest's digest is not trusted: the binary is checked against the signed SHA256SUMS.
		return &Release{Version: m.Version, Asset: name, URL: base + "/download/" + name,
			SumsURL: base + "/download/SHA256SUMS", SigURL: base + "/download/" + SigName, headerFor: s.header}, nil
	}
	return nil, ErrNoRelease
}

// GitHubSource reads a repository's GitHub Releases. A public repository needs no token; a
// private one needs a token that can read its contents.
type GitHubSource struct {
	// Repo is owner/name.
	Repo string
	// Token is optional. It is only ever sent to API (never to where an asset redirects).
	Token string
	// API is https://api.github.com unless a test says otherwise.
	API       string
	HTTP      *http.Client
	UserAgent string
}

func (g *GitHubSource) Name() string { return "github" }

func (g *GitHubSource) header(accept string) http.Header {
	h := http.Header{"Accept": {accept}, "User-Agent": {g.UserAgent}, "X-GitHub-Api-Version": {"2022-11-28"}}
	if g.Token != "" {
		h.Set("Authorization", "Bearer "+g.Token)
	}
	return h
}

func (g *GitHubSource) Latest(ctx context.Context, goos, goarch string) (*Release, error) {
	api := strings.TrimRight(g.API, "/")
	if api == "" {
		api = "https://api.github.com"
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"assets"`
	}
	if err := getJSON(ctx, g.HTTP, api+"/repos/"+g.Repo+"/releases/latest", g.header("application/vnd.github+json"), &rel); err != nil {
		if errors.Is(err, ErrNoRelease) && g.Token == "" {
			return nil, fmt.Errorf("%w: %s has no public release (a private repository needs a token)", ErrNoRelease, g.Repo)
		}
		return nil, err
	}
	name := AssetName(goos, goarch)
	var assetURL, sumsURL, sigURL string
	for _, a := range rel.Assets {
		switch a.Name {
		case name:
			assetURL = a.URL
		case "SHA256SUMS":
			sumsURL = a.URL
		case SigName:
			sigURL = a.URL
		}
	}
	if assetURL == "" || sumsURL == "" {
		return nil, ErrNoRelease
	}
	// Assets are fetched through the API, which works with and without a token. It redirects to
	// storage on another host, and Go drops the Authorization header when the host changes.
	return &Release{Version: rel.TagName, Asset: name, URL: assetURL, SumsURL: sumsURL, SigURL: sigURL,
		header: g.header("application/octet-stream")}, nil
}

// ParseSums reads sha256sum's output: "<hex>  <name>" a line.
func ParseSums(r io.Reader) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 {
			continue
		}
		if !validDigest(f[0]) {
			return nil, fmt.Errorf("SHA256SUMS: %q is not a SHA-256", f[0])
		}
		out[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
	}
	return out, sc.Err()
}
