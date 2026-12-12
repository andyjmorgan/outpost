package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// proxyGitHub answers the proxy's requests as GitHub would, for alice's token only, and
// records the paths it was asked for.
type proxyGitHub struct {
	*httptest.Server
	mu    sync.Mutex
	paths []string
	body  string
}

func newProxyGitHub(t *testing.T) *proxyGitHub {
	g := &proxyGitHub{}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		g.mu.Lock()
		g.paths = append(g.paths, r.Method+" "+r.URL.RequestURI())
		if len(body) > 0 {
			g.body = string(body)
		}
		g.mu.Unlock()
		basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:gho_alice"))
		if r.Header.Get("Authorization") != basic && r.Header.Get("Authorization") != "Bearer gho_alice" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /alice/repo.git/info/refs?service=git-upload-pack":
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			w.Write([]byte("refs for " + r.Header.Get("Git-Protocol")))
		case "POST /alice/repo.git/git-upload-pack":
			w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
			w.Write([]byte("pack"))
		case "GET /repos/alice/repo/pulls/1":
			w.Write([]byte(`{"number":1,"title":"Draft one","state":"open","draft":true}`))
		case "GET /repos/alice/repo/pulls/2":
			w.Write([]byte(`{"number":2,"title":"Done","state":"closed","merged":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(g.Close)
	return g
}

func (g *proxyGitHub) asked() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.paths...)
}

func githubProxyRig(t *testing.T, features Features) (*dirRig, *proxyGitHub) {
	t.Helper()
	gh := newProxyGitHub(t)
	store := &MemoryStore{}
	for owner, token := range map[string]string{"alice": "gho_alice", "bob": "gho_bob"} {
		if err := store.SetGitHubAccount(context.Background(), owner, &GitHubAccount{Token: token}); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{Auth: tokenAuth{}, Devices: store, Features: features, GitHub: &GitHub{Web: gh.URL, API: gh.URL}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	r := &dirRig{t, s, store, &harness{t, srv}}
	r.enrol("alice", "box1")
	r.enrol("bob", "bobbox")
	return r, gh
}

func gitRequest(t *testing.T, base, method, path, token, device, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if device != "" {
		req.Header.Set("X-Device-Id", device)
	}
	req.Header.Set("Git-Protocol", "version=2")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

// A machine fetches a repository through the proxy with its own token. The proxy forwards
// Git's fetch, and nothing else, to that repository on GitHub with the account's token.
func TestTheGitHubProxyForwardsFetchesOnly(t *testing.T) {
	r, gh := githubProxyRig(t, Features{FeatureGitHub: true, FeatureGitHubProxy: true})
	base := r.h.srv.URL + "/api/v1/github/git/alice/repo.git"
	if code, body := gitRequest(t, base, "GET", "/info/refs?service=git-upload-pack", "host:alice", "box1", ""); code != 200 || body != "refs for version=2" {
		t.Fatalf("info/refs: %d %q", code, body)
	}
	if code, body := gitRequest(t, base, "POST", "/git-upload-pack", "host:alice", "box1", "0032want abc"); code != 200 || body != "pack" {
		t.Fatalf("git-upload-pack: %d %q", code, body)
	}
	if gh.body != "0032want abc" {
		t.Fatalf("GitHub was sent %q", gh.body)
	}
	before := len(gh.asked())
	for _, c := range []struct {
		method, path, token, device string
		want                        int
	}{
		{"GET", "/info/refs?service=git-receive-pack", "host:alice", "box1", 403},
		{"POST", "/git-receive-pack", "host:alice", "box1", 404},
		{"GET", "/HEAD", "host:alice", "box1", 404},
		{"HEAD", "/info/refs?service=git-receive-pack", "host:alice", "box1", 405},
		{"GET", "/info/refs?service=git-upload-pack", "", "box1", 401},
		{"GET", "/info/refs?service=git-upload-pack", "host:alice", "", 401},
		{"GET", "/info/refs?service=git-upload-pack", "host:bob", "box1", 401},
		{"GET", "/info/refs?service=git-upload-pack", "web:alice", "box1", 401},
	} {
		if code, _ := gitRequest(t, base, c.method, c.path, c.token, c.device, ""); code != c.want {
			t.Errorf("%s %s as %s from %q: %d, want %d", c.method, c.path, c.token, c.device, code, c.want)
		}
	}
	if code, _ := gitRequest(t, r.h.srv.URL+"/api/v1/github/git/alice/repo", "GET", "/info/refs?service=git-upload-pack", "host:alice", "box1", ""); code != 404 {
		t.Errorf("a path without .git: %d", code)
	}
	if got := gh.asked(); len(got) != before {
		t.Fatalf("refused requests reached GitHub: %v", got[before:])
	}
	// A repository the account cannot read is GitHub's 404, passed on.
	if code, _ := gitRequest(t, r.h.srv.URL+"/api/v1/github/git/alice/secret.git", "GET", "/info/refs?service=git-upload-pack", "host:alice", "box1", ""); code != 404 {
		t.Fatalf("a repository GitHub does not have: %d", code)
	}
	// Bob's machine fetches with bob's token, which this GitHub refuses: the connection is
	// taken for revoked, and the machine told to connect GitHub again.
	if code, _ := gitRequest(t, base, "GET", "/info/refs?service=git-upload-pack", "host:bob", "bobbox", ""); code != 404 {
		t.Fatalf("bob's refused token: %d", code)
	}
}

// With the switch off there is no proxy.
func TestTheGitHubProxyIsOffByDefault(t *testing.T) {
	r, gh := githubProxyRig(t, Features{FeatureGitHub: true})
	if code, _ := gitRequest(t, r.h.srv.URL+"/api/v1/github/git/alice/repo.git", "GET", "/info/refs?service=git-upload-pack", "host:alice", "box1", ""); code != 404 {
		t.Fatalf("with the switch off: %d", code)
	}
	if got := gh.asked(); len(got) != 0 {
		t.Fatalf("GitHub was asked %v", got)
	}
}

// A machine has only so many proxied calls, and an account only so many fetches under way.
func TestTheGitHubProxyIsLimited(t *testing.T) {
	s := &Server{}
	for range githubBurst {
		if ok, _ := s.githubAllow("box1"); !ok {
			t.Fatal("refused within the burst")
		}
	}
	if ok, wait := s.githubAllow("box1"); ok || wait <= 0 {
		t.Fatalf("past the burst: %v %s", ok, wait)
	}
	if ok, _ := s.githubAllow("box2"); !ok {
		t.Fatal("another machine was refused")
	}
	for range DefaultGitHubFetches {
		if !s.holdGitHubFetch("alice") {
			t.Fatal("refused within the default")
		}
	}
	if s.holdGitHubFetch("alice") {
		t.Fatal("took one past the default")
	}
	s.dropGitHubFetch("alice")
	if !s.holdGitHubFetch("alice") || !s.holdGitHubFetch("bob") {
		t.Fatal("a fetch given back was not reusable, or another account was refused")
	}

	r, _ := githubProxyRig(t, Features{FeatureGitHub: true, FeatureGitHubProxy: true})
	r.s.MaxGitHubFetches = -1
	r.s.githubRates = map[string]*rateBucket{"box1": {tokens: 0.5, at: time.Now()}}
	code, _ := gitRequest(t, r.h.srv.URL+"/api/v1/github/git/alice/repo.git", "GET", "/info/refs?service=git-upload-pack", "host:alice", "box1", "")
	if code != http.StatusTooManyRequests {
		t.Fatalf("a machine over its rate: %d", code)
	}
}

// A machine whose agent says github.proxy is told so in host.ping while the switch is on, is
// refused the token, and reads pull requests with github.pulls. Another machine, or any machine
// with the switch off, is served as before.
func TestAProxiedMachineIsNotGivenTheToken(t *testing.T) {
	for _, on := range []bool{true, false} {
		r, _ := githubProxyRig(t, Features{FeatureGitHub: true, FeatureGitHubProxy: on})
		r.enrol("alice", "box2")
		proxied := startRelayHost(t, r, "alice", "box1")
		hello := `{"jsonrpc":"2.0","method":"host.hello","params":{"os":"linux","arch":"amd64","agentVersion":"v0.1.1","protocol":1,"capabilities":["github.proxy"]}}`
		if err := proxied.ws.Write(context.Background(), websocket.MessageText, []byte(hello)); err != nil {
			t.Fatal(err)
		}
		old := startRelayHost(t, r, "alice", "box2")

		var pong wire.HostPingResult
		json.Unmarshal(proxied.ask(t, wire.MethodHostPing, `{}`).Result, &pong)
		if (pong.GithubProxy != nil && *pong.GithubProxy) != on {
			t.Fatalf("switch %v: host.ping says githubProxy %v", on, pong.GithubProxy)
		}
		pong = wire.HostPingResult{}
		json.Unmarshal(old.ask(t, wire.MethodHostPing, `{}`).Result, &pong)
		if pong.GithubProxy != nil {
			t.Fatalf("an agent without github.proxy was told githubProxy")
		}

		reply := proxied.ask(t, wire.MethodGithubToken, `{"repo":"alice/repo"}`)
		if on && (reply.Error == nil || reply.Error.Code != 403) {
			t.Fatalf("a proxied machine's github.token: %+v %s", reply.Error, reply.Result)
		}
		if !on && reply.Error != nil {
			t.Fatalf("switch off: github.token refused: %+v", reply.Error)
		}
		if reply := old.ask(t, wire.MethodGithubToken, `{"repo":"alice/repo"}`); reply.Error != nil {
			t.Fatalf("an older agent's github.token: %+v", reply.Error)
		}

		reply = proxied.ask(t, wire.MethodGithubPulls, `{"pulls":[{"repo":"alice/repo","number":1},{"repo":"alice/repo","number":2},{"repo":"alice/repo","number":3}]}`)
		if !on {
			if reply.Error == nil || reply.Error.Code != 404 {
				t.Fatalf("switch off: github.pulls %+v %s", reply.Error, reply.Result)
			}
			continue
		}
		var res wire.GithubPullsResult
		if reply.Error != nil || json.Unmarshal(reply.Result, &res) != nil {
			t.Fatalf("github.pulls: %+v %s", reply.Error, reply.Result)
		}
		want := []wire.SessionPullRequest{
			{Repo: "alice/repo", Number: 1, Title: "Draft one", State: wire.PullRequestStateDraft},
			{Repo: "alice/repo", Number: 2, Title: "Done", State: wire.PullRequestStateMerged},
		}
		if len(res.Pulls) != len(want) || res.Pulls[0] != want[0] || res.Pulls[1] != want[1] {
			t.Fatalf("github.pulls: %+v", res.Pulls)
		}
		if reply := old.ask(t, wire.MethodGithubPulls, `{"pulls":[]}`); reply.Error == nil || reply.Error.Code != 404 {
			t.Fatalf("an older agent's github.pulls: %+v", reply.Error)
		}
		if reply := proxied.ask(t, wire.MethodGithubPulls, `{"pulls":[{"repo":"../x","number":1}]}`); reply.Error == nil || reply.Error.Code != wire.CodeBadParams {
			t.Fatalf("a bad repo: %+v", reply.Error)
		}
	}
}

// An answer longer than the proxy carries is cut off: the machine's Git sees the connection
// break, never an answer that looks whole.
func TestTheGitHubProxyCutsOffALongAnswer(t *testing.T) {
	// "pack" is four bytes: whole at a limit of four, cut off at three.
	for limit, whole := range map[int64]bool{4: true, 3: false} {
		r, _ := githubProxyRig(t, Features{FeatureGitHub: true, FeatureGitHubProxy: true})
		r.s.githubAnswerMax = limit
		req, _ := http.NewRequest("POST", r.h.srv.URL+"/api/v1/github/git/alice/repo.git/git-upload-pack", strings.NewReader("want"))
		req.Header.Set("Authorization", "Bearer host:alice")
		req.Header.Set("X-Device-Id", "box1")
		resp, err := http.DefaultClient.Do(req)
		var data []byte
		if err == nil {
			data, err = io.ReadAll(resp.Body)
			resp.Body.Close()
		}
		if whole && (err != nil || string(data) != "pack") {
			t.Fatalf("an answer at the limit: %q %v", data, err)
		}
		if !whole && err == nil {
			t.Fatalf("an answer past the limit ended cleanly: %q", data)
		}
	}
}
