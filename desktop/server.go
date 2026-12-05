package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/webapp"
)

// shell is what the server needs from the desktop window around it.
type shell interface {
	// Navigate loads a path of the server's own origin in the app's window and brings it forward.
	Navigate(path string)
	// OpenExternal opens a URL in the system browser.
	OpenExternal(url string) error
}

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
//     elsewhere cannot set without a preflight this server never answers.
type server struct {
	origin   string // http://127.0.0.1:<port>
	upstream *url.URL
	web      fs.FS
	index    []byte // index.html, marked as the desktop app's
	shell    shell
	self     func() desktopSelf
	proxy    *httputil.ReverseProxy
	client   *http.Client

	mu         sync.Mutex
	allowedIdP map[string]bool // hosts /desktop/open may send the system browser to
}

func newServer(origin string, upstream *url.URL, web fs.FS, sh shell, self func() desktopSelf) (*server, error) {
	index, err := fs.ReadFile(web, "index.html")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	s := &server{origin: origin, upstream: upstream, web: web, index: markIndex(index), shell: sh, self: self,
		client: &http.Client{Timeout: 10 * time.Second}}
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
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "Outpost could not be reached: "+err.Error(), http.StatusBadGateway)
		},
	}
	return s, nil
}

// markIndex adds the marker web/src/desktop.ts looks for.
func markIndex(index []byte) []byte {
	if index == nil {
		return nil
	}
	return bytes.Replace(index, []byte("<head>"), []byte(`<head><meta name="outpost-desktop" content="1">`), 1)
}

// passThrough reports whether the Outpost server answers this path, as the tunnel in front of
// dash.agentoutpost.app decides (docs/web-deploy.md, web/vite.config.ts).
func passThrough(p string) bool {
	return strings.HasPrefix(p, "/api/") || p == "/install.sh" || strings.HasPrefix(p, "/download/")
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
	case strings.HasPrefix(p, "/desktop/"):
		if r.Header.Get("X-Outpost-Desktop") != "1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		switch p {
		case "/desktop/self":
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(s.self())
		case "/desktop/open":
			s.open(w, r)
		default:
			http.NotFound(w, r)
		}
	case passThrough(p):
		s.proxy.ServeHTTP(w, r)
	default:
		s.static(w, r)
	}
}

// static serves the built web client from the app, and index.html for the client's own routes.
func (s *server) static(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	webapp.SecurityHeaders(h)
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name != "" && name != "index.html" {
		if info, err := fs.Stat(s.web, name); err == nil && !info.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.ServeFileFS(w, r, s.web, name)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
	}
	if s.index == nil {
		http.Error(w, "this build of the app has no web client: run `npm run build` in web/ and build again", http.StatusNotFound)
		return
	}
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(s.index)
}

// callback is where the identity provider sends the system browser after sign-in. The answer
// belongs to the window, which started the sign-in and holds its state, so it is handed on to
// the window's /auth/callback and the browser tab is told to close. A forged callback gets
// nowhere: the window refuses a state it did not make.
func (s *server) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if r.Method != http.MethodGet || q.Get("state") == "" || (q.Get("code") == "" && q.Get("error") == "") {
		http.Error(w, "not a sign-in answer", http.StatusBadRequest)
		return
	}
	s.shell.Navigate("/auth/callback?" + r.URL.RawQuery)
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "text/html; charset=utf-8")
	msg := "You're signed in. You can close this tab and go back to Outpost."
	if q.Get("error") != "" {
		msg = "Signing in didn't finish. Go back to Outpost to try again."
	}
	_, _ = io.WriteString(w, `<!doctype html><meta charset="utf-8"><title>Outpost</title>`+
		`<style>body{font:16px system-ui,sans-serif;display:grid;place-items:center;height:90vh;margin:0;color:#172033;background:#FAFAF9}</style>`+
		`<p>`+html.EscapeString(msg)+`</p>`)
}

// open sends the system browser to the identity provider, for sign-in and sign-out. Nothing
// else: a script in the window must not be able to open arbitrary pages outside it.
func (s *server) open(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	u, err := url.Parse(body.URL)
	if err != nil || u.Scheme != "https" || u.User != nil {
		http.Error(w, "not an https address", http.StatusBadRequest)
		return
	}
	allowed, err := s.identityProviders(r.Context())
	if err != nil {
		http.Error(w, "Outpost could not be reached: "+err.Error(), http.StatusBadGateway)
		return
	}
	if !allowed[u.Host] {
		http.Error(w, "only the identity provider may be opened", http.StatusForbidden)
		return
	}
	if err := s.shell.OpenExternal(u.String()); err != nil {
		http.Error(w, "the browser could not be opened: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// identityProviders is the hosts of the sign-in and sign-out pages the Outpost server names in
// /api/v1/config, read once.
func (s *server) identityProviders(ctx context.Context) (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.allowedIdP != nil {
		return s.allowedIdP, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.upstream.JoinPath("/api/v1/config").String(), nil)
	if err != nil {
		return nil, err
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("the server answered " + res.Status)
	}
	var cfg struct {
		AuthorizationEndpoint string `json:"authorizationEndpoint"`
		EndSessionEndpoint    string `json:"endSessionEndpoint"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&cfg); err != nil {
		return nil, err
	}
	hosts := map[string]bool{}
	for _, e := range []string{cfg.AuthorizationEndpoint, cfg.EndSessionEndpoint} {
		if u, err := url.Parse(e); err == nil && u.Scheme == "https" && u.Host != "" {
			hosts[u.Host] = true
		}
	}
	if len(hosts) == 0 {
		return nil, errors.New("the server names no identity provider")
	}
	s.allowedIdP = hosts
	return hosts, nil
}
