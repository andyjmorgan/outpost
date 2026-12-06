package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/coder/websocket"
)

type fakeShell struct {
	mu       sync.Mutex
	navs     []string
	opened   []string
	openFail error

	window     windowState
	allowed    bool
	asked      int
	waiting    []int
	notices    []notice
	withdrawn  []string
	notifyFail error
}

func (f *fakeShell) Window() windowState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.window
}

func (f *fakeShell) AllowNotifications() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	return f.allowed
}

func (f *fakeShell) Notify(n notice) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.notifyFail != nil {
		return f.notifyFail
	}
	f.notices = append(f.notices, n)
	return nil
}

func (f *fakeShell) Withdraw(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.withdrawn = append(f.withdrawn, id)
}

func (f *fakeShell) Attention(waiting int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waiting = append(f.waiting, waiting)
}

func (f *fakeShell) Navigate(p string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.navs = append(f.navs, p)
}

func (f *fakeShell) OpenExternal(u string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, u)
	return f.openFail
}

const testOrigin = "http://127.0.0.1:47615"

// newTest starts a fake Outpost server and the app's loopback server in front of it.
func newTest(t *testing.T) (*server, *fakeShell, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	var mu sync.Mutex
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Clone(r.Context()))
		mu.Unlock()
		if r.URL.Path == "/api/v1/config" {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"authorizationEndpoint": "https://auth.example/realms/outpost/protocol/openid-connect/auth",
				"endSessionEndpoint":    "https://auth.example/realms/outpost/protocol/openid-connect/logout",
			})
			return
		}
		_, _ = io.WriteString(w, "upstream "+r.URL.Path)
	}))
	t.Cleanup(up.Close)
	u, _ := url.Parse(up.URL)
	web := fstest.MapFS{
		"index.html":        {Data: []byte("<!doctype html><html><head><title>Outpost</title></head></html>")},
		"assets/app-1.js":   {Data: []byte("console.log(1)")},
		"brand/outpost.svg": {Data: []byte("<svg/>")},
	}
	sh := &fakeShell{}
	s, err := newServer(testOrigin, u, web, sh, func() desktopSelf { return desktopSelf{Version: "test", Host: &localHost{DeviceID: "dev_1"}} })
	if err != nil {
		t.Fatal(err)
	}
	return s, sh, &seen
}

func do(s *server, method, target string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, body)
	r.Host = "127.0.0.1:47615"
	for k, v := range headers {
		if k == "Host" {
			r.Host = v
			continue
		}
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestServesClientMarkedAsDesktop(t *testing.T) {
	s, _, _ := newTest(t)
	for _, p := range []string{"/", "/sessions/abc", "/auth/callback?code=x"} {
		w := do(s, "GET", p, nil, nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `<meta name="outpost-desktop" content="1">`) {
			t.Fatalf("%s: %d %q", p, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "connect-src 'self'") {
			t.Fatalf("%s: no content policy", p)
		}
	}
	if w := do(s, "GET", "/assets/app-1.js", nil, nil); w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d %v", w.Code, w.Header())
	}
	if w := do(s, "GET", "/assets/gone.js", nil, nil); w.Code != 404 {
		t.Fatalf("missing asset: %d", w.Code)
	}
}

func TestRefusesOtherHostsAndOrigins(t *testing.T) {
	s, _, seen := newTest(t)
	// DNS rebinding: a page elsewhere whose name now points here.
	if w := do(s, "GET", "/api/v1/hosts", nil, map[string]string{"Host": "evil.example:47615"}); w.Code != http.StatusMisdirectedRequest {
		t.Fatalf("other host: %d", w.Code)
	}
	if w := do(s, "GET", "/", nil, map[string]string{"Host": "localhost:47615"}); w.Code != http.StatusMisdirectedRequest {
		t.Fatalf("localhost: %d", w.Code)
	}
	// A page elsewhere using the pass-through.
	if w := do(s, "POST", "/api/v1/ws-ticket", nil, map[string]string{"Origin": "https://evil.example"}); w.Code != http.StatusForbidden {
		t.Fatalf("other origin: %d", w.Code)
	}
	if len(*seen) != 0 {
		t.Fatalf("refused requests reached the server: %d", len(*seen))
	}
}

func TestPassesServerPathsThrough(t *testing.T) {
	s, _, seen := newTest(t)
	w := do(s, "POST", "/api/v1/ws-ticket", strings.NewReader("{}"), map[string]string{"Origin": testOrigin, "Referer": testOrigin + "/x"})
	if w.Code != 200 || w.Body.String() != "upstream /api/v1/ws-ticket" {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
	r := (*seen)[len(*seen)-1]
	up := s.upstream.Scheme + "://" + s.upstream.Host
	if r.Header.Get("Origin") != up || r.Host != s.upstream.Host || r.Header.Get("Referer") != "" {
		t.Fatalf("forwarded as origin %q host %q referer %q", r.Header.Get("Origin"), r.Host, r.Header.Get("Referer"))
	}
	for _, p := range []string{"/install.sh", "/download/outpost-host-linux-amd64"} {
		if w := do(s, "GET", p, nil, nil); w.Body.String() != "upstream "+p {
			t.Fatalf("%s: %q", p, w.Body.String())
		}
	}
}

func TestDesktopPathsNeedHeader(t *testing.T) {
	s, _, _ := newTest(t)
	if w := do(s, "GET", "/desktop/self", nil, nil); w.Code != http.StatusForbidden {
		t.Fatalf("without header: %d", w.Code)
	}
	w := do(s, "GET", "/desktop/self", nil, map[string]string{"X-Outpost-Desktop": "1"})
	var self desktopSelf
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &self) != nil || self.Host == nil || self.Host.DeviceID != "dev_1" {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
}

func TestOpensOnlyTheIdentityProvider(t *testing.T) {
	s, sh, _ := newTest(t)
	open := func(u string) int {
		body, _ := json.Marshal(map[string]string{"url": u})
		return do(s, "POST", "/desktop/open", strings.NewReader(string(body)), map[string]string{"X-Outpost-Desktop": "1", "Origin": testOrigin}).Code
	}
	if c := open("https://auth.example/realms/outpost/protocol/openid-connect/auth?client_id=outpost"); c != http.StatusNoContent {
		t.Fatalf("identity provider: %d", c)
	}
	for _, u := range []string{"https://evil.example/", "http://auth.example/x", "file:///etc/passwd", "https://user@auth.example/", "not a url"} {
		if c := open(u); c == http.StatusNoContent {
			t.Fatalf("%s was opened", u)
		}
	}
	if len(sh.opened) != 1 {
		t.Fatalf("opened %v", sh.opened)
	}
}

func TestCallbackHandsTheAnswerToTheWindow(t *testing.T) {
	s, sh, _ := newTest(t)
	w := do(s, "GET", "/desktop/callback?state=abc&code=xyz&session_state=1", nil, nil)
	if w.Code != 200 || len(sh.navs) != 1 || sh.navs[0] != "/auth/callback?state=abc&code=xyz&session_state=1" {
		t.Fatalf("%d %v", w.Code, sh.navs)
	}
	if !strings.Contains(w.Body.String(), "signed in") {
		t.Fatalf("page: %q", w.Body.String())
	}
	if w := do(s, "GET", "/desktop/callback?foo=1", nil, nil); w.Code != http.StatusBadRequest || len(sh.navs) != 1 {
		t.Fatalf("not an answer: %d %v", w.Code, sh.navs)
	}
}

// The server checks a socket's Origin against its own address (coder/websocket does by
// default), so the pass-through must present the server's own origin.
func TestPassesSocketsThrough(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, msg, err := c.Read(r.Context())
		if err == nil {
			_ = c.Write(r.Context(), websocket.MessageText, append([]byte("echo "), msg...))
		}
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	s, err := newServer("", u, fstest.MapFS{}, &fakeShell{}, readSelf)
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(s)
	defer front.Close()
	s.origin = front.URL

	ctx := t.Context()
	c, _, err := websocket.Dial(ctx, strings.Replace(front.URL, "http", "ws", 1)+"/api/v1/clients/connect", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {front.URL}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte("hi")); err != nil {
		t.Fatal(err)
	}
	_, msg, err := c.Read(ctx)
	if err != nil || string(msg) != "echo hi" {
		t.Fatalf("%q %v", msg, err)
	}
}
