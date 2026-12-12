package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The GitHub proxy keeps the account's GitHub token on the server (review S3). A machine that
// can work without the token says so in host.hello (githubProxyCapability). While the
// github_proxy switch is on, the relay tells it so in host.ping (githubProxy), refuses its
// github.token, and serves it instead:
//
//   - Git's smart HTTP, read only: info/refs for git-upload-pack and git-upload-pack itself,
//     under /api/v1/github/git/{owner}/{name}.git/, forwarded to that repository on GitHub
//     with the account's token. Nothing else is forwarded, so nothing can be pushed.
//   - github.pulls on the machine's socket: the state of linked pull requests.
//
// A machine can still read the account's repositories this way, but only through this
// server, which limits and logs every call, and it never holds a token that works anywhere
// else. docs/contract.md section 9 is the contract.

// githubProxyMax is the most a proxied answer may carry (Server.githubAnswerMax overrides it
// in tests). One that would be longer is cut off, so Git fails rather than taking a partial
// pack for a whole one.
const githubProxyMax = 2 << 30

// githubProxyCapability is listed in host.hello by an agent that fetches through the proxy.
const githubProxyCapability = "github.proxy"

const (
	// DefaultGitHubFetches is how many proxied Git requests one account may have under way at
	// one process at once, unless Server.MaxGitHubFetches says otherwise.
	DefaultGitHubFetches = 4
	// githubProxyBody is the longest request body Git may send (its wants and haves).
	githubProxyBody = 8 << 20
	// githubRefsTimeout and githubFetchTimeout bound one proxied request. A drain closes what
	// is still under way when its grace is up, as it closes every other connection.
	githubRefsTimeout  = 30 * time.Second
	githubFetchTimeout = 10 * time.Minute
	// githubRate and githubBurst limit each machine's proxied calls, Git and github.pulls
	// alike: a fetch is two or three, a pull request refresh one a minute.
	githubRate  = 1.0 // a second
	githubBurst = 60
	// githubPullsMax is how many pull requests one github.pulls may ask about.
	githubPullsMax = 20
)

// githubProxy says whether the machine's agent fetches through the proxy.
func (h *hostConn) githubProxy() bool {
	hello := h.hello.Load()
	return hello != nil && slices.Contains(hello.Capabilities, githubProxyCapability)
}

// proxiesGitHub says whether this machine is served through the proxy, and not given the token.
func (s *Server) proxiesGitHub(h *hostConn) bool {
	return s.Features.On(FeatureGitHubProxy) && h.githubProxy()
}

// rateBucket is one machine's allowance of proxied calls.
type rateBucket struct {
	tokens float64
	at     time.Time
}

// githubAllow takes one of the machine's proxied calls. False, with how long until the next,
// when it has used them up.
func (s *Server) githubAllow(device string) (bool, time.Duration) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.githubRates == nil {
		s.githubRates = map[string]*rateBucket{}
	}
	if len(s.githubRates) > 1024 && now.Sub(s.githubPruned) > time.Minute {
		s.githubPruned = now
		// A bucket left alone this long is full again: forgetting it changes nothing.
		for id, b := range s.githubRates {
			if now.Sub(b.at) > githubBurst*time.Second/githubRate {
				delete(s.githubRates, id)
			}
		}
	}
	b := s.githubRates[device]
	if b == nil {
		b = &rateBucket{tokens: githubBurst, at: now}
		s.githubRates[device] = b
	}
	b.tokens = min(githubBurst, b.tokens+now.Sub(b.at).Seconds()*githubRate)
	b.at = now
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) / githubRate * float64(time.Second))
	}
	b.tokens--
	return true, 0
}

// holdGitHubFetch counts a proxied Git request against its account's limit at this process.
func (s *Server) holdGitHubFetch(owner string) bool {
	limit := s.MaxGitHubFetches
	if limit == 0 {
		limit = DefaultGitHubFetches
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit > 0 && s.githubFetches[owner] >= limit {
		return false
	}
	if s.githubFetches == nil {
		s.githubFetches = map[string]int{}
	}
	s.githubFetches[owner]++
	return true
}

// dropGitHubFetch gives back what holdGitHubFetch took.
func (s *Server) dropGitHubFetch(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.githubFetches[owner] <= 1 {
		delete(s.githubFetches, owner)
	} else {
		s.githubFetches[owner]--
	}
}

// githubMachine is the enrolled machine an HTTP request comes from (its host token and
// X-Device-Id, as for /api/v1/agent/latest), and the account it is enrolled to.
func (s *Server) githubMachine(r *http.Request) (id, owner string, ok bool) {
	id = r.Header.Get("X-Device-Id")
	if !validDeviceID(id) {
		return "", "", false
	}
	owner, err := s.Auth.HostToken(r.Context(), bearer(r))
	if err != nil {
		return "", "", false
	}
	d, err := s.Devices.Get(r.Context(), id)
	if err != nil || d == nil || d.Owner != owner {
		return "", "", false
	}
	return id, owner, true
}

// githubGit forwards one request of Git's smart HTTP, for fetching only, to GitHub.
func (s *Server) githubGit(w http.ResponseWriter, r *http.Request) {
	if !s.Features.On(FeatureGitHubProxy) || !s.Features.On(FeatureGitHub) || s.GitHub == nil || s.githubStore() == nil {
		http.NotFound(w, r)
		return
	}
	// The mux sends HEAD to a GET route: only GET and POST are forwarded.
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name, isGit := strings.CutSuffix(r.PathValue("repo"), ".git")
	repo := r.PathValue("owner") + "/" + name
	if !isGit || !ValidGitHubRepo(repo) {
		http.NotFound(w, r)
		return
	}
	upstream, op, timeout := "git-upload-pack", "fetch", githubFetchTimeout
	if r.Method == http.MethodGet {
		if r.URL.RawQuery != "service=git-upload-pack" {
			http.Error(w, "only git-upload-pack is served", http.StatusForbidden)
			return
		}
		upstream, op, timeout = "info/refs?service=git-upload-pack", "refs", githubRefsTimeout
	}
	device, owner, ok := s.githubMachine(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if s.draining.Load() {
		http.Error(w, "this server is restarting", http.StatusServiceUnavailable)
		return
	}
	if allowed, wait := s.githubAllow(device); !allowed {
		s.logf("github proxy: %s %s for machine %s: refused, over its rate", op, repo, device)
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		http.Error(w, "too many GitHub requests from this machine; try again in a moment", http.StatusTooManyRequests)
		return
	}
	if !s.holdGitHubFetch(owner) {
		s.logf("github proxy: %s %s for machine %s: refused, the account has as many under way as it may", op, repo, device)
		w.Header().Set("Retry-After", "5")
		http.Error(w, "too many GitHub fetches under way for this account; try again in a moment", http.StatusTooManyRequests)
		return
	}
	defer s.dropGitHubFetch(owner)
	var body []byte
	if r.Method == http.MethodPost {
		var err error
		if body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, githubProxyBody)); err != nil {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
	}
	began := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	status, n := 0, int64(0)
	err := s.withGitHubToken(ctx, owner, func(token string) error {
		var err error
		status, n, err = s.forwardGit(ctx, w, r, repo, upstream, body, token)
		return err
	})
	switch {
	case err == nil:
	case errors.Is(err, errGitHubNotConnected), errors.Is(err, errGitHubUnauthorized):
		status = http.StatusNotFound
		http.Error(w, "connect GitHub in Outpost Preferences → Integrations, then try again", status)
	case errors.Is(err, errGitHubStorage):
		status = http.StatusInternalServerError
		http.Error(w, "storage error", status)
	case status == 0:
		status = http.StatusBadGateway
		http.Error(w, "could not reach GitHub", status)
	}
	if err != nil && !errors.Is(err, errGitHubNotConnected) && !errors.Is(err, errGitHubUnauthorized) {
		s.logf("github proxy: %s %s for machine %s: %d after %d bytes in %s: %v", op, repo, device, status, n, time.Since(began).Round(time.Millisecond), err)
		if status == http.StatusOK {
			// The answer was cut short: end the connection, so that Git does not take what
			// it got for the whole of it.
			panic(http.ErrAbortHandler)
		}
		return
	}
	s.logf("github proxy: %s %s for machine %s: %d, %d bytes in %s", op, repo, device, status, n, time.Since(began).Round(time.Millisecond))
}

// errGitHubTooLong: GitHub's answer was longer than githubProxyMax.
var errGitHubTooLong = errors.New("the answer is longer than the proxy carries")

// forwardGit makes one request to GitHub and copies the answer to w. It writes nothing when it
// returns errGitHubUnauthorized, so the request can be made again with a renewed token. It
// returns the status written (0 for none) and the bytes copied.
func (s *Server) forwardGit(ctx context.Context, w http.ResponseWriter, r *http.Request, repo, upstream string, body []byte, token string) (int, int64, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, s.GitHub.web()+"/"+repo+".git/"+upstream, reader)
	if err != nil {
		return 0, 0, err
	}
	for _, h := range []string{"Git-Protocol", "Content-Type", "Content-Encoding", "Accept", "Accept-Encoding"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	if ua := r.Header.Get("User-Agent"); strings.HasPrefix(ua, "git/") {
		req.Header.Set("User-Agent", ua)
	}
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)))
	resp, err := s.githubGitClient().Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return 0, 0, errGitHubUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		http.Error(w, "no such repository, or the GitHub connection cannot read it", http.StatusNotFound)
		return http.StatusNotFound, 0, nil
	case resp.StatusCode != http.StatusOK:
		http.Error(w, "GitHub refused the request", http.StatusBadGateway)
		return http.StatusBadGateway, 0, fmt.Errorf("github answered %d", resp.StatusCode)
	}
	for _, h := range []string{"Content-Type", "Content-Encoding"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	limit := cmp.Or(s.githubAnswerMax, githubProxyMax)
	n, err := copyFlushing(w, io.LimitReader(resp.Body, limit))
	if err == nil && n == limit {
		if extra, _ := resp.Body.Read(make([]byte, 1)); extra > 0 {
			err = errGitHubTooLong
		}
	}
	return http.StatusOK, n, err
}

// copyFlushing copies an answer as it arrives: GitHub sends progress while it builds a pack,
// and an answer held back in a buffer looks to the edge like one that never came.
func copyFlushing(w http.ResponseWriter, r io.Reader) (int64, error) {
	rc := http.NewResponseController(w)
	_ = rc.Flush()
	buf := make([]byte, 32<<10)
	var n int64
	for {
		read, err := r.Read(buf)
		if read > 0 {
			written, werr := w.Write(buf[:read])
			n += int64(written)
			if werr != nil {
				return n, werr
			}
			_ = rc.Flush()
		}
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}

// githubGitClient carries proxied requests: no overall timeout (a fetch's context bounds it)
// and no redirects, so the token goes nowhere but the repository asked for.
func (s *Server) githubGitClient() *http.Client {
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if s.GitHub.Client != nil {
		c.Transport = s.GitHub.Client.Transport
	}
	return c
}

// githubPulls answers a machine's github.pulls: the state of the pull requests it names, read
// with the account's token. Off the socket's read loop: it waits on GitHub.
func (s *Server) githubPulls(h *hostConn, msg *wire.Message) {
	if !msg.IsRequest() {
		return
	}
	if !s.proxiesGitHub(h) || !s.Features.On(FeatureGitHub) || s.GitHub == nil || s.githubStore() == nil {
		h.reply(wire.NewError(msg.ID, wire.Errorf(404, "this relay does not read pull requests for machines")))
		return
	}
	var p wire.GithubPullsParams
	if json.Unmarshal(msg.Params, &p) != nil || len(p.Pulls) > githubPullsMax {
		h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "pulls is at most %d of {repo, number}", githubPullsMax)))
		return
	}
	names := make([]string, 0, len(p.Pulls))
	for _, pr := range p.Pulls {
		if !ValidGitHubRepo(pr.Repo) || pr.Number <= 0 {
			h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "repo must be owner/name and number positive")))
			return
		}
		names = append(names, pr.Repo+"#"+strconv.FormatInt(pr.Number, 10))
	}
	if allowed, _ := s.githubAllow(h.id); !allowed {
		s.logf("github proxy: pulls %s for machine %s: refused, over its rate", strings.Join(names, " "), h.id)
		h.reply(wire.NewError(msg.ID, wire.Errorf(429, "too many GitHub requests from this machine; try again in a moment")))
		return
	}
	if h.listing.Add(1) > hostLists {
		h.listing.Add(-1)
		h.reply(wire.NewError(msg.ID, wire.Errorf(429, "too many GitHub requests at once; try again in a moment")))
		return
	}
	go func() {
		defer h.listing.Add(-1)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out []wire.SessionPullRequest
		err := s.withGitHubToken(ctx, h.owner, func(token string) error {
			out = out[:0]
			for _, ref := range p.Pulls {
				var pr struct {
					Number int64  `json:"number"`
					Title  string `json:"title"`
					State  string `json:"state"`
					Merged bool   `json:"merged"`
					Draft  bool   `json:"draft"`
				}
				err := s.GitHub.get(ctx, token, "/repos/"+ref.Repo+"/pulls/"+strconv.FormatInt(ref.Number, 10), &pr)
				if errors.Is(err, errGitHubUnauthorized) || ctx.Err() != nil {
					return cmp.Or(err, ctx.Err())
				}
				if err != nil || pr.Number != ref.Number || (pr.State != "open" && pr.State != "closed") {
					continue
				}
				state := wire.PullRequestStateOpen
				switch {
				case pr.Merged:
					state = wire.PullRequestStateMerged
				case pr.State == "closed":
					state = wire.PullRequestStateClosed
				case pr.Draft:
					state = wire.PullRequestStateDraft
				}
				out = append(out, wire.SessionPullRequest{Repo: ref.Repo, Number: ref.Number, Title: pr.Title, State: state})
			}
			return nil
		})
		s.logf("github proxy: pulls %s for machine %s: %d read", strings.Join(names, " "), h.id, len(out))
		switch {
		case errors.Is(err, errGitHubNotConnected), errors.Is(err, errGitHubUnauthorized):
			h.reply(wire.NewError(msg.ID, wire.Errorf(404, "connect GitHub in Outpost Preferences → Integrations, then try again")))
		case err != nil:
			s.logf("github proxy: pulls for machine %s: %v", h.id, err)
			h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeAgentError, "could not read pull requests from GitHub")))
		default:
			res, _ := wire.NewResult(msg.ID, wire.GithubPullsResult{Pulls: append([]wire.SessionPullRequest{}, out...)})
			h.reply(res)
		}
	}()
}
