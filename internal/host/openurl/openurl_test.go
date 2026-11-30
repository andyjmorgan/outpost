package openurl

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

type notified struct {
	mu   sync.Mutex
	sent []wire.HostOpenURLParams
}

func (n *notified) notify(method string, params any) error {
	if method != wire.MethodHostOpenUrl {
		return fmt.Errorf("unexpected method %s", method)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, params.(wire.HostOpenURLParams))
	return nil
}

func (n *notified) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.sent)
}

func (n *notified) last(t *testing.T) wire.HostOpenURLParams {
	t.Helper()
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.sent) == 0 {
		t.Fatal("no host.openUrl was sent")
	}
	return n.sent[len(n.sent)-1]
}

// shortDir: a unix socket path must stay under ~104 bytes.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ou")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func startService(t *testing.T, binary string) (*Service, *notified) {
	t.Helper()
	n := &notified{}
	s := &Service{Dir: filepath.Join(shortDir(t), "dws"), Binary: binary, Notify: n.notify}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, n
}

func TestParseRedirect(t *testing.T) {
	cases := []struct {
		url  string
		host string
		port int
		path string
		ok   bool
	}{
		{"https://example.com/authorize?redirect_uri=http://localhost:1455/auth/callback&state=x", "localhost", 1455, "/auth/callback", true},
		{"https://example.com/a?redirect_uri=http%3A%2F%2F127.0.0.1%3A8085%2F", "127.0.0.1", 8085, "/", true},
		{"https://example.com/a?redirect_uri=http://[::1]:9000/cb", "::1", 9000, "/cb", true},
		{"https://example.com/a?redirect_uri=http://localhost/cb", "", 0, "", false},         // no port
		{"https://example.com/a?redirect_uri=http://evil.example:8080/cb", "", 0, "", false}, // not loopback
		{"https://example.com/a?redirect_uri=https://localhost:8080/cb", "", 0, "", false},   // not http
		{"https://example.com/a", "", 0, "", false},
	}
	for _, c := range cases {
		u, _ := url.Parse(c.url)
		host, port, path, ok := ParseRedirect(u)
		if ok != c.ok || host != c.host || port != c.port || path != c.path {
			t.Errorf("%s: got %q %d %q %v", c.url, host, port, path, ok)
		}
	}
}

// spawnedSelf makes this test process a spawn of the agent's for hint (as if claude.spawn had
// started it) and returns its token.
func spawnedSelf(t *testing.T, s *Service, hint string) string {
	t.Helper()
	token := s.Mint(hint)
	s.Bind(token, os.Getpid())
	if !s.Known(token) {
		t.Fatal("token not minted")
	}
	return token
}

// otherSpawn starts a child process (a spawn the caller does not run under) bound to hint.
func otherSpawn(t *testing.T, s *Service, hint string) string {
	t.Helper()
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	token := s.Mint(hint)
	s.Bind(token, cmd.Process.Pid)
	return token
}

func send(s *Service, token, url string) error {
	return Send(s.SocketPath(), Request{URL: url, Source: SourceBrowser, Token: token})
}

const loginURL = "https://example.com/authorize?redirect_uri=http://localhost:4567/cb&state=x"

// The helper (what BROWSER runs) reaches the agent over the socket; the kernel names the caller,
// the agent finds the spawn it runs under and sends host.openUrl attributed to that spawn's session.
func TestHelperSendsURLToAgent(t *testing.T) {
	s, n := startService(t, "/bin/false")
	token := spawnedSelf(t, s, "claude:abc")
	env := map[string]string{EnvSocket: s.SocketPath(), EnvToken: token}
	var stderr bytes.Buffer
	code := RunHelper([]string{"https://example.com/authorize?redirect_uri=http://localhost:4567/cb&state=x"},
		func(k string) string { return env[k] }, &stderr)
	if code != 0 {
		t.Fatalf("helper exit %d: %s", code, stderr.String())
	}
	got := n.last(t)
	if got.Source != SourceBrowser || wire.Val(got.SessionHint, "") != "claude:abc" || wire.Val(got.RedirectPort, 0) != 4567 ||
		wire.Val(got.RedirectPath, "") != "/cb" || wire.Val(got.RedirectHost, "") != "localhost" || got.ID == "" {
		t.Fatalf("unexpected notification %+v", got)
	}
	if _, ok := s.announced(4567); !ok {
		t.Fatal("port 4567 was not announced")
	}
}

func TestHelperFallsBackToPrintingTheURL(t *testing.T) {
	var stderr bytes.Buffer
	code := RunHelper([]string{"https://example.com/x"}, func(string) string { return "" }, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "https://example.com/x") {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
}

func TestAgentRefusesNonHTTPAndReportsOffline(t *testing.T) {
	s, _ := startService(t, "/bin/false")
	token := spawnedSelf(t, s, "claude:abc")
	if err := send(s, token, "file:///etc/passwd"); err == nil {
		t.Fatal("a file URL was accepted")
	}
	s.Notify = func(string, any) error { return errors.New("down") }
	if err := send(s, token, "https://example.com/"); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("offline: %v", err)
	}
}

// A process the agent did not spawn is refused, even with a live token of a real spawn.
func TestRefusesACallerTheAgentDidNotSpawn(t *testing.T) {
	s, n := startService(t, "/bin/false")
	token := otherSpawn(t, s, "claude:abc")
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	err := send(s, token, loginURL)
	if err == nil || !strings.Contains(err.Error(), "not started by a session the agent spawned") {
		t.Fatalf("not spawned: %v", err)
	}
	if n.count() != 0 {
		t.Fatalf("a refused link went upstream: %+v", n.sent)
	}
	if !strings.Contains(logs.String(), "refused a link to example.com/authorize") || strings.Contains(logs.String(), "state=x") ||
		strings.Contains(logs.String(), token) {
		t.Fatalf("refusal log: %q", logs.String())
	}
}

// The caller runs under a spawn, but presents another token: refused.
func TestRefusesAWrongToken(t *testing.T) {
	s, n := startService(t, "/bin/false")
	spawnedSelf(t, s, "claude:abc")
	for _, bad := range []string{"", "not-a-token", s.Mint("claude:abc")} {
		if err := send(s, bad, loginURL); err == nil || !strings.Contains(err.Error(), "token") {
			t.Fatalf("token %q: %v", bad, err)
		}
	}
	if n.count() != 0 {
		t.Fatalf("a refused link went upstream: %+v", n.sent)
	}
}

// Session A's token used from a process under session B: refused; B's own token is attributed to B.
func TestRefusesAnotherSessionsToken(t *testing.T) {
	s, n := startService(t, "/bin/false")
	tokenA := otherSpawn(t, s, "claude:session-a")
	tokenB := spawnedSelf(t, s, "claude:session-b")
	if err := send(s, tokenA, loginURL); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("A's token under B: %v", err)
	}
	if err := send(s, tokenB, loginURL); err != nil {
		t.Fatal(err)
	}
	if got := wire.Val(n.last(t).SessionHint, ""); got != "claude:session-b" {
		t.Fatalf("attributed to %q", got)
	}
}

// A spawn's token dies with its process.
func TestTokenRevokedWhenTheProcessExits(t *testing.T) {
	s, _ := startService(t, "/bin/false")
	cmd := exec.Command("true")
	token := s.Mint("process:p1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s.Bind(token, cmd.Process.Pid)
	_ = cmd.Wait()
	s.RevokePID(cmd.Process.Pid) // what the agent's Manager.OnExit hook does
	if s.Known(token) || s.Active() != 0 {
		t.Fatal("the token outlived its process")
	}
	// And one whose process vanished without a hook (a detached daemon) is swept.
	self := spawnedSelf(t, s, "codex")
	gone := s.Mint("codex")
	s.mu.Lock()
	s.byToken[gone].pid, s.byToken[gone].start = 999999999, 1
	s.byPID[999999999] = s.byToken[gone]
	s.mu.Unlock()
	if err := send(s, self, loginURL); err != nil {
		t.Fatal(err)
	}
	if s.Known(gone) || !s.Known(self) {
		t.Fatal("a vanished spawn was not swept")
	}
}

// The scripts BROWSER and PATH point at run the agent binary's open-url mode with the URL.
func TestWrapEnvAndScripts(t *testing.T) {
	dir := shortDir(t)
	record := filepath.Join(dir, "args")
	fake := filepath.Join(dir, "fake-outpost-host")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > "+record+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, _ := startService(t, fake)
	env := s.WrapEnv(func() []string { return []string{"PATH=/usr/bin:/bin", "HOME=/h"} })()
	if hostenv.Get(env, "BROWSER") != s.BrowserPath() || hostenv.Get(env, EnvSocket) != s.SocketPath() ||
		!strings.HasPrefix(hostenv.Get(env, "PATH"), s.BinDir()+":") {
		t.Fatalf("env %v", env)
	}
	for _, c := range []struct{ name, source string }{{"outpost-browser", SourceBrowser}, {"xdg-open", SourceXdgOpen}} {
		cmd := exec.Command(c.name, "https://example.com/a?b=c d")
		cmd.Env = env
		if c.name == "outpost-browser" {
			cmd = exec.Command(hostenv.Get(env, "BROWSER"), "https://example.com/a?b=c d")
		} else {
			cmd.Path = hostenv.LookPath(env, "xdg-open")
		}
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", c.name, err, out)
		}
		data, _ := os.ReadFile(record)
		if want := "open-url\n--source\n" + c.source + "\nhttps://example.com/a?b=c d\n"; string(data) != want {
			t.Fatalf("%s ran with %q, want %q", c.name, data, want)
		}
	}
}

func listen(t *testing.T, handler http.HandlerFunc) (int, func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Host+" "+r.URL.RequestURI())
		mu.Unlock()
		handler(w, r)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

func announce(t *testing.T, s *Service, port int) {
	t.Helper()
	token := spawnedSelf(t, s, "claude:abc")
	if _, err := s.Accept(Request{URL: fmt.Sprintf("https://example.com/authorize?redirect_uri=http://localhost:%d/cb&state=x", port),
		Token: token}, os.Getpid()); err != nil {
		t.Fatal(err)
	}
}

func TestLoopbackGetReplaysToAnnouncedPort(t *testing.T) {
	port, requests := listen(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "Signed in. You can close this tab.")
	})
	s, _ := startService(t, "/bin/false")
	announce(t, s, port)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	res, err := s.LoopbackGet(nil, &wire.HTTPLoopbackGetParams{Port: int64(port), PathAndQuery: "/cb?code=SECRET123&state=x"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != 200 || res.Body != "Signed in. You can close this tab." || res.Address != "127.0.0.1" {
		t.Fatalf("result %+v", res)
	}
	if got := requests(); len(got) != 1 || got[0] != fmt.Sprintf("localhost:%d /cb?code=SECRET123&state=x", port) {
		t.Fatalf("server saw %v", got)
	}
	// A 2xx uses the port up: a second replay is refused.
	if _, err := s.LoopbackGet(nil, &wire.HTTPLoopbackGetParams{Port: int64(port), PathAndQuery: "/cb?code=again"}); !isCode(err, wire.CodeNotFound) {
		t.Fatalf("second replay: %v", err)
	}
	if strings.Contains(logs.String(), "SECRET123") || strings.Contains(logs.String(), "again") {
		t.Fatalf("the code reached the log: %s", logs.String())
	}
}

func TestLoopbackGetRestrictions(t *testing.T) {
	port, requests := listen(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/steal", http.StatusFound)
	})
	other, _ := listen(t, func(http.ResponseWriter, *http.Request) {})
	now := time.Now()
	s, _ := startService(t, "/bin/false")
	s.Now = func() time.Time { return now }
	announce(t, s, port)

	// Not announced.
	if _, err := s.LoopbackGet(nil, &wire.HTTPLoopbackGetParams{Port: int64(other), PathAndQuery: "/cb"}); !isCode(err, wire.CodeNotFound) {
		t.Fatalf("unannounced port: %v", err)
	}
	// Anything but an origin-form path.
	for _, bad := range []string{"", "cb", "//evil.example/x", "http://evil.example/", "/cb#frag", "/cb\r\nHost: x", "/a b", `/a\b`} {
		if _, err := s.LoopbackGet(nil, &wire.HTTPLoopbackGetParams{Port: int64(port), PathAndQuery: bad}); !isCode(err, wire.CodeBadParams) {
			t.Fatalf("path %q: %v", bad, err)
		}
	}
	if _, err := s.LoopbackGet(nil, &wire.HTTPLoopbackGetParams{Port: 70000, PathAndQuery: "/"}); !isCode(err, wire.CodeBadParams) {
		t.Fatalf("port out of range: %v", err)
	}
	if len(requests()) != 0 {
		t.Fatalf("a refused replay reached the server: %v", requests())
	}
	// A redirect is answered, not followed.
	res, err := s.LoopbackGet(nil, &wire.HTTPLoopbackGetParams{Port: int64(port), PathAndQuery: "/cb?code=x"})
	if err != nil || res.Status != http.StatusFound {
		t.Fatalf("redirect: %+v %v", res, err)
	}
	// Expired after the window.
	announce(t, s, port)
	now = now.Add(Window + time.Second)
	if _, err := s.LoopbackGet(nil, &wire.HTTPLoopbackGetParams{Port: int64(port), PathAndQuery: "/cb"}); !isCode(err, wire.CodeNotFound) {
		t.Fatalf("expired: %v", err)
	}
}

func TestLoopbackGetNothingListening(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	s, _ := startService(t, "/bin/false")
	announce(t, s, port)
	_, err := s.LoopbackGet(nil, &wire.HTTPLoopbackGetParams{Port: int64(port), PathAndQuery: "/cb?code=SECRET"})
	if !isCode(err, wire.CodeAgentError) || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("closed port: %v", err)
	}
	// Still announced: the CLI may not be listening yet.
	if _, ok := s.announced(port); !ok {
		t.Fatal("a failed replay used the port up")
	}
}

// Without a redirect_uri there is no callback, even for an authorize request from a process
// that listens on a loopback port: only the URL itself names where a replay may go.
func TestNoRedirectIsNoCallback(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	n := &notified{}
	s := &Service{Notify: n.notify}
	token := spawnedSelf(t, s, "claude:abc")
	for _, u := range []string{
		"https://example.com/oauth/authorize?client_id=cli&response_type=code",
		"https://example.com/login/device?user_code=SHAPE-TEST",
		"https://github.com/login/device",
		"https://example.com/docs/getting-started",
	} {
		if _, err := s.Accept(Request{URL: u, Token: token}, os.Getpid()); err != nil {
			t.Fatal(err)
		}
		got := n.last(t)
		if got.RedirectPort != nil || got.RedirectHost != nil || got.RedirectPath != nil {
			t.Fatalf("%s: classified as a callback on port %d", u, wire.Val(got.RedirectPort, 0))
		}
	}
	if _, ok := s.announced(port); ok {
		t.Fatal("the opener's listener was announced for replays")
	}
	// A device page whose URL names a loopback redirect_uri is still that callback.
	if _, err := s.Accept(Request{URL: "https://example.com/device?redirect_uri=http://localhost:4100/cb", Token: token}, os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if wire.Val(n.last(t).RedirectPort, 0) != 4100 {
		t.Fatalf("redirect_uri lost: %+v", n.last(t))
	}
}

// A replay reaches only the delivered link's callback path, not anything else the CLI's server
// answers on that port.
func TestLoopbackGetOnlyToTheCallbackPath(t *testing.T) {
	port, requests := listen(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	s, _ := startService(t, "/bin/false")
	announce(t, s, port)
	for _, other := range []string{"/", "/admin?x=1", "/cb/../admin", "/cbx?code=1", "/CB?code=1"} {
		if _, err := s.LoopbackGet(nil, &wire.HTTPLoopbackGetParams{Port: int64(port), PathAndQuery: other}); !isCode(err, wire.CodeBadParams) {
			t.Fatalf("path %q: %v", other, err)
		}
	}
	if len(requests()) != 0 {
		t.Fatalf("a refused replay reached the server: %v", requests())
	}
	if res, err := s.LoopbackGet(nil, &wire.HTTPLoopbackGetParams{Port: int64(port), PathAndQuery: "/cb?code=1"}); err != nil || res.Status != 200 {
		t.Fatalf("the callback: %+v %v", res, err)
	}
}

// A link that was never delivered opens no replay.
func TestUndeliveredLinkAnnouncesNothing(t *testing.T) {
	s, _ := startService(t, "/bin/false")
	token := spawnedSelf(t, s, "claude:abc")
	s.Notify = func(string, any) error { return errors.New("down") }
	if _, err := s.Accept(Request{URL: "https://example.com/authorize?redirect_uri=http://localhost:4567/cb", Token: token}, os.Getpid()); err == nil {
		t.Fatal("an undelivered link was accepted")
	}
	if _, ok := s.announced(4567); ok {
		t.Fatal("an undelivered link announced its port")
	}
}

func contains(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func isCode(err error, code int) bool {
	var we *wire.Error
	return errors.As(err, &we) && we.Code == code
}
