package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/webapp"
)

// shell is what the server needs from the desktop window around it.
type shell interface {
	// Navigate loads a path of the server's own origin in the app's window and brings it forward.
	Navigate(path string)
	// OpenExternal opens a URL in the system browser.
	OpenExternal(url string) error
	// Window is the window's state, and the person's at the computer, now.
	Window() windowState
	// AllowNotifications asks the system for leave to show notifications, where it wants
	// asking, and reports whether the app has it.
	AllowNotifications() bool
	// Notify shows a system notification. A click on it brings the window to its path.
	Notify(n notice) error
	// Withdraw takes a notification back.
	Withdraw(id string)
	// Attention marks the tray icon while waiting sessions need the person, and clears it at 0.
	Attention(waiting int)
	// SaveFile asks where to save a file, suggesting name, and returns the path chosen, or ""
	// when the person cancelled.
	SaveFile(name string) (string, error)
}

const (
	// enterPath is the first address the window loads. It trades the launch key in the address
	// for a cookie and sends the window on to the client.
	enterPath = "/desktop/enter"
	// signedOutPath is where the system browser comes back to after signing out.
	signedOutPath = "/desktop/signed-out"
	// keyCookie carries the launch key. It is scoped to the app's own paths, so the window
	// never sends it on a request that is passed through to the Outpost server.
	keyCookie = "outpost-desktop"
	// passedPolicy is the content policy of every answer passed through from the Outpost
	// server. Loaded as a page, such an answer runs no script and has no origin.
	passedPolicy = "sandbox; default-src 'none'; frame-ancestors 'none'"
)

// server is the app's loopback web server. The window loads the web client from it, and it
// passes the Outpost server's paths through, so the client runs exactly as it does on
// dash.agentoutpost.app: same-origin requests, the same sockets, the same content policy.
//
// The origin is fixed (see loopbackPort) because the web view keeps this client's state under
// it: the browser key every machine has pinned, and the sign-in. A new port would be a new
// browser.
//
// Anything else on this computer can reach a loopback port, so:
//   - Requests must name this origin in Host. That stops DNS rebinding, where a web page
//     elsewhere resolves its own name to 127.0.0.1 and reads the answers as same-origin.
//   - A request carrying an Origin must carry this one. Browsers send Origin on every
//     cross-origin request and every socket, so a page elsewhere cannot use the pass-through.
//     It would have no sign-in to use anyway: that lives in the window's storage.
//   - The app's own paths (/desktop/…) also need the X-Outpost-Desktop header, which a page
//     elsewhere cannot set without a preflight this server never answers. Four cannot ask
//     for it: /desktop/callback and /desktop/signed-out, which the system browser is sent to,
//     /desktop/enter, which the window is, and /desktop/host, a socket.
//   - Those checks stop a browser, not a program: anything on the computer can send any header.
//     So the app's own paths also need the launch key, a random value made at each start that
//     only the window holds, as a cookie (see enter). All but the two that are how a browser
//     or the window first arrives: /desktop/callback and /desktop/enter.
//   - The Outpost server's answers are passed through with a content policy that lets them
//     do nothing as a page, and without cookies either way (see newServer).
type server struct {
	origin   string       // http://127.0.0.1:<port>
	upstream *url.URL     // the Outpost server
	issuer   *url.URL     // the identity provider the app signs in with
	key      string       // the launch key
	client   http.Handler // the built web client, its page marked as the desktop app's
	shell    shell
	self     func() desktopSelf
	proxy    *httputil.ReverseProxy
	http     *http.Client
	hub      *hub // what the app tells the page as it happens (events.go)
	// devServer says the app was built to work with another Outpost server than the real one
	// (main.go, controlPlane). Only then may that server ask for no sign-in at all.
	devServer bool
	// setup installs the host agent on this computer when the page asks (hostinstall.go).
	setup *hostInstall

	mu sync.Mutex
	// signIns is the state of each sign-in the app sent the system browser to, and when.
	// /desktop/callback hands an answer to the window only for one of these, once.
	signIns map[string]time.Time
}

const (
	// signInTime is how long a sign-in in the system browser may take.
	signInTime = 10 * time.Minute
	// maxSignIns is how many sign-ins can be under way at once. The oldest gives way.
	maxSignIns = 16
)

// newKey makes a launch key.
func newKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func newServer(origin string, upstream, issuer *url.URL, key string, web fs.FS, sh shell, self func() desktopSelf) (*server, error) {
	if key == "" {
		return nil, errors.New("no launch key")
	}
	if issuer == nil || issuer.Scheme != "https" || issuer.Host == "" {
		return nil, errors.New("the identity provider must be an https address")
	}
	s := &server{origin: origin, upstream: upstream, issuer: issuer, key: key, client: webapp.HandlerFS(web, markIndex), shell: sh, self: self,
		http: &http.Client{Timeout: 10 * time.Second}, hub: newHub(), signIns: map[string]time.Time{}}
	s.setup = newHostInstall(upstream.Scheme+"://"+upstream.Host, s.fetchHostBinary, runHostCommand, sh.OpenExternal)
	s.proxy = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(upstream)
			r.Out.Host = upstream.Host
			// The server checks a socket's Origin against its own address, as it does for the
			// web client on dash.agentoutpost.app. This server has already checked it is ours.
			if r.In.Header.Get("Origin") != "" {
				r.Out.Header.Set("Origin", upstream.Scheme+"://"+upstream.Host)
			}
			r.Out.Header.Del("Referer")
			// A cookie belongs to a host, whatever the port. The window would send the Outpost
			// server the cookies of every other program serving on 127.0.0.1, and the launch key.
			r.Out.Header.Del("Cookie")
		},
		// What the Outpost server answers is served from this origin, where the client keeps
		// its keys. The client only ever reads these answers with fetch and over sockets, so
		// as a page they get to do nothing, and they set no cookies here.
		ModifyResponse: func(res *http.Response) error {
			res.Header.Set("Content-Security-Policy", passedPolicy)
			res.Header.Set("X-Content-Type-Options", "nosniff")
			res.Header.Del("Set-Cookie")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "Outpost could not be reached: "+err.Error(), http.StatusBadGateway)
		},
	}
	return s, nil
}

// markIndex adds the marker web/src/desktop.ts looks for.
func markIndex(index []byte) []byte {
	return bytes.Replace(index, []byte("<head>"), []byte(`<head><meta name="outpost-desktop" content="1">`), 1)
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if "http://"+r.Host != s.origin {
		http.Error(w, "wrong host", http.StatusMisdirectedRequest)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != s.origin {
		http.Error(w, "wrong origin", http.StatusForbidden)
		return
	}
	switch p := r.URL.Path; {
	case p == "/desktop/callback":
		s.callback(w, r)
	case p == signedOutPath:
		signedOut(w, r)
	case p == enterPath:
		s.enter(w, r)
	case p == "/desktop/host":
		s.hostBridge(w, r)
	case strings.HasPrefix(p, "/desktop/"):
		if r.Header.Get("X-Outpost-Desktop") != "1" || !s.hasKey(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		switch p {
		case "/desktop/self":
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			self := s.self()
			self.ControlPlane = s.upstream.Scheme + "://" + s.upstream.Host
			writeJSON(w, self)
		case "/desktop/open":
			s.open(w, r)
		case "/desktop/open-link":
			s.openLink(w, r)
		case "/desktop/window":
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			writeJSON(w, s.shell.Window())
		case "/desktop/events":
			s.events(w, r)
		case "/desktop/notifications":
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			writeJSON(w, map[string]bool{"allowed": s.shell.AllowNotifications()})
		case "/desktop/notify":
			s.notify(w, r)
		case "/desktop/attention":
			s.attention(w, r)
		case "/desktop/save":
			s.save(w, r)
		case "/desktop/local-host":
			s.localHost(w, r)
		default:
			http.NotFound(w, r)
		}
	case p == "/api/v1/config":
		s.config(w, r)
	case webapp.ServerPath(p):
		s.proxy.ServeHTTP(w, r)
	default:
		s.client.ServeHTTP(w, r)
	}
}

// entryURL is the address the window loads first.
func (s *server) entryURL() string {
	return s.origin + enterPath + "?key=" + url.QueryEscape(s.key)
}

// enter is where the window starts. The app gives its window the launch key in the first
// address it loads. This keeps it as a cookie that scripts cannot read and that is only sent
// from this origin's own pages, and sends the window on to the client, so the key is in no
// address the page can see.
func (s *server) enter(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("key")), []byte(s.key)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: keyCookie, Value: s.key, Path: "/desktop/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// hasKey reports whether the request comes from the app's window: it carries the launch key.
func (s *server) hasKey(r *http.Request) bool {
	for _, c := range r.CookiesNamed(keyCookie) {
		if subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.key)) == 1 {
			return true
		}
	}
	return false
}

// attention takes the page's count of sessions waiting on the person, for the tray icon.
// localHost is the window's view of installing the host on this computer. The page chooses an
// action. The binary, the enrol command and the verification address all come from the app.
func (s *server) localHost(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, s.setup.status())
	case http.MethodPost:
		var body struct {
			Action string `json:"action"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		switch body.Action {
		case "install":
			writeJSON(w, s.setup.start("install"))
		case "start":
			writeJSON(w, s.setup.start("start"))
		case "cancel":
			writeJSON(w, s.setup.cancel())
		case "open":
			if err := s.setup.openBrowser(); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "bad request", http.StatusBadRequest)
		}
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *server) attention(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Waiting *int `json:"waiting"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body) != nil || body.Waiting == nil ||
		*body.Waiting < 0 || *body.Waiting > maxWaiting {
		http.Error(w, "waiting must be a count of sessions", http.StatusBadRequest)
		return
	}
	s.shell.Attention(*body.Waiting)
	w.WriteHeader(http.StatusNoContent)
}

// maxSave is the largest file the page may save through the app: the apps move files of at
// most 64 MiB (web/src/outpost/fileTransfer.ts).
const maxSave = 64 << 20

// save writes a file the page downloaded from a machine to where the person chooses
// (POST ?name=, the bytes as the body). The web view saves no downloads of its own on macOS.
// The answer is {"saved": false} when they cancelled.
func (s *server) save(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := saveName(r.URL.Query().Get("name"))
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSave))
	if err != nil {
		http.Error(w, "the file is too large or did not arrive", http.StatusRequestEntityTooLarge)
		return
	}
	path, err := s.shell.SaveFile(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if path == "" {
		writeJSON(w, map[string]bool{"saved": false})
		return
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"saved": true})
}

// saveName is the name to suggest: the last part of what the page sent, never a path.
func saveName(name string) string {
	name = strings.TrimSpace(name[strings.LastIndexAny(name, `/\`)+1:])
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"|?*`, r) {
			return '-'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "download"
	}
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// notify shows a system notification for the page (POST), or takes one back (DELETE ?id=).
// The page decides when: for a session that needs the person, while they are at the computer
// and not in Outpost. A click can only lead to a path of the client itself.
func (s *server) notify(w http.ResponseWriter, r *http.Request) {
	plain := func(v string, max int) bool {
		return utf8.ValidString(v) && utf8.RuneCountInString(v) <= max && !strings.ContainsFunc(v, unicode.IsControl)
	}
	switch r.Method {
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		if id == "" || !plain(id, 200) {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		s.shell.Withdraw(id)
		w.WriteHeader(http.StatusNoContent)
	case http.MethodPost:
		var n notice
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&n) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		n.Title, n.Body = strings.TrimSpace(n.Title), strings.TrimSpace(n.Body)
		if n.ID == "" || !plain(n.ID, 200) || n.Title == "" || !plain(n.Title, 200) || !plain(n.Body, 300) || !localPath(n.Path) {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		switch err := s.shell.Notify(n); {
		case errors.Is(err, errNoNotifications):
			http.Error(w, err.Error(), http.StatusForbidden)
		case err != nil:
			http.Error(w, "the notification could not be shown: "+err.Error(), http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// callback is where the identity provider sends the system browser after sign-in. The answer
// belongs to the window, which started the sign-in and holds its state, so it is handed on to
// the window's /auth/callback and the browser tab is told to close.
//
// Any web page can send a browser here, so the window is only touched for a sign-in the app
// itself sent the system browser to, and only once. Anything else gets the same page and
// nothing happens.
func (s *server) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if r.Method != http.MethodGet || q.Get("state") == "" || (q.Get("code") == "" && q.Get("error") == "") {
		http.Error(w, "not a sign-in answer", http.StatusBadRequest)
		return
	}
	if s.finishSignIn(q.Get("state")) {
		s.shell.Navigate("/auth/callback?" + r.URL.RawQuery)
	}
	msg := "You're signed in. You can close this tab and go back to Outpost."
	if q.Get("error") != "" {
		msg = "Signing in didn't finish. Go back to Outpost to try again."
	}
	browserPage(w, msg, false)
}

// signedOut is where the identity provider sends the system browser after signing out. It
// carries nothing and does nothing but close the tab, which a browser allows for a tab the
// app opened that has gone nowhere else.
func signedOut(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	browserPage(w, "You're signed out. You can close this tab.", true)
}

const closeScript = `window.close()`

// closeScriptHash lets closeScript, and nothing else, run under the page's content policy.
var closeScriptHash = func() string {
	sum := sha256.Sum256([]byte(closeScript))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

// browserPage answers the system browser with a line of text, and closes the tab if asked.
func browserPage(w http.ResponseWriter, msg string, closeTab bool) {
	policy, script := "default-src 'none'; style-src 'unsafe-inline'", ""
	if closeTab {
		policy += "; script-src " + closeScriptHash
		script = "<script>" + closeScript + "</script>"
	}
	h := w.Header()
	h.Set("Content-Security-Policy", policy)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html><meta charset="utf-8"><title>Outpost</title>`+
		`<style>body{font:16px system-ui,sans-serif;display:grid;place-items:center;height:90vh;margin:0;color:#172033;background:#FAFAF9}</style>`+
		`<p>`+html.EscapeString(msg)+`</p>`+script)
}

// startSignIn notes a sign-in the system browser was sent to, by the state it will come back with.
func (s *server) startSignIn(state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	oldest := ""
	for st, at := range s.signIns {
		if now.Sub(at) > signInTime {
			delete(s.signIns, st)
		} else if oldest == "" || at.Before(s.signIns[oldest]) {
			oldest = st
		}
	}
	if len(s.signIns) >= maxSignIns {
		delete(s.signIns, oldest)
	}
	s.signIns[state] = now
}

// finishSignIn reports whether the app started a sign-in with this state that has not come
// back yet, and forgets it.
func (s *server) finishSignIn(state string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.signIns[state]
	delete(s.signIns, state)
	return ok && time.Since(at) <= signInTime
}

// atIssuer parses an address and reports whether it is a page of the identity provider: https,
// on the issuer's host, with no user name in it.
func (s *server) atIssuer(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || !strings.EqualFold(u.Host, s.issuer.Host) {
		return nil, false
	}
	return u, true
}

// open sends the system browser to the identity provider, for sign-in and sign-out: only an
// address opened here can bring a sign-in back to the window. The identity provider is the one
// built into the app, whatever the Outpost server says. Other pages go through openLink.
func (s *server) open(w http.ResponseWriter, r *http.Request) {
	raw, ok := addressToOpen(w, r)
	if !ok {
		return
	}
	u, ok := s.atIssuer(raw)
	if !ok {
		http.Error(w, "only the identity provider may be opened", http.StatusForbidden)
		return
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// The address goes to the operating system's opener (on Windows, a command line), so it
	// is written out afresh from its parts: nothing in it arrives as the page spelled it.
	clean := url.URL{Scheme: "https", Host: s.issuer.Host, Path: u.Path, RawQuery: query.Encode()}
	if !s.openExternal(w, clean.String()) {
		return
	}
	if state := query.Get("state"); state != "" {
		s.startSignIn(state)
	}
	w.WriteHeader(http.StatusNoContent)
}

// openLink sends the system browser to a web page a link in the window points at: a tool
// server's sign-in, a pull request. The web view drops links that open a new window, so the
// client sends them here. Like open, the address is written out afresh from its parts.
func (s *server) openLink(w http.ResponseWriter, r *http.Request) {
	raw, ok := addressToOpen(w, r)
	if !ok {
		return
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Opaque != "" {
		http.Error(w, "only a web page may be opened", http.StatusForbidden)
		return
	}
	// The page's own escaping is kept (a%2Fb is not a/b, and a query need not be a form's), and
	// anything else that could end an argument on a command line is escaped as well.
	clean := u.Scheme + "://" + strings.ToLower(u.Host) + escapeRest(u.EscapedPath())
	if u.RawQuery != "" {
		clean += "?" + escapeRest(u.RawQuery)
	}
	if u.Fragment != "" {
		clean += "#" + escapeRest(u.EscapedFragment())
	}
	if !s.openExternal(w, clean) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// addressToOpen is the address a request to open or openLink names, as the page sent it. It has
// answered, and says false, for a request that is not a POST of {"url": "..."}.
func addressToOpen(w http.ResponseWriter, r *http.Request) (string, bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return "", false
	}
	var body struct {
		URL string `json:"url"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return "", false
	}
	return body.URL, true
}

// openExternal sends the system browser to an address that open or openLink wrote out. It has
// answered, and says false, when the browser did not open.
func (s *server) openExternal(w http.ResponseWriter, address string) bool {
	if err := s.shell.OpenExternal(address); err != nil {
		http.Error(w, "the browser could not be opened: "+err.Error(), http.StatusInternalServerError)
		return false
	}
	return true
}

// escapeRest percent-encodes what is left unescaped in part of an address that a command line
// could split on or quote with: spaces, quotes, control characters, and anything not ASCII.
// What is already escaped stays as it is.
func escapeRest(part string) string {
	var b strings.Builder
	for i := 0; i < len(part); i++ {
		c := part[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte("\"'<>\\^`{|}", c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// signInConfig is what the Outpost server's /api/v1/config says (internal/server, PublicConfig).
type signInConfig struct {
	Dev                   bool   `json:"dev"`
	Issuer                string `json:"issuer,omitempty"`
	ClientID              string `json:"clientId,omitempty"`
	AuthorizationEndpoint string `json:"authorizationEndpoint,omitempty"`
	EndSessionEndpoint    string `json:"endSessionEndpoint,omitempty"`
}

// config answers /api/v1/config, which tells the client where to sign in. The addresses are
// the identity provider's own, found by the Outpost server, so they are still asked of it. But
// the app is built for one identity provider, and an answer that names another, or no sign-in
// at all, is refused, not passed on. A test build, made for another server, takes "no sign-in"
// from it: that is what `outpost --dev` says.
func (s *server) config(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cfg, err := s.signInConfig(r.Context())
	if err != nil {
		http.Error(w, "Outpost's sign-in could not be read: "+err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, cfg)
}

func (s *server) signInConfig(ctx context.Context) (*signInConfig, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.upstream.JoinPath("/api/v1/config").String(), nil)
	if err != nil {
		return nil, err
	}
	res, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("the server answered " + res.Status)
	}
	var cfg signInConfig
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&cfg); err != nil {
		return nil, err
	}
	if cfg.Dev {
		if !s.devServer {
			return nil, errors.New("the server asks for no sign-in")
		}
		return &signInConfig{Dev: true}, nil
	}
	if strings.TrimSuffix(cfg.Issuer, "/") != strings.TrimSuffix(s.issuer.String(), "/") {
		return nil, errors.New("the server names an identity provider this app does not use")
	}
	if _, ok := s.atIssuer(cfg.AuthorizationEndpoint); !ok {
		return nil, errors.New("the server's sign-in page is not the identity provider's")
	}
	if cfg.EndSessionEndpoint != "" {
		if _, ok := s.atIssuer(cfg.EndSessionEndpoint); !ok {
			return nil, errors.New("the server's sign-out page is not the identity provider's")
		}
	}
	return &cfg, nil
}
