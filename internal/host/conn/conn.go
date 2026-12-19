// Package conn keeps the agent's one outbound WebSocket to the control plane: dial with the
// device's bearer token, host.hello, host.ping every 15 s, host.auth before the access token
// expires, and reconnect with backoff (1, 2, 5, 10, 30 s with jitter) forever. Close code 4401
// re-authenticates, 4403 (revoked) and 4409 (replaced by another connection of this device)
// stop. Processes and terminals live in the agent, not the connection, so they survive all of
// this; their channels end with the socket and are re-opened by process.reattach.
//
// The control plane is several processes behind one address. One that is about to stop for
// maintenance says so (host.relocate): the agent then opens a second socket, which reaches a
// process that is staying, and moves to it once the control plane closes the first (4410, a
// newer connection has taken over) or sends the first channel frame on the second. The
// machine is never offline, and no backoff is involved. Any other 4410 or 4411 is an ordinary
// close: connect again.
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

// What the control plane says of a removed machine's sign-in: the reason of close code 4403,
// or RemovedHeader on a 403 answer to connect (docs/contract.md section 14). Neither is sent
// unless the server's remove_ends_signin switch is on.
const (
	ReasonRemovedEnded = "device removed; sign-in ended"
	ReasonRemovedKept  = "device removed; sign-in kept"
	RemovedHeader      = "Outpost-Removed"
)

// SignIn says what a removed machine should do with its saved sign-in.
type SignIn int

const (
	// SignInUnsaid: the control plane said nothing of it (an older server, the switch off, or
	// a 403 from something in front of it). Keep it.
	SignInUnsaid SignIn = iota
	// SignInEnded: it was this machine's alone. Revoke it and forget it.
	SignInEnded
	// SignInKept: another of the account's machines shares it. Forget it, without revoking it.
	SignInKept
)

// Removed is ErrRevoked with what the control plane said of the machine's sign-in.
type Removed struct{ SignIn SignIn }

func (r *Removed) Error() string        { return ErrRevoked.Error() }
func (r *Removed) Is(target error) bool { return target == ErrRevoked }

// RemovedSignIn is what err, from Run, says of the machine's sign-in.
func RemovedSignIn(err error) SignIn {
	var r *Removed
	if errors.As(err, &r) {
		return r.SignIn
	}
	return SignInUnsaid
}

func removedFromReason(reason string) error {
	switch reason {
	case ReasonRemovedEnded:
		return &Removed{SignInEnded}
	case ReasonRemovedKept:
		return &Removed{SignInKept}
	}
	return ErrRevoked
}

func removedFromHeader(v string) error {
	switch v {
	case "ended":
		return &Removed{SignInEnded}
	case "kept":
		return &Removed{SignInKept}
	}
	return ErrRevoked
}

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
	// Timers lists the device's own timers, by opaque id. Each socket that becomes active sets
	// them all again at the control plane before host.wake.ready: a machine removed and enrolled
	// again had them deleted there, and would otherwise never be woken for them.
	Timers func(context.Context) (map[string]time.Time, error)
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

	// hmu guards the move to a second socket (host.relocate): moving is set while one is
	// under way, and standby is the second socket once it is open and before it takes over.
	hmu     sync.Mutex
	moving  bool
	standby *session
	// run is Run's context: a second socket lives under it, not under the first socket's.
	run context.Context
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

// Groups makes one of the account's groups calls on the control plane (groups.list,
// groups.create, groups.rename or groups.member), for the on-device MCP server's group tools.
// A refusal comes back as the *wire.Error, with its code and, for 409, the current group.
func (c *Client) Groups(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if !strings.HasPrefix(method, "groups.") {
		return nil, fmt.Errorf("%s is not a groups call", method)
	}
	s := c.current.Load()
	if s == nil {
		return nil, ErrNotConnected
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := s.call(ctx, method, params)
	if err != nil {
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
	// The sender goes only to a relay that asked for it: one from before the switch refuses
	// the fields, and an owner who has not turned it on keeps the agent's name off the relay.
	if !s.agentIdentity.Load() {
		p.AgentName, p.AgentIconURL = nil, nil
	}
	resp, err := s.call(ctx, wire.MethodHostNotifyOperator, p)
	// Should a relay refuse the sender anyway, the alert matters more than who it is from.
	if p.AgentName != nil && resp != nil && resp.Error != nil && resp.Error.Code == wire.CodeBadParams {
		p.AgentName, p.AgentIconURL = nil, nil
		resp, err = s.call(ctx, wire.MethodHostNotifyOperator, p)
	}
	// A relay from before kinds refuses the field. It alerts the phone every time, which is
	// the most a kind could ask for.
	if p.Kind != nil && resp != nil && resp.Error != nil && resp.Error.Code == wire.CodeBadParams {
		p.Kind = nil
		resp, err = s.call(ctx, wire.MethodHostNotifyOperator, p)
	}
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
	c.hmu.Lock()
	c.run = ctx
	c.hmu.Unlock()
	attempt := 0
	// next is a socket that took over from the last one while it was still open.
	var next *session
	for {
		started := time.Now()
		s, connected := next, next != nil
		next = nil
		var err error
		if s == nil {
			c.cfg.OnState(StateConnecting, nil)
			if s, err = c.dial(ctx); err == nil {
				connected = true
				c.cfg.OnState(StateConnected, nil)
				c.promote(s)
				err = s.open(false)
			}
		}
		if s != nil {
			if err == nil {
				<-s.done
				err = s.result()
			}
			next = c.successor(s)
			s.release()
		}
		if ctx.Err() != nil {
			if next != nil {
				next.release()
			}
			c.cfg.OnState(StateStopped, nil)
			return ctx.Err()
		}
		if next != nil {
			// The machine moved to its second socket: nothing was lost, so there is nothing
			// to wait for or report.
			c.cfg.Logf("moved to a new connection")
			attempt = 0
			continue
		}
		switch {
		case errors.Is(err, ErrRevoked), errors.Is(err, ErrReplaced), err != nil && c.cfg.Fatal(err):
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

// dial opens a socket to the control plane. Nothing is sent on it yet.
func (c *Client) dial(ctx context.Context) (*session, error) {
	header := http.Header{}
	header.Set("X-Device-Id", c.cfg.DeviceID)
	if c.cfg.UserAgent != "" {
		header.Set("User-Agent", c.cfg.UserAgent)
	}
	if c.cfg.Tokens != nil {
		token, _, err := c.cfg.Tokens.Token(ctx)
		if err != nil {
			return nil, err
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
				return nil, fmt.Errorf("connect: 401 unauthorized")
			case http.StatusForbidden:
				return nil, removedFromHeader(resp.Header.Get(RemovedHeader))
			}
			return nil, fmt.Errorf("connect: %s", resp.Status)
		}
		return nil, fmt.Errorf("connect: %w", err)
	}
	ws.SetReadLimit(wire.MessageLimit)
	n := c.connects.Add(1)
	c.cfg.Logf("connected to %s (connection %d)", c.cfg.URL, n)

	sctx, scancel := context.WithCancel(ctx)
	s := &session{c: c, ws: ws, ctx: sctx, cancel: scancel, done: make(chan struct{}), taken: make(chan struct{})}
	s.ep = rpc.NewEndpoint(sctx, c.cfg.Router, s.write)
	s.ep.Logf = c.cfg.Logf
	s.ep.Local = s.local
	s.lastRecv.Store(time.Now().UnixNano())
	return s, nil
}

// promote makes s the socket the agent works on: clients' channels are served on it, and the
// calls the agent makes to the control plane go to it. The channels of the socket before it,
// if there was one, end here.
func (c *Client) promote(s *session) {
	s.primary.Store(true)
	c.current.Store(s)
	if c.cfg.Peers != nil {
		c.cfg.Peers.Attach(s.writeBinary)
	}
}

// successor is the socket that takes over from s, which has ended or is about to: the one
// already promoted in its place, or the second socket waiting to be. Nil when there is none.
func (c *Client) successor(s *session) *session {
	// Under the lock takeOver promotes under, so a socket being promoted is seen either as the
	// standby or as the current one, never as neither.
	c.hmu.Lock()
	standby := c.standby
	c.standby = nil
	if cur := c.current.Load(); cur != nil && cur != s {
		c.hmu.Unlock()
		return cur
	}
	if standby == nil {
		c.hmu.Unlock()
		return nil
	}
	if standby.ctx.Err() != nil {
		// It ended before it could take over. Nobody else holds it now.
		c.hmu.Unlock()
		standby.release()
		return nil
	}
	c.promote(standby)
	c.hmu.Unlock()
	// Not under the lock: this writes to the socket.
	standby.activate()
	return standby
}

// takeOver promotes the second socket while the first is still open: the control plane has
// started using it.
func (c *Client) takeOver(s *session) {
	c.hmu.Lock()
	if c.standby != s {
		c.hmu.Unlock()
		return
	}
	c.standby = nil
	old := c.current.Load()
	c.promote(s)
	c.hmu.Unlock()
	close(s.taken)
	s.activate()
	if old != nil && old != s {
		// The control plane closes the old socket, having told the clients on it that the
		// machine moved. Run is waiting on it and takes this one when it ends. If the close
		// never comes, or this socket ends first, end the old one here so Run moves on.
		go func() {
			t := time.NewTimer(10 * time.Second)
			defer t.Stop()
			select {
			case <-old.ctx.Done():
			case <-s.done:
				old.cancel()
			case <-t.C:
				old.cancel()
			}
		}()
	}
}

// relocate opens a second socket because the control plane process holding from is about to
// stop, and keeps from until the second has taken over. It gives up when from ends or the
// time the control plane allowed runs out; the agent then reconnects the usual way.
func (c *Client) relocate(from *session, within time.Duration) {
	c.hmu.Lock()
	if c.moving || c.current.Load() != from {
		c.hmu.Unlock()
		return
	}
	c.moving = true
	c.hmu.Unlock()
	defer func() {
		c.hmu.Lock()
		c.moving = false
		c.hmu.Unlock()
	}()
	if within <= 0 {
		within = 30 * time.Second
	}
	deadline := time.Now().Add(within)
	wait := func(d time.Duration) bool {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
			return time.Now().Before(deadline)
		case <-from.ctx.Done():
			return false
		}
	}
	// Every machine on the stopping process is told at once: do not all arrive together.
	if !wait(time.Duration(rand.Int64N(int64(min(within/6, 3*time.Second)) + 1))) {
		return
	}
	c.cfg.Logf("the control plane asked this machine to move: opening a new connection")
	c.hmu.Lock()
	run := c.run
	c.hmu.Unlock()
	if run == nil {
		return
	}
	for {
		s, err := c.dial(run)
		if err == nil {
			c.hmu.Lock()
			if from.ctx.Err() != nil {
				// The first socket ended while this one was being opened, and Run has
				// already moved on without it.
				c.hmu.Unlock()
				s.release()
				return
			}
			c.standby = s
			c.hmu.Unlock()
			if err = s.open(true); err != nil {
				// Run may already be waiting on this socket: tell it that it has ended.
				s.err = err
				s.cancel()
				close(s.done)
			} else {
				select {
				case <-s.done:
					err = s.result()
				case <-s.taken:
					// It has taken over: this move is finished, and the next one may begin.
					return
				case <-from.ctx.Done():
					// The first socket ended: Run takes the second one from here.
					return
				}
			}
			c.hmu.Lock()
			mine := c.standby == s
			if mine {
				c.standby = nil
			}
			c.hmu.Unlock()
			if !mine {
				// It was promoted, and has since ended: Run deals with it.
				return
			}
			s.release()
		}
		c.cfg.Logf("moving to a new connection failed (%v)", describe(err))
		if errors.Is(err, ErrRevoked) || !wait(time.Second) {
			return
		}
	}
}

// session is one socket.
type session struct {
	c      *Client
	ws     *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	ep     *rpc.Endpoint

	// primary is set once this is the socket the agent works on (Client.promote). A second
	// socket opened for a move is not, until it takes over.
	primary atomic.Bool
	// agentIdentity: the relay's last pong asked for the sender on operator alerts
	// (pushAgentIdentity). Until a pong says so, the agent's name and icon stay here.
	agentIdentity atomic.Bool
	activated     sync.Once
	released      sync.Once
	// done is closed when the read loop has ended, with err.
	done chan struct{}
	// taken is closed when this socket, opened as a second one, took over while the first was
	// still open (Client.takeOver).
	taken chan struct{}
	err   error

	wmu             sync.Mutex
	processingWakes atomic.Bool
	lastRecv        atomic.Int64
	fatal           atomic.Pointer[error]
}

// open says hello on a new socket and starts reading it. A standby socket (a move's second
// one) does only that: it proves the machine's key when asked, and waits to take over.
func (s *session) open(standby bool) error {
	c := s.c
	if err := s.Notify(wire.MethodHostHello, c.cfg.Hello()); err != nil {
		return err
	}
	if c.cfg.Announce != nil {
		c.cfg.Announce(s.Notify)
	}
	go s.ep.Run()
	go func() {
		s.err = s.readLoop()
		s.cancel()
		close(s.done)
	}()
	if !standby {
		s.activate()
	}
	return nil
}

// activate starts what only the socket the agent works on does: wakes, pings and token
// refreshes.
func (s *session) activate() {
	s.activated.Do(func() {
		c := s.c
		if c.cfg.Wake != nil {
			go func() {
				s.rearm()
				_ = s.Notify(wire.MethodHostWakeReady, struct{}{})
			}()
		}
		go s.pingLoop()
		if c.cfg.Tokens != nil {
			go s.authLoop()
		}
	})
}

// rearm sets every timer the device holds at the control plane again. Setting one it already has
// changes nothing, so this is safe on every connection. A timer it refuses (too many) is left
// for the next connection.
func (s *session) rearm() {
	if s.c.cfg.Timers == nil {
		return
	}
	timers, err := s.c.cfg.Timers(s.ctx)
	if err != nil {
		return
	}
	for id, at := range timers {
		if s.ctx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
		_, _ = s.call(ctx, wire.MethodHostWakeSet, wire.HostWakeSetParams{At: wire.Time(at), ID: id})
		cancel()
	}
}

// result is why the socket ended, as Run acts on it.
func (s *session) result() error {
	if f := s.fatal.Load(); f != nil {
		return *f
	}
	switch websocket.CloseStatus(s.err) {
	case CloseRevoked:
		var ce websocket.CloseError
		if errors.As(s.err, &ce) {
			return removedFromReason(ce.Reason)
		}
		return ErrRevoked
	case CloseReplaced:
		return ErrReplaced
	}
	return s.err
}

// release frees an ended socket. Its channels and directory go with it only when no other
// socket has taken over from it.
func (s *session) release() {
	s.released.Do(func() {
		c := s.c
		s.cancel()
		if c.current.CompareAndSwap(s, nil) {
			if c.cfg.Peers != nil {
				c.cfg.Peers.Detach()
			}
			if c.cfg.Directory != nil {
				c.cfg.Directory.Disconnected()
			}
		}
		s.ep.Mux.Close()
		s.ws.CloseNow()
	})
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
			if !s.primary.Load() {
				// The control plane has started sending channels to the second socket of a
				// move: it has taken over. A socket that has been moved away from drops them.
				s.c.takeOver(s)
				if !s.primary.Load() || s.c.current.Load() != s {
					continue
				}
			} else if s.c.current.Load() != s {
				continue
			}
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

// local handles what the control plane sends this socket itself: host.wake.due, host.relocate,
// host.prove, directory.snapshot and host.ping. Everything else goes to the router.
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
	case msg.Method == wire.MethodHostRelocate && !msg.IsRequest():
		var p wire.HostRelocateParams
		_ = json.Unmarshal(msg.Params, &p)
		go s.c.relocate(s, time.Duration(p.WithinSeconds)*time.Second)
		return true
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
			if err != nil {
				return
			}
			var pong wire.HostPingResult
			parsed := json.Unmarshal(resp.Result, &pong) == nil
			s.agentIdentity.Store(parsed && wire.Val(pong.PushAgentIdentity, false))
			if s.c.cfg.WatchLifecycle == nil {
				return
			}
			enabled := parsed && wire.Val(pong.PushEnabled, false)
			if enabled && stopWatching == nil {
				var watchCtx context.Context
				watchCtx, stopWatching = context.WithCancel(s.ctx)
				go s.c.cfg.WatchLifecycle(watchCtx, func(p wire.HostLifecycleParams) {
					if !wire.Val(pong.PushRequestLinks, false) {
						// A relay that takes no request has nothing to take back.
						if p.Attention == wire.AttentionCleared {
							return
						}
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
