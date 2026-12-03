// Package conn keeps the agent's one outbound WebSocket to the control plane: dial with the
// device's bearer token, host.hello, host.ping every 15 s, host.auth before the access token
// expires, and reconnect with backoff (1, 2, 5, 10, 30 s with jitter) forever. Close code 4401
// re-authenticates, 4403 (revoked) and 4409 (replaced by another connection of this device)
// stop. Processes and terminals live in the agent, not the connection, so they survive all of
// this; their channels end with the socket and are re-opened by process.reattach.
//
// Text frames on this socket are the control plane's JSON-RPC, in the clear: hello, the host
// key, pings, auth and wakes. Binary frames are opaque: they belong to clients' encrypted
// channels and go to Config.Peers untouched. In production the control plane gets no Router,
// so it can route to this machine but can neither read nor run anything on it.
package conn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Close codes.
const (
	CloseUnauthorized websocket.StatusCode = 4401
	CloseRevoked      websocket.StatusCode = 4403
	CloseReplaced     websocket.StatusCode = 4409
)

// ErrRevoked: the control plane revoked this device (4403, or 403 on connect). Stop.
var ErrRevoked = errors.New("this device was revoked by the control plane: run `outpost-host enrol` to enrol it again")

// ErrReplaced: another connection with this device id replaced this one (4409). Stop.
var ErrReplaced = errors.New("another outpost-host connected with this device id and replaced this one")

// TokenSource hands out access tokens.
type TokenSource interface {
	// Token returns an access token valid for at least a minute, and its expiry.
	Token(ctx context.Context) (string, time.Time, error)
	// Invalidate makes the next Token refresh.
	Invalidate()
}

// State names reported through OnState.
const (
	StateConnecting   = "connecting"
	StateConnected    = "connected"
	StateDisconnected = "disconnected"
	StateStopped      = "stopped"
)

// Config of a Client.
type Config struct {
	// URL is the full ws(s) URL of the hub (…/api/v1/hosts/connect).
	URL      string
	DeviceID string
	// Tokens is nil only for the dev hub (--insecure-no-auth).
	Tokens TokenSource
	// Fatal reports a token error that retrying cannot fix (a revoked refresh token).
	Fatal func(error) bool
	// Router answers the control plane's own JSON-RPC calls. Leave it nil outside tests: the
	// agent's methods belong to paired clients (Peers), not to the control plane.
	Router *rpc.Router
	// Peers receives the binary frames of clients' encrypted channels (nil: refused).
	Peers PeerFrames
	// Hello builds host.hello for each connection.
	Hello func() wire.HostHelloParams
	// Wake runs a due wake. The control plane sends only its opaque id; the device looks up
	// what it was for in its own records. Nil: the device takes no wakes.
	Wake func(context.Context, string) error
	// WatchLifecycle emits live, content-free attention signals while the relay has a subscriber.
	WatchLifecycle func(context.Context, func(wire.HostLifecycleParams))
	// Announce, when set, sends further notifications right after host.hello.
	Announce func(notify func(method string, params any) error)
	// Prove answers the control plane's host.prove: it shows the machine holds its key. Nil:
	// the method is unknown, as on an agent from before it.
	Prove func(wire.HostProveParams) (*wire.HostProveResult, error)
	// Directory takes the account's machine directory (directory.snapshot). Nil: ignored.
	Directory DirectorySink
	UserAgent string

	Backoff   []time.Duration
	PingEvery time.Duration
	DeadAfter time.Duration
	// StableAfter: a connection up this long resets the backoff.
	StableAfter time.Duration
	// RefreshBefore: host.auth goes this long before the access token expires (default 1 min).
	RefreshBefore time.Duration
	// AuthRetry: the shortest wait between refresh attempts (default 5 s).
	AuthRetry time.Duration

	Logf    func(format string, args ...any)
	OnState func(state string, err error)
}

// DirectorySink keeps the directory the control plane sends.
type DirectorySink interface {
	// Apply takes one snapshot, on the read loop, in the order they arrive.
	Apply(wire.DirectorySnapshotParams) error
	// Disconnected is called when a socket ends: the next one must send a snapshot again.
	Disconnected()
}

// PeerFrames is the far side of the clients' encrypted channels (peer.Table).
type PeerFrames interface {
	// Attach is called when a socket opens; send writes one binary frame on it.
	Attach(send func([]byte) error)
	// HandleFrame takes one binary frame. It must not block.
	HandleFrame(frame []byte)
	// Detach is called when the socket ends: every channel on it is gone.
	Detach()
}

// Client is the reconnecting connection.
type Client struct {
	cfg      Config
	connects atomic.Int64
	current  atomic.Pointer[session]
}

// New returns a client with defaults filled in.
func New(cfg Config) *Client {
	if len(cfg.Backoff) == 0 {
		cfg.Backoff = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second}
	}
	if cfg.PingEvery == 0 {
		cfg.PingEvery = 15 * time.Second
	}
	if cfg.DeadAfter == 0 {
		cfg.DeadAfter = 45 * time.Second
	}
	if cfg.StableAfter == 0 {
		cfg.StableAfter = 30 * time.Second
	}
	if cfg.RefreshBefore == 0 {
		cfg.RefreshBefore = time.Minute
	}
	if cfg.AuthRetry == 0 {
		cfg.AuthRetry = 5 * time.Second
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if cfg.OnState == nil {
		cfg.OnState = func(string, error) {}
	}
	if cfg.Fatal == nil {
		cfg.Fatal = func(error) bool { return false }
	}
	return &Client{cfg: cfg}
}

// ChangeWake stores or removes one opaque timer on this device's control socket.
func (c *Client) ChangeWake(ctx context.Context, id string, at *time.Time) error {
	s := c.current.Load()
	if s == nil {
		return ErrNotConnected
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var err error
	if at == nil {
		_, err = s.call(ctx, wire.MethodHostWakeClear, wire.HostWakeClearParams{ID: id})
	} else {
		_, err = s.call(ctx, wire.MethodHostWakeSet, wire.HostWakeSetParams{At: wire.Time(*at), ID: id})
	}
	return err
}

// GitHubToken asks the control plane for the account's GitHub token, to clone or fetch repo.
func (c *Client) GitHubToken(ctx context.Context, repo string) (string, error) {
	s := c.current.Load()
	if s == nil {
		return "", ErrNotConnected
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := s.call(ctx, wire.MethodGithubToken, wire.GithubTokenParams{Repo: wire.Opt(repo)})
	if err != nil {
		if resp != nil && resp.Error != nil {
			return "", errors.New(resp.Error.Message)
		}
		return "", err
	}
	var res wire.GithubTokenResult
	if err := json.Unmarshal(resp.Result, &res); err != nil || res.Token == "" {
		return "", errors.New("the control plane sent no GitHub token")
	}
	return res.Token, nil
}

// GitHubList asks the control plane for the account's GitHub repositories or a repository's
// branches, as the web app lists them (the on-device MCP server's GitHub tools).
func (c *Client) GitHubList(ctx context.Context, p wire.GithubListParams) (json.RawMessage, error) {
	s := c.current.Load()
	if s == nil {
		return nil, ErrNotConnected
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	resp, err := s.call(ctx, wire.MethodGithubList, p)
	if err != nil {
		if resp != nil && resp.Error != nil {
			return nil, errors.New(resp.Error.Message)
		}
		return nil, err
	}
	return resp.Result, nil
}

// NotifyOperator asks the relay to queue a one-way alert for this machine's owner.
func (c *Client) NotifyOperator(ctx context.Context, p wire.HostNotifyOperatorParams) error {
	s := c.current.Load()
	if s == nil {
		return ErrNotConnected
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := s.call(ctx, wire.MethodHostNotifyOperator, p)
	// A pre-link relay rejects fields before queueing. It can still deliver a generic ping.
	if p.Message == nil && p.SessionID != nil && resp != nil && resp.Error != nil && resp.Error.Code == wire.CodeBadParams {
		_, err = s.call(ctx, wire.MethodHostNotifyOperator, nil)
	}
	return err
}

// Connects is how many connections succeeded so far.
func (c *Client) Connects() int { return int(c.connects.Load()) }

// ErrNotConnected: no socket right now.
var ErrNotConnected = errors.New("not connected to the control plane")

// Notify sends a notification on the current socket (ErrNotConnected between connections).
func (c *Client) Notify(method string, params any) error {
	s := c.current.Load()
	if s == nil {
		return ErrNotConnected
	}
	return s.Notify(method, params)
}

// Run connects and reconnects until ctx ends or the device is revoked or replaced.
func (c *Client) Run(ctx context.Context) error {
	attempt := 0
	for {
		c.cfg.OnState(StateConnecting, nil)
		started := time.Now()
		connected, err := c.once(ctx)
		if ctx.Err() != nil {
			c.cfg.OnState(StateStopped, nil)
			return ctx.Err()
		}
		switch {
		case errors.Is(err, ErrRevoked), errors.Is(err, ErrReplaced):
			c.cfg.OnState(StateStopped, err)
			return err
		case err != nil && c.cfg.Fatal(err):
			c.cfg.OnState(StateStopped, err)
			return err
		}
		if websocket.CloseStatus(err) == CloseUnauthorized && c.cfg.Tokens != nil {
			c.cfg.Tokens.Invalidate()
		}
		if connected && time.Since(started) >= c.cfg.StableAfter {
			attempt = 0
		}
		delay := c.cfg.Backoff[min(attempt, len(c.cfg.Backoff)-1)]
		delay = time.Duration(float64(delay) * (0.8 + 0.4*rand.Float64()))
		attempt++
		c.cfg.OnState(StateDisconnected, err)
		c.cfg.Logf("disconnected (%v); reconnecting in %s", describe(err), delay.Round(100*time.Millisecond))
		t := time.NewTimer(delay)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			c.cfg.OnState(StateStopped, nil)
			return ctx.Err()
		}
	}
}

func describe(err error) string {
	if err == nil {
		return "closed"
	}
	if code := websocket.CloseStatus(err); code != -1 {
		return fmt.Sprintf("close %d", int(code))
	}
	return err.Error()
}

// once runs one connection to its end; connected reports whether the socket opened.
func (c *Client) once(ctx context.Context) (connected bool, err error) {
	header := http.Header{}
	header.Set("X-Device-Id", c.cfg.DeviceID)
	if c.cfg.UserAgent != "" {
		header.Set("User-Agent", c.cfg.UserAgent)
	}
	if c.cfg.Tokens != nil {
		token, _, err := c.cfg.Tokens.Token(ctx)
		if err != nil {
			return false, err
		}
		header.Set("Authorization", "Bearer "+token)
	}
	dialCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	ws, resp, err := websocket.Dial(dialCtx, c.cfg.URL, &websocket.DialOptions{HTTPHeader: header})
	cancel()
	if err != nil {
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusUnauthorized:
				if c.cfg.Tokens != nil {
					c.cfg.Tokens.Invalidate()
				}
				return false, fmt.Errorf("connect: 401 unauthorized")
			case http.StatusForbidden:
				return false, ErrRevoked
			}
			return false, fmt.Errorf("connect: %s", resp.Status)
		}
		return false, fmt.Errorf("connect: %w", err)
	}
	ws.SetReadLimit(wire.MessageLimit)
	n := c.connects.Add(1)
	c.cfg.Logf("connected to %s (connection %d)", c.cfg.URL, n)
	c.cfg.OnState(StateConnected, nil)

	sctx, scancel := context.WithCancel(ctx)
	s := &session{c: c, ws: ws, ctx: sctx, cancel: scancel}
	s.ep = rpc.NewEndpoint(sctx, c.cfg.Router, s.write)
	s.ep.Logf = c.cfg.Logf
	s.ep.Local = s.local
	s.lastRecv.Store(time.Now().UnixNano())
	c.current.Store(s)
	if c.cfg.Peers != nil {
		c.cfg.Peers.Attach(s.writeBinary)
	}
	defer func() {
		c.current.CompareAndSwap(s, nil)
		scancel()
		if c.cfg.Peers != nil {
			c.cfg.Peers.Detach()
		}
		if c.cfg.Directory != nil {
			c.cfg.Directory.Disconnected()
		}
		s.ep.Mux.Close()
		ws.CloseNow()
	}()

	if err := s.Notify(wire.MethodHostHello, c.cfg.Hello()); err != nil {
		return true, err
	}
	if c.cfg.Announce != nil {
		c.cfg.Announce(s.Notify)
	}
	if c.cfg.Wake != nil {
		if err := s.Notify(wire.MethodHostWakeReady, struct{}{}); err != nil {
			return true, err
		}
	}
	go s.ep.Run()
	go s.pingLoop()
	if c.cfg.Tokens != nil {
		go s.authLoop()
	}
	err = s.readLoop()
	if f := s.fatal.Load(); f != nil {
		return true, *f
	}
	switch websocket.CloseStatus(err) {
	case CloseRevoked:
		return true, ErrRevoked
	case CloseReplaced:
		return true, ErrReplaced
	}
	return true, err
}

// session is one socket.
type session struct {
	c      *Client
	ws     *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	ep     *rpc.Endpoint

	wmu             sync.Mutex
	processingWakes atomic.Bool
	lastRecv        atomic.Int64
	fatal           atomic.Pointer[error]
}

func (s *session) write(msg *wire.Message) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()
	if err := s.ws.Write(ctx, websocket.MessageText, data); err != nil {
		s.cancel()
		return err
	}
	return nil
}

// writeBinary sends one opaque frame of a client's encrypted channel.
func (s *session) writeBinary(frame []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()
	if err := s.ws.Write(ctx, websocket.MessageBinary, frame); err != nil {
		s.cancel()
		return err
	}
	return nil
}

// Notify sends a notification.
func (s *session) Notify(method string, params any) error { return s.ep.Notify(method, params) }

func (s *session) call(ctx context.Context, method string, params any) (*wire.Message, error) {
	return s.ep.Call(ctx, method, params)
}

func (s *session) readLoop() error {
	for {
		typ, data, err := s.ws.Read(s.ctx)
		if err != nil {
			return err
		}
		s.lastRecv.Store(time.Now().UnixNano())
		if typ != websocket.MessageText {
			if s.c.cfg.Peers != nil {
				s.c.cfg.Peers.HandleFrame(data)
			} else {
				_ = s.write(wire.NewError(nil, wire.Errorf(wire.CodeInvalidRequest, "binary frames are not part of the protocol")))
			}
			continue
		}
		var msg wire.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			_ = s.write(wire.NewError(nil, wire.Errorf(wire.CodeParseError, "parse error")))
			continue
		}
		if msg.JSONRPC != wire.Version {
			if msg.Method != "" && len(msg.ID) > 0 {
				_ = s.write(wire.NewError(msg.ID, wire.Errorf(wire.CodeInvalidRequest, "jsonrpc must be \"2.0\"")))
			}
			continue
		}
		s.ep.Dispatch(&msg)
	}
}

// local answers the control plane's host.ping and runs its host.wake.due; everything else goes
// to the router.
func (s *session) local(msg *wire.Message) bool {
	if msg.Method == wire.MethodHostWakeDue && !msg.IsRequest() && s.c.cfg.Wake != nil {
		var p wire.HostWakeDueParams
		if json.Unmarshal(msg.Params, &p) == nil && len(p.IDS) <= 32 && s.processingWakes.CompareAndSwap(false, true) {
			go func() {
				defer s.processingWakes.Store(false)
				for _, id := range p.IDS {
					if s.ctx.Err() != nil {
						return
					}
					if err := s.c.cfg.Wake(s.ctx, id); err != nil {
						continue
					}
					ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
					_, _ = s.call(ctx, wire.MethodHostWakeClear, map[string]string{"id": id})
					cancel()
				}
			}()
		}
		return true
	}
	switch {
	case msg.Method == wire.MethodHostProve && msg.IsRequest() && s.c.cfg.Prove != nil:
		var p wire.HostProveParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			s.ep.Answer(msg, nil, wire.Errorf(wire.CodeBadParams, "bad host.prove params"))
			return true
		}
		res, err := s.c.cfg.Prove(p)
		if err != nil {
			s.ep.Answer(msg, nil, wire.Errorf(wire.CodeBadParams, "%v", err))
			return true
		}
		s.ep.Answer(msg, res, nil)
		return true
	case msg.Method == wire.MethodDirectorySnapshot && !msg.IsRequest() && s.c.cfg.Directory != nil:
		// Inline, on the read loop: snapshots apply in the order the control plane sent them.
		var p wire.DirectorySnapshotParams
		if err := json.Unmarshal(msg.Params, &p); err == nil {
			if err := s.c.cfg.Directory.Apply(p); err != nil {
				s.c.cfg.Logf("directory snapshot %d not applied: %v", p.Revision, err)
			}
		}
		return true
	}
	if msg.Method != wire.MethodHostPing {
		return false
	}
	s.ep.Answer(msg, wire.HostPingResult{At: now()}, nil)
	return true
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *session) pingLoop() {
	// Keep at most one ping in flight, so an older pong cannot re-enable push
	// after the account unregisters. The read deadline still runs independently.
	var inFlight atomic.Bool
	var stopWatching context.CancelFunc // accessed only by the active ping
	ping := func() {
		if !inFlight.CompareAndSwap(false, true) {
			return
		}
		go func() {
			defer inFlight.Store(false)
			ctx, cancel := context.WithTimeout(s.ctx, s.c.cfg.PingEvery)
			defer cancel()
			resp, err := s.call(ctx, wire.MethodHostPing, wire.HostPingParams{At: now()})
			if s.c.cfg.WatchLifecycle == nil || err != nil {
				return
			}
			var pong wire.HostPingResult
			enabled := json.Unmarshal(resp.Result, &pong) == nil && wire.Val(pong.PushEnabled, false)
			if enabled && stopWatching == nil {
				var watchCtx context.Context
				watchCtx, stopWatching = context.WithCancel(s.ctx)
				go s.c.cfg.WatchLifecycle(watchCtx, func(p wire.HostLifecycleParams) {
					if !wire.Val(pong.PushRequestLinks, false) {
						p.RequestID = nil
					}
					if watchCtx.Err() == nil {
						_ = s.Notify(wire.MethodHostLifecycle, p)
					}
				})
			} else if !enabled && stopWatching != nil {
				stopWatching()
				stopWatching = nil
			}
		}()
	}
	if s.c.cfg.WatchLifecycle != nil {
		ping()
	}
	t := time.NewTicker(s.c.cfg.PingEvery)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
		}
		if time.Since(time.Unix(0, s.lastRecv.Load())) > s.c.cfg.DeadAfter {
			s.c.cfg.Logf("no traffic for %s; dropping the connection", s.c.cfg.DeadAfter)
			_ = s.ws.Close(websocket.StatusGoingAway, "no traffic")
			s.cancel()
			return
		}
		ping()
	}
}

// authLoop refreshes the access token a minute before it expires and sends host.auth.
func (s *session) authLoop() {
	ts := s.c.cfg.Tokens
	for {
		_, expiry, err := ts.Token(s.ctx)
		wait := time.Until(expiry) - s.c.cfg.RefreshBefore
		if err != nil {
			if s.c.cfg.Fatal(err) {
				s.fail(err)
				return
			}
			wait = 2 * s.c.cfg.AuthRetry
		}
		wait = max(wait, s.c.cfg.AuthRetry)
		t := time.NewTimer(wait)
		select {
		case <-s.ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		ts.Invalidate()
		token, _, err := ts.Token(s.ctx)
		if err != nil {
			if s.c.cfg.Fatal(err) {
				s.fail(err)
				return
			}
			s.c.cfg.Logf("token refresh failed: %v", err)
			continue
		}
		ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
		_, err = s.call(ctx, wire.MethodHostAuth, wire.HostAuthParams{Token: token})
		cancel()
		if err != nil && s.ctx.Err() == nil {
			var we *wire.Error
			if errors.As(err, &we) {
				// The server refused the token; it closes with 4401 and we reconnect afresh.
				s.c.cfg.Logf("host.auth refused: %s", strings.TrimSpace(we.Message))
				ts.Invalidate()
				_ = s.ws.Close(CloseUnauthorized, "token refused")
				return
			}
		}
	}
}

func (s *session) fail(err error) {
	s.fatal.Store(&err)
	_ = s.ws.Close(websocket.StatusNormalClosure, "credentials revoked")
	s.cancel()
}
