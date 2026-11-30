// Package openurl catches the URLs that processes the agent spawned try to open in a browser
// (login links: `codex login`, `gh auth login`, `claude`, `gcloud auth login`), and replays the
// login callback to the waiting CLI on the machine.
//
// The agent sets BROWSER, and puts an xdg-open first on PATH, for its children: both are small
// scripts in <Dir>/bin that run `outpost-host open-url`, which sends the URL over a unix socket
// (<Dir>/open-url.sock, in a 0700 directory) to the running agent.
//
// Only a process the agent spawned may open a link. Each spawn gets its own random token
// (EnvToken), and the agent accepts a URL only when the kernel-reported caller (SO_PEERCRED, or
// LOCAL_PEERPID on macOS) descends from a spawned process it still tracks and the presented token
// is that spawn's. The session the link is attributed to comes from the agent's own records for
// that spawn, never from the caller. The agent then reads the URL's redirect_uri, remembers its
// loopback port for Window, and sends host.openUrl up the device socket. http.loopbackGet then GETs http://127.0.0.1:PORT/… for the control plane, only to a
// port announced that way, so the browser's failed localhost page can be pasted back from any
// device (docs/host-agent.md, "Login links").
//
// The callback's query holds a one-time code: nothing here logs it or keeps it.
package openurl

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// EnvSocket is the agent's open-url socket, in every child's environment.
const EnvSocket = "OUTPOST_HOST_OPENURL_SOCKET"

// Sources: how the URL reached the helper.
const (
	SourceBrowser = "BROWSER"
	SourceXdgOpen = "xdg-open"
)

// Limits.
const (
	// Window is how long a link's loopback port accepts a replay.
	Window = 10 * time.Minute
	// MaxURL bounds a URL the helper sends and a path a replay asks for.
	MaxURL = 8192
	// BodySnippet is how much of the CLI server's answer a replay returns.
	BodySnippet = 512
	// ReplayTimeout bounds one replay.
	ReplayTimeout = 10 * time.Second
)

// Request is one line on the socket, from the helper. Who sent it is the kernel's answer, not a
// field here.
type Request struct {
	URL    string `json:"url"`
	Source string `json:"source"`
	// Token is the spawn's EnvToken.
	Token string `json:"token"`
}

// Reply is the agent's answer line.
type Reply struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type announced struct {
	host  string
	until time.Time
}

// Service is the agent's end: the socket, the announced ports and http.loopbackGet.
type Service struct {
	// Dir holds bin/ (the BROWSER and xdg-open scripts) and the socket (default
	// the agent's state directory, under open-url).
	Dir string
	// Binary is the agent's executable, which the scripts run as `open-url`.
	Binary string
	// Notify sends a notification on the current device socket (an error when there is none).
	Notify func(method string, params any) error
	// Now is the clock (tests).
	Now func() time.Time
	// Listeners finds the loopback ports the given processes listen on (default: Linux /proc).
	Listeners func(pids []int) []int
	// Parent reads a process's parent pid and start time (default: the kernel's; tests fake trees).
	Parent func(pid int) (int, uint64, error)
	// Peer reads the connecting process's pid (default: the kernel's; tests fake it).
	Peer func(c net.Conn) (int, error)

	mu      sync.Mutex
	ports   map[int]announced
	ln      net.Listener
	byToken map[string]*spawn
	byPID   map[int]*spawn
}

// SocketPath is the open-url socket.
func (s *Service) SocketPath() string { return filepath.Join(s.Dir, "open-url.sock") }

// BinDir holds the scripts.
func (s *Service) BinDir() string { return filepath.Join(s.Dir, "bin") }

// BrowserPath is what BROWSER names.
func (s *Service) BrowserPath() string { return filepath.Join(s.BinDir(), "outpost-browser") }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Start writes the scripts and listens on the socket.
func (s *Service) Start() error {
	if err := os.MkdirAll(s.BinDir(), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(s.Dir, 0o700); err != nil {
		return err
	}
	for name, source := range map[string]string{"outpost-browser": SourceBrowser, "xdg-open": SourceXdgOpen} {
		script := fmt.Sprintf("#!/bin/sh\n# Written by outpost-host: sends the URL to the room instead of opening a browser.\nexec %s open-url --source %s \"$@\"\n",
			shellQuote(s.Binary), source)
		path := filepath.Join(s.BinDir(), name)
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, []byte(script), 0o700); err != nil {
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
	}
	sock := s.SocketPath()
	_ = os.Remove(sock) // a stale socket from an earlier run
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		ln.Close()
		return err
	}
	s.ln = ln
	go s.serve(ln)
	return nil
}

// Close stops listening.
func (s *Service) Close() {
	if s.ln != nil {
		s.ln.Close()
		_ = os.Remove(s.SocketPath())
	}
}

func shellQuote(v string) string { return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'" }

// WrapEnv adds BROWSER, the xdg-open shim and the socket to every child's environment.
func (s *Service) WrapEnv(base func() []string) func() []string {
	return func() []string {
		env := base()
		path := s.BinDir()
		if p := hostenv.Get(env, "PATH"); p != "" {
			path += string(os.PathListSeparator) + p
		}
		return hostenv.Merge(env, map[string]*string{
			"BROWSER": wire.Ptr(s.BrowserPath()),
			"PATH":    &path,
			EnvSocket: wire.Ptr(s.SocketPath()),
		})
	}
}

// Register adds http.loopbackGet to r.
func (s *Service) Register(r *rpc.Router) {
	r.Handle(wire.MethodHttpLoopbackGet, rpc.Typed(s.LoopbackGet), false)
}

func (s *Service) serve(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go s.handle(c)
	}
}

func (s *Service) handle(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(c, MaxURL+4096)).ReadBytes('\n')
	reply := Reply{OK: true}
	var req Request
	peer, perr := s.peer(c)
	if perr != nil {
		peer = 0
	}
	if err != nil && !errors.Is(err, io.EOF) {
		reply = Reply{Error: "reading the request: " + err.Error()}
	} else if err := json.Unmarshal(line, &req); err != nil {
		reply = Reply{Error: "the request is not JSON"}
	} else if _, err := s.Accept(req, peer); err != nil {
		reply = Reply{Error: err.Error()}
	}
	data, _ := json.Marshal(reply)
	_, _ = c.Write(append(data, '\n'))
}

func (s *Service) peer(c net.Conn) (int, error) {
	if s.Peer != nil {
		return s.Peer(c)
	}
	return peerPID(c)
}

// Accept checks the caller (peer: its kernel-reported pid) and its URL, remembers the URL's
// loopback callback port and sends host.openUrl attributed to the caller's spawn.
func (s *Service) Accept(req Request, peer int) (wire.HostOpenURLParams, error) {
	if len(req.URL) > MaxURL {
		return wire.HostOpenURLParams{}, errors.New("the URL is too long")
	}
	u, err := url.Parse(strings.TrimSpace(req.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return wire.HostOpenURLParams{}, errors.New("only http and https URLs are sent to the room")
	}
	hint, chain, err := s.Verify(peer, req.Token)
	if err != nil {
		// Never the query (nor the token): the host and path only.
		log.Printf("open-url: refused a link to %s%s from pid %d: %v", u.Host, u.EscapedPath(), peer, err)
		return wire.HostOpenURLParams{}, err
	}
	source := req.Source
	if source != SourceXdgOpen {
		source = SourceBrowser
	}
	params := wire.HostOpenURLParams{ID: wire.NewUUID(), URL: u.String(), Source: source,
		At: s.now().UTC().Format(time.RFC3339Nano)}
	if hint != "" {
		params.SessionHint = wire.Ptr(hint)
	}
	if host, port, path, ok := ParseRedirect(u); ok {
		params.RedirectHost, params.RedirectPort, params.RedirectPath = &host, wire.Ptr(int64(port)), &path
	} else if !hasRedirect(u) && !IsDeviceCodePage(u) && LooksLikeAuthorize(u) {
		// An authorize request without a redirect_uri: the CLI's own loopback listener names the
		// port, when there is exactly one. Never for a device-code page (nothing is called back).
		listeners := s.Listeners
		if listeners == nil {
			listeners = LoopbackListeners
		}
		if ports := listeners(chain); len(ports) == 1 {
			params.RedirectHost, params.RedirectPort = wire.Ptr("localhost"), wire.Ptr(int64(ports[0]))
		}
	}
	if params.RedirectPort != nil {
		s.mu.Lock()
		if s.ports == nil {
			s.ports = map[int]announced{}
		}
		s.ports[int(*params.RedirectPort)] = announced{host: *params.RedirectHost, until: s.now().Add(Window)}
		s.mu.Unlock()
	}
	if s.Notify == nil {
		return params, errors.New("the agent is not connected to the control plane")
	}
	if err := s.Notify(wire.MethodHostOpenUrl, params); err != nil {
		return params, fmt.Errorf("the agent is not connected to the control plane: %w", err)
	}
	// The authorize URL carries no secret (the code comes back on the callback), but keep the log
	// to its host anyway.
	log.Printf("open-url: %s link to %s from %s (callback port %d)", source, u.Host, wire.Val(params.SessionHint, "an unknown process"),
		wire.Val(params.RedirectPort, 0))
	return params, nil
}

func hasRedirect(u *url.URL) bool { return u.Query().Get("redirect_uri") != "" }

// IsDeviceCodePage: a device-code page (a user_code in the query, or a path ending /device,
// /activate or /device/code). The control plane classifies the same way (LoginLinks.IsDeviceCodePage).
func IsDeviceCodePage(u *url.URL) bool {
	q := u.Query()
	if q.Get("user_code") != "" || q.Get("userCode") != "" {
		return true
	}
	p := strings.ToLower(strings.TrimRight(u.Path, "/"))
	return strings.HasSuffix(p, "/device") || strings.HasSuffix(p, "/activate") || strings.HasSuffix(p, "/device/code")
}

// LooksLikeAuthorize: an OAuth authorize request (response_type or client_id in the query, or an
// /authorize or /oauth path), the only kind whose callback port the listener fallback may name.
func LooksLikeAuthorize(u *url.URL) bool {
	q := u.Query()
	if q.Get("response_type") != "" || q.Get("client_id") != "" {
		return true
	}
	p := strings.ToLower(u.Path)
	return strings.Contains(p, "authorize") || strings.Contains(p, "/oauth")
}

// ParseRedirect reads a login URL's redirect_uri: its host, port and path when it is an http
// callback on a loopback host with an explicit port.
func ParseRedirect(u *url.URL) (host string, port int, path string, ok bool) {
	raw := u.Query().Get("redirect_uri")
	if raw == "" {
		return "", 0, "", false
	}
	r, err := url.Parse(raw)
	if err != nil || r.Scheme != "http" {
		return "", 0, "", false
	}
	host = r.Hostname()
	if !IsLoopbackHost(host) {
		return "", 0, "", false
	}
	port, err = strconv.Atoi(r.Port())
	if err != nil || port < 1 || port > 65535 {
		return "", 0, "", false
	}
	path = r.EscapedPath()
	if path == "" {
		path = "/"
	}
	return host, port, path, true
}

// IsLoopbackHost: localhost, or a loopback address.
func IsLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// Announced reports whether port accepts a replay now.
func (s *Service) announced(port int) (announced, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.ports[port]
	if ok && s.now().After(a.until) {
		delete(s.ports, port)
		return announced{}, false
	}
	return a, ok
}

func (s *Service) useUp(port int) {
	s.mu.Lock()
	delete(s.ports, port)
	s.mu.Unlock()
}

// CheckPath refuses anything but an origin-form path and query: it must start with a single /,
// carry no fragment, control characters, spaces or backslashes.
func CheckPath(p string) error {
	switch {
	case p == "" || p[0] != '/':
		return errors.New("pathAndQuery must start with /")
	case strings.HasPrefix(p, "//"):
		return errors.New("pathAndQuery must not name a host")
	case len(p) > MaxURL:
		return errors.New("pathAndQuery is too long")
	case strings.ContainsAny(p, "#\\ "):
		return errors.New("pathAndQuery must not contain a fragment, a backslash or a space")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return errors.New("pathAndQuery must not contain control characters")
		}
	}
	return nil
}

// LoopbackGet answers http.loopbackGet.
func (s *Service) LoopbackGet(c *rpc.Call, p *wire.HTTPLoopbackGetParams) (wire.HTTPLoopbackGetResult, error) {
	port := int(p.Port)
	if port < 1 || port > 65535 {
		return wire.HTTPLoopbackGetResult{}, wire.Errorf(wire.CodeBadParams, "port must be between 1 and 65535")
	}
	if err := CheckPath(p.PathAndQuery); err != nil {
		return wire.HTTPLoopbackGetResult{}, wire.Errorf(wire.CodeBadParams, "%v", err)
	}
	a, ok := s.announced(port)
	if !ok {
		return wire.HTTPLoopbackGetResult{}, wire.Errorf(wire.CodeNotFound,
			"no login link named port %d in the last %d minutes", port, int(Window.Minutes()))
	}
	ctx := context.Background()
	if c != nil && c.Ctx != nil {
		ctx = c.Ctx
	}
	ctx, cancel := context.WithTimeout(ctx, ReplayTimeout)
	defer cancel()
	var lastErr error
	for _, addr := range []string{"127.0.0.1", "::1"} {
		res, err := replay(ctx, addr, port, a.host, p.PathAndQuery)
		if err != nil {
			lastErr = err
			continue
		}
		if res.Status >= 200 && res.Status < 400 {
			s.useUp(port)
		}
		return res, nil
	}
	// Never the error text of a request whose URL holds the code: name the port only.
	log.Printf("http.loopbackGet: nothing answered on loopback port %d", port)
	return wire.HTTPLoopbackGetResult{}, wire.Errorf(wire.CodeAgentError, "nothing answered on loopback port %d (%s)", port, scrub(lastErr))
}

// scrub keeps a dial error's reason without the request URL (net/http errors quote it).
func scrub(err error) string {
	if err == nil {
		return "no answer"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Err != nil {
		return opErr.Err.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	return "connection failed"
}

func replay(ctx context.Context, addr string, port int, host, pathAndQuery string) (wire.HTTPLoopbackGetResult, error) {
	target := net.JoinHostPort(addr, strconv.Itoa(port))
	transport := &http.Transport{
		Proxy: nil, // a loopback replay never goes through HTTP_PROXY
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", target) // only ever this address
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse // a redirect elsewhere is the browser's business, not ours
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+target+pathAndQuery, nil)
	if err != nil {
		return wire.HTTPLoopbackGetResult{}, err
	}
	if req.URL.Host != target {
		return wire.HTTPLoopbackGetResult{}, errors.New("the request would leave loopback")
	}
	// The Host header the browser would have sent (some CLIs check it).
	if host == "" {
		host = "localhost"
	}
	req.Host = net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(port))
	resp, err := client.Do(req)
	if err != nil {
		return wire.HTTPLoopbackGetResult{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, BodySnippet))
	return wire.HTTPLoopbackGetResult{Status: int64(resp.StatusCode), Body: strings.ToValidUTF8(string(body), "?"), Address: addr}, nil
}
