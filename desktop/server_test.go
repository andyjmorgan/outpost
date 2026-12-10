package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
)

type fakeShell struct {
	mu     sync.Mutex
	navs   []string
	opened []string

	window     windowState
	allowed    bool
	asked      int
	waiting    []int
	notices    []notice
	withdrawn  []string
	notifyFail error
	saveTo     string
	saveAsked  []string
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

func (f *fakeShell) SaveFile(name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saveAsked = append(f.saveAsked, name)
	return f.saveTo, nil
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
	return nil
}

const (
	testOrigin = "http://127.0.0.1:47615"
	testIssuer = "https://auth.example/realms/outpost"
	testKey    = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// fromWindow is what a request from the app's own window carries.
var fromWindow = map[string]string{"X-Outpost-Desktop": "1", "Origin": testOrigin, "Cookie": keyCookie + "=" + testKey}

// goodConfig is what the Outpost server says about sign-in when all is well.
func goodConfig() map[string]any {
	return map[string]any{
		"dev":                   false,
		"issuer":                testIssuer,
		"clientId":              "outpost",
		"authorizationEndpoint": testIssuer + "/protocol/openid-connect/auth",
		"endSessionEndpoint":    testIssuer + "/protocol/openid-connect/logout",
	}
}

// newTest starts a fake Outpost server and the app's loopback server in front of it.
func newTest(t *testing.T) (*server, *fakeShell, *[]*http.Request) {
	return newTestWith(t, goodConfig())
}

// newTestWith is newTest with an Outpost server that says cfg about sign-in.
func newTestWith(t *testing.T, cfg map[string]any) (*server, *fakeShell, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	var mu sync.Mutex
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Clone(r.Context()))
		mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/config":
			_ = json.NewEncoder(w).Encode(cfg)
			return
		case "/api/v1/page":
			// A server that tries to run a page of its own in the app's origin.
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Security-Policy", "default-src *")
			w.Header().Add("Set-Cookie", keyCookie+"=theirs; Path=/")
			w.Header().Add("Set-Cookie", "other=1")
			_, _ = io.WriteString(w, "<script>alert(1)</script>")
			return
		}
		_, _ = io.WriteString(w, "upstream "+r.URL.Path)
	}))
	t.Cleanup(up.Close)
	u, _ := url.Parse(up.URL)
	issuer, _ := url.Parse(testIssuer)
	web := fstest.MapFS{
		"index.html":        {Data: []byte("<!doctype html><html><head><title>Outpost</title></head></html>")},
		"assets/app-1.js":   {Data: []byte("console.log(1)")},
		"brand/outpost.svg": {Data: []byte("<svg/>")},
	}
	sh := &fakeShell{}
	s, err := newServer(testOrigin, u, issuer, testKey, web, sh, func() desktopSelf { return desktopSelf{Version: "test", Host: &localHost{DeviceID: "dev_1"}} })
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
	if w := do(s, "POST", "/api/v2/ws-ticket", nil, map[string]string{"Origin": "https://evil.example"}); w.Code != http.StatusForbidden {
		t.Fatalf("other origin: %d", w.Code)
	}
	if len(*seen) != 0 {
		t.Fatalf("refused requests reached the server: %d", len(*seen))
	}
}

func TestPassesServerPathsThrough(t *testing.T) {
	s, _, seen := newTest(t)
	w := do(s, "POST", "/api/v2/ws-ticket", strings.NewReader("{}"), map[string]string{"Origin": testOrigin, "Referer": testOrigin + "/x"})
	if w.Code != 200 || w.Body.String() != "upstream /api/v2/ws-ticket" {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
	r := (*seen)[len(*seen)-1]
	up := s.upstream.Scheme + "://" + s.upstream.Host
	if r.Header.Get("Origin") != up || r.Host != s.upstream.Host || r.Header.Get("Referer") != "" {
		t.Fatalf("forwarded as origin %q host %q referer %q", r.Header.Get("Origin"), r.Host, r.Header.Get("Referer"))
	}
	for _, p := range []string{"/install.sh", "/install.ps1", "/download/outpost-host-linux-amd64"} {
		if w := do(s, "GET", p, nil, nil); w.Body.String() != "upstream "+p {
			t.Fatalf("%s: %q", p, w.Body.String())
		}
	}
}

// What the Outpost server answers is served from the app's own origin, so as a page it must
// get to do nothing there, and it must set no cookies.
func TestPassedAnswersCannotActAsPages(t *testing.T) {
	s, _, _ := newTest(t)
	for _, p := range []string{"/api/v1/page", "/api/v1/hosts", "/install.sh", "/install.ps1", "/download/x"} {
		h := do(s, "GET", p, nil, nil).Header()
		if got := h.Values("Content-Security-Policy"); len(got) != 1 || got[0] != "sandbox; default-src 'none'; frame-ancestors 'none'" {
			t.Errorf("%s: content policy %q", p, got)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff", p)
		}
		if c := h.Values("Set-Cookie"); len(c) != 0 {
			t.Errorf("%s: set cookies %q", p, c)
		}
	}
}

// Cookies belong to 127.0.0.1 whatever the port, so the window's are not the Outpost server's
// to see: not another local program's, and not the launch key.
func TestCookiesAreNotPassedOn(t *testing.T) {
	s, _, seen := newTest(t)
	do(s, "GET", "/api/v1/hosts", nil, map[string]string{"Origin": testOrigin, "Authorization": "Bearer t",
		"Cookie": keyCookie + "=" + testKey + "; other-app=secret"})
	r := (*seen)[len(*seen)-1]
	if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "Bearer t" {
		t.Fatalf("forwarded cookie %q, authorization %q", r.Header.Get("Cookie"), r.Header.Get("Authorization"))
	}
}

// The window gets the launch key in its first address and keeps it as a cookie.
func TestTheWindowEntersWithTheLaunchKey(t *testing.T) {
	s, _, _ := newTest(t)
	for _, target := range []string{enterPath, enterPath + "?key=", enterPath + "?key=" + strings.Repeat("0", len(testKey))} {
		if w := do(s, "GET", target, nil, nil); w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 {
			t.Fatalf("%s: %d %v", target, w.Code, w.Result().Cookies())
		}
	}
	u, err := url.Parse(s.entryURL())
	if err != nil || u.Scheme+"://"+u.Host != testOrigin {
		t.Fatalf("entry address %q: %v", s.entryURL(), err)
	}
	if w := do(s, "POST", u.RequestURI(), nil, nil); w.Code != http.StatusForbidden {
		t.Fatalf("POST: %d", w.Code)
	}
	w := do(s, "GET", u.RequestURI(), nil, nil)
	cookies := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" || len(cookies) != 1 {
		t.Fatalf("%d to %q, cookies %v", w.Code, w.Header().Get("Location"), cookies)
	}
	if c := cookies[0]; c.Name != keyCookie || c.Value != testKey || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/desktop/" {
		t.Fatalf("cookie %+v", c)
	}
	// The cookie it set is the one the app's paths ask for.
	if w := do(s, "GET", "/desktop/self", nil, map[string]string{"X-Outpost-Desktop": "1", "Cookie": cookies[0].Name + "=" + cookies[0].Value}); w.Code != 200 {
		t.Fatalf("with the cookie: %d", w.Code)
	}
}

// The header stops a web page; the launch key stops another program on the computer, which
// can send any header it likes.
func TestDesktopPathsNeedHeaderAndLaunchKey(t *testing.T) {
	s, sh, _ := newTest(t)
	cookie := keyCookie + "=" + testKey
	for name, headers := range map[string]map[string]string{
		"nothing":       nil,
		"no header":     {"Cookie": cookie},
		"no key":        {"X-Outpost-Desktop": "1"},
		"another key":   {"X-Outpost-Desktop": "1", "Cookie": keyCookie + "=" + strings.Repeat("0", len(testKey))},
		"an empty key":  {"X-Outpost-Desktop": "1", "Cookie": keyCookie + "="},
		"another name":  {"X-Outpost-Desktop": "1", "Cookie": "other=" + testKey},
		"key in header": {"X-Outpost-Desktop": "1", "Authorization": "Bearer " + testKey},
	} {
		if w := do(s, "GET", "/desktop/self", nil, headers); w.Code != http.StatusForbidden {
			t.Errorf("self with %s: %d", name, w.Code)
		}
		body := `{"url":"` + testIssuer + `/protocol/openid-connect/auth"}`
		if w := do(s, "POST", "/desktop/open", strings.NewReader(body), headers); w.Code != http.StatusForbidden {
			t.Errorf("open with %s: %d", name, w.Code)
		}
	}
	if len(sh.opened) != 0 {
		t.Fatalf("opened %v", sh.opened)
	}
	w := do(s, "GET", "/desktop/self", nil, map[string]string{"X-Outpost-Desktop": "1", "Cookie": cookie})
	var self desktopSelf
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &self) != nil || self.Host == nil || self.Host.DeviceID != "dev_1" {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
	// The Outpost server's own address, for the install command: not this loopback one.
	if want := s.upstream.Scheme + "://" + s.upstream.Host; self.ControlPlane != want {
		t.Fatalf("control plane %q, want %q", self.ControlPlane, want)
	}
}

func openURL(s *server, u string) int {
	body, _ := json.Marshal(map[string]string{"url": u})
	return do(s, "POST", "/desktop/open", strings.NewReader(string(body)), fromWindow).Code
}

func TestOpensOnlyTheIdentityProvider(t *testing.T) {
	s, sh, seen := newTest(t)
	if c := openURL(s, testIssuer+"/protocol/openid-connect/auth?client_id=outpost"); c != http.StatusNoContent {
		t.Fatalf("identity provider: %d", c)
	}
	for _, u := range []string{"https://evil.example/", "http://auth.example/x", "file:///etc/passwd", "https://user@auth.example/",
		"https://auth.example.evil.example/", "https://auth.example:8443/", "https:auth.example/x", "not a url"} {
		if c := openURL(s, u); c == http.StatusNoContent {
			t.Fatalf("%s was opened", u)
		}
	}
	if len(sh.opened) != 1 {
		t.Fatalf("opened %v", sh.opened)
	}
	// It is the identity provider built into the app, so the Outpost server is not asked.
	if len(*seen) != 0 {
		t.Fatalf("asked the server %d times", len(*seen))
	}
}

// The Outpost server does not get to say who the identity provider is.
func TestOpensNoIdentityProviderTheServerNames(t *testing.T) {
	cfg := goodConfig()
	cfg["issuer"] = "https://evil.example/realms/outpost"
	cfg["authorizationEndpoint"] = "https://evil.example/realms/outpost/protocol/openid-connect/auth"
	cfg["endSessionEndpoint"] = "https://evil.example/realms/outpost/protocol/openid-connect/logout"
	s, sh, _ := newTestWith(t, cfg)
	if c := openURL(s, "https://evil.example/realms/outpost/protocol/openid-connect/auth?state=x"); c != http.StatusForbidden {
		t.Fatalf("the server's identity provider: %d", c)
	}
	if len(sh.opened) != 0 {
		t.Fatalf("opened %v", sh.opened)
	}
}

// The address handed to the operating system's opener is written out afresh, so nothing in it
// can end an argument or start another on a command line.
func TestOpensAnAddressWrittenOutAfresh(t *testing.T) {
	s, sh, _ := newTest(t)
	c := openURL(s, "HTTPS://AUTH.example/realms/outpost/protocol/openid-connect/a\"b c/auth?client_id=out post&x=\"quoted\" & more&redirect_uri=http://127.0.0.1:47615/desktop/callback#frag ment")
	if c != http.StatusNoContent || len(sh.opened) != 1 {
		t.Fatalf("%d %v", c, sh.opened)
	}
	got := sh.opened[0]
	if strings.ContainsAny(got, "\" '<>^|#") || !strings.HasPrefix(got, "https://auth.example/realms/outpost/protocol/openid-connect/a%22b%20c/auth?") {
		t.Fatalf("opened %q", got)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("client_id") != "out post" || q.Get("x") != `"quoted" ` || q.Get("redirect_uri") != "http://127.0.0.1:47615/desktop/callback" {
		t.Fatalf("query %v", q)
	}
	if c := openURL(s, testIssuer+"/protocol/openid-connect/auth?a=%zz"); c != http.StatusBadRequest || len(sh.opened) != 1 {
		t.Fatalf("a broken query: %d %v", c, sh.opened)
	}
}

func openLinkURL(s *server, u string) int {
	body, _ := json.Marshal(map[string]string{"url": u})
	return do(s, "POST", "/desktop/open-link", strings.NewReader(string(body)), fromWindow).Code
}

// A link in the window opens in the system browser, written out afresh, and starts no sign-in.
func TestOpensALinkInTheSystemBrowser(t *testing.T) {
	s, sh, _ := newTest(t)
	if c := openLinkURL(s, "https://GitHub.com/login/oauth/authorize?client_id=abc&state=s1&redirect_uri=http%3A%2F%2Flocalhost%3A41999%2Fcallback"); c != http.StatusNoContent {
		t.Fatalf("a sign-in page: %d", c)
	}
	if c := openLinkURL(s, "https://github.com/o/r/blob/main/a \"b\".go#L10-L12"); c != http.StatusNoContent {
		t.Fatalf("a page with a fragment: %d", c)
	}
	for _, u := range []string{"file:///etc/passwd", "javascript:alert(1)", "https://user@github.com/", "https:github.com/x", "mailto:a@b.example", "not a url", "https:///x"} {
		if c := openLinkURL(s, u); c == http.StatusNoContent {
			t.Fatalf("%s was opened", u)
		}
	}
	// Its own escaping and a query that is not a form's are kept.
	if c := openLinkURL(s, "https://example.com/items/a%2Fb?q=one;two&x=\"y z\"#/r/a%2Fb"); c != http.StatusNoContent {
		t.Fatalf("an escaped page: %d", c)
	}
	if len(sh.opened) != 3 {
		t.Fatalf("opened %v", sh.opened)
	}
	if got := sh.opened[0]; !strings.HasPrefix(got, "https://github.com/login/oauth/authorize?") || !strings.Contains(got, "redirect_uri=http%3A%2F%2Flocalhost%3A41999%2Fcallback") {
		t.Fatalf("opened %q", got)
	}
	if got := sh.opened[1]; strings.ContainsAny(got, "\" '<>^|") || !strings.HasSuffix(got, "#L10-L12") {
		t.Fatalf("opened %q", got)
	}
	if got, want := sh.opened[2], "https://example.com/items/a%2Fb?q=one;two&x=%22y%20z%22#/r/a%2Fb"; got != want {
		t.Fatalf("opened %q, want %q", got, want)
	}
	// Only the identity provider's pages bring a sign-in back to the window.
	if s.finishSignIn("s1") {
		t.Fatal("a link started a sign-in")
	}
	if c := do(s, "POST", "/desktop/open-link", strings.NewReader(`{"url":"https://github.com/"}`), map[string]string{"Origin": testOrigin}).Code; c != http.StatusForbidden {
		t.Fatalf("without the key: %d", c)
	}
}

func TestCallbackHandsTheAnswerToTheWindow(t *testing.T) {
	s, sh, _ := newTest(t)
	if c := openURL(s, testIssuer+"/protocol/openid-connect/auth?client_id=outpost&state=abc"); c != http.StatusNoContent {
		t.Fatalf("starting a sign-in: %d", c)
	}
	w := do(s, "GET", "/desktop/callback?state=abc&code=xyz&session_state=1", nil, nil)
	if w.Code != 200 || len(sh.navs) != 1 || sh.navs[0] != "/auth/callback?state=abc&code=xyz&session_state=1" {
		t.Fatalf("%d %v", w.Code, sh.navs)
	}
	if !strings.Contains(w.Body.String(), "signed in") {
		t.Fatalf("page: %q", w.Body.String())
	}
	// An answer is handed on once: the same one again gets the same page and nothing else.
	again := do(s, "GET", "/desktop/callback?state=abc&code=xyz&session_state=1", nil, nil)
	if again.Code != 200 || again.Body.String() != w.Body.String() || len(sh.navs) != 1 {
		t.Fatalf("a second time: %d %v", again.Code, sh.navs)
	}
	if w := do(s, "GET", "/desktop/callback?foo=1", nil, nil); w.Code != http.StatusBadRequest || len(sh.navs) != 1 {
		t.Fatalf("not an answer: %d %v", w.Code, sh.navs)
	}
}

// Any web page can send a browser to /desktop/callback. Unless the app started that sign-in,
// the window stays where it is.
func TestAForgedCallbackLeavesTheWindowAlone(t *testing.T) {
	s, sh, _ := newTest(t)
	// Signing out opens the identity provider too, with no state: that starts no sign-in.
	if c := openURL(s, testIssuer+"/protocol/openid-connect/logout?client_id=outpost"); c != http.StatusNoContent {
		t.Fatalf("sign-out: %d", c)
	}
	// Nor does a sign-in the app refused to open.
	if c := openURL(s, "https://evil.example/auth?state=theirs"); c == http.StatusNoContent {
		t.Fatal("opened another site")
	}
	for _, target := range []string{"/desktop/callback?state=x&code=y", "/desktop/callback?state=theirs&code=y", "/desktop/callback?state=x&error=access_denied"} {
		for range 3 {
			w := do(s, "GET", target, nil, nil)
			if w.Code != 200 || !strings.Contains(w.Body.String(), "Outpost") || len(sh.navs) != 0 {
				t.Fatalf("%s: %d, window sent to %v", target, w.Code, sh.navs)
			}
		}
	}
	// A sign-in that took too long is forgotten.
	if c := openURL(s, testIssuer+"/protocol/openid-connect/auth?state=slow"); c != http.StatusNoContent {
		t.Fatalf("starting a sign-in: %d", c)
	}
	s.mu.Lock()
	s.signIns["slow"] = time.Now().Add(-signInTime - time.Second)
	s.mu.Unlock()
	if do(s, "GET", "/desktop/callback?state=slow&code=y", nil, nil); len(sh.navs) != 0 {
		t.Fatalf("a late answer reached the window: %v", sh.navs)
	}
}

// Only so many sign-ins are remembered: the newest ones.
func TestSignInsUnderWayAreBounded(t *testing.T) {
	s, sh, _ := newTest(t)
	for i := range maxSignIns + 5 {
		s.startSignIn("state-" + strconv.Itoa(i))
		s.mu.Lock()
		// Each a moment after the last, as they would be.
		for st := range s.signIns {
			s.signIns[st] = s.signIns[st].Add(-time.Millisecond)
		}
		n := len(s.signIns)
		s.mu.Unlock()
		if n > maxSignIns {
			t.Fatalf("%d sign-ins remembered", n)
		}
	}
	do(s, "GET", "/desktop/callback?state=state-0&code=y", nil, nil)
	do(s, "GET", "/desktop/callback?state=state-"+strconv.Itoa(maxSignIns+4)+"&code=y", nil, nil)
	if len(sh.navs) != 1 || !strings.Contains(sh.navs[0], "state-"+strconv.Itoa(maxSignIns+4)) {
		t.Fatalf("window sent to %v", sh.navs)
	}
}

// The client is told where to sign in only when that is the identity provider the app was
// built for.
func TestSignInConfigMustNameTheBuiltInIdentityProvider(t *testing.T) {
	s, _, _ := newTest(t)
	w := do(s, "GET", "/api/v1/config", nil, nil)
	var got map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
	for k, v := range goodConfig() {
		if got[k] != v {
			t.Errorf("%s: %v, want %v", k, got[k], v)
		}
	}
	if len(got) != len(goodConfig()) {
		t.Errorf("config %v", got)
	}
	if w := do(s, "POST", "/api/v1/config", nil, nil); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", w.Code)
	}

	for name, change := range map[string]func(map[string]any){
		"no sign-in":           func(c map[string]any) { c["dev"] = true },
		"another issuer":       func(c map[string]any) { c["issuer"] = "https://evil.example/realms/outpost" },
		"another realm":        func(c map[string]any) { c["issuer"] = "https://auth.example/realms/other" },
		"no issuer":            func(c map[string]any) { delete(c, "issuer") },
		"sign-in elsewhere":    func(c map[string]any) { c["authorizationEndpoint"] = "https://evil.example/auth" },
		"sign-in over http":    func(c map[string]any) { c["authorizationEndpoint"] = "http://auth.example/realms/outpost/auth" },
		"sign-in on a port":    func(c map[string]any) { c["authorizationEndpoint"] = "https://auth.example:444/auth" },
		"sign-in with a user":  func(c map[string]any) { c["authorizationEndpoint"] = "https://auth.example@evil.example/auth" },
		"no sign-in page":      func(c map[string]any) { delete(c, "authorizationEndpoint") },
		"sign-out elsewhere":   func(c map[string]any) { c["endSessionEndpoint"] = "https://evil.example/logout" },
		"sign-out as a script": func(c map[string]any) { c["endSessionEndpoint"] = "javascript:alert(1)" },
	} {
		cfg := goodConfig()
		change(cfg)
		s, _, _ := newTestWith(t, cfg)
		if w := do(s, "GET", "/api/v1/config", nil, nil); w.Code != http.StatusBadGateway || strings.Contains(w.Body.String(), "evil.example") {
			t.Errorf("%s: %d %q", name, w.Code, w.Body.String())
		}
	}
	// A build made for another server takes "no sign-in" from it (`outpost --dev`), and nothing
	// else it would not take from the real one.
	s, _, _ = newTestWith(t, map[string]any{"dev": true, "issuer": "https://evil.example/realms/outpost"})
	s.devServer = true
	if w := do(s, "GET", "/api/v1/config", nil, nil); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"dev":true}` {
		t.Errorf("a test build with no sign-in: %d %q", w.Code, w.Body.String())
	}
	other := goodConfig()
	other["issuer"] = "https://evil.example/realms/outpost"
	other["authorizationEndpoint"] = "https://evil.example/realms/outpost/protocol/openid-connect/auth"
	s, _, _ = newTestWith(t, other)
	s.devServer = true
	if w := do(s, "GET", "/api/v1/config", nil, nil); w.Code != http.StatusBadGateway {
		t.Errorf("a test build with another identity provider: %d", w.Code)
	}
	// An identity provider with no sign-out page is still one.
	cfg := goodConfig()
	delete(cfg, "endSessionEndpoint")
	s, _, _ = newTestWith(t, cfg)
	if w := do(s, "GET", "/api/v1/config", nil, nil); w.Code != 200 {
		t.Errorf("no sign-out page: %d", w.Code)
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
	issuer, _ := url.Parse(testIssuer)
	s, err := newServer("", u, issuer, testKey, fstest.MapFS{}, &fakeShell{}, readSelf)
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(s)
	defer front.Close()
	s.origin = front.URL

	ctx := t.Context()
	c, _, err := websocket.Dial(ctx, strings.Replace(front.URL, "http", "ws", 1)+"/api/v2/clients/connect", &websocket.DialOptions{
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

// The system browser comes back here after signing out. The page closes its own tab, and the
// content policy lets that one script run and nothing else.
func TestSignedOutClosesTheTab(t *testing.T) {
	s, sh, _ := newTest(t)
	w := do(s, "GET", "/desktop/signed-out", nil, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "signed out") || !strings.Contains(w.Body.String(), "<script>"+closeScript+"</script>") {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
	if p := w.Header().Get("Content-Security-Policy"); !strings.Contains(p, "script-src "+closeScriptHash) || !strings.HasSuffix(p, "; script-src "+closeScriptHash) {
		t.Fatalf("policy: %q", p)
	}
	if len(sh.navs) != 0 {
		t.Fatalf("the window moved: %v", sh.navs)
	}
	if w := do(s, "POST", "/desktop/signed-out", nil, nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", w.Code)
	}
	// The sign-in page runs no script at all.
	if p := do(s, "GET", "/desktop/callback?state=x&code=y", nil, nil).Header().Get("Content-Security-Policy"); strings.Contains(p, "script-src") {
		t.Fatalf("callback policy: %q", p)
	}
}
