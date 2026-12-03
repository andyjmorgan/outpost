// Package server is Outpost's control plane in one process: it accepts each host's outbound
// socket, accepts clients, and relays the clients' encrypted channels to the host they name.
//
// It holds no content keys. What it can see is who is connected, which host a client talks
// to, frame sizes and timing. It never has a method it can run on a host.
package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Close codes the host agent understands (internal/host/conn).
const (
	closeUnauthorized websocket.StatusCode = 4401
	closeRevoked      websocket.StatusCode = 4403
	closeReplaced     websocket.StatusCode = 4409
)

const (
	frameLimit   = 1 << 20
	clientQueue  = 1024 // frames waiting for a slow client before its channel is closed
	writeTimeout = 15 * time.Second
)

// Stats is what the relay observed, for tests and metrics.
type Stats struct {
	Frames          atomic.Int64
	Bytes           atomic.Int64
	TransportFrames atomic.Int64
	MaxFrame        atomic.Int64
	CanaryHits      atomic.Int64
}

// Server is the relay and its small HTTP API.
type Server struct {
	Auth Authenticator
	// Devices records which account enrolled which machine.
	Devices DeviceStore
	// AutoEnrol enrols a host on first connect instead of requiring `outpost-host enrol`.
	// For the loopback development server only.
	AutoEnrol bool
	// Web serves the browser client (nil: none).
	Web  http.Handler
	Logf func(format string, args ...any)
	// GitHub is the OAuth app accounts connect to start sessions from GitHub (nil: none).
	// It is used only while the github feature is on.
	GitHub *GitHub
	// APNS sends Apple push notifications when configured.
	APNS *APNS
	// Features are the switches from the environment (features.go).
	Features Features
	// Canary, when set, is searched for in every relayed frame (tests prove it never appears).
	Canary []byte
	// TestHooks allows ?tamper= on client sockets. Never set outside tests.
	TestHooks bool
	Stats     Stats
	// LocalMCP and SiblingAccess are the switches every directory snapshot carries: whether
	// named agents may use the on-device Outpost MCP server, and whether machines may reach
	// each other directly. Turning one off reaches every machine in its next snapshot; they
	// are how the on-device MCP and machine-to-machine access are rolled back, since machines
	// refuse to downgrade.
	LocalMCP      bool
	SiblingAccess bool
	// ProveTimeout is how long a machine has to answer host.prove (default
	// DefaultProveTimeout).
	ProveTimeout time.Duration
	// AccessFlush is how often access events are written (default a minute; tests).
	AccessFlush time.Duration

	traffic *relayTraffic
	access  accessAgg

	// prefsMu makes each preference change one read and write, so two at once cannot take the
	// same Outpost MCP revision. One server process serves an account's preferences.
	prefsMu sync.Mutex

	mu       sync.Mutex
	hosts    map[string]*hostConn
	tickets  map[string]ticket
	dirLocks map[string]*sync.Mutex
	// dirDirty and dirPushing are each account's pending directory push (directoryChanged).
	dirDirty   map[string]bool
	dirPushing map[string]bool
}

// ticket lets a browser open its socket without putting a bearer token in a URL: short-lived,
// single-use, bound to the account that asked for it.
type ticket struct {
	owner      string
	clientType string
	expires    time.Time
}

const ticketTTL = 30 * time.Second

type hostConn struct {
	traffic      *relayTraffic
	push         chan pushAlert
	pushEnabled  bool
	lastPushSeq  int64
	wakesEnabled bool // only read and written in the socket control loop
	id, owner    string
	ws           *websocket.Conn
	wmu          sync.Mutex
	hello        atomic.Pointer[safeHello]
	key          atomic.Pointer[string] // the machine's Noise public key (hex), as it announced it
	connectedAt  time.Time

	// proof is where this connection stands with host.prove (proofPending, …); provenKey is
	// the key it proved.
	proof     atomic.Int32
	provenKey atomic.Pointer[[]byte]
	// snapshotSent is set once the machine has been sent its directory on this connection, at
	// revision snapshotRev.
	snapshotSent atomic.Bool
	snapshotRev  atomic.Int64

	pmu     sync.Mutex
	pending map[string]chan *wire.Message // the server's requests awaiting the machine's answer

	// gone is set, under Server.mu, once the socket's handler has cleaned up: a connection
	// still waiting to prove its key must not be registered after that.
	gone bool

	mu      sync.Mutex
	clients map[uint32]*clientConn
	// links are this machine's ends of machine-to-machine channels (sibling.go): the ones it
	// dialled under ids with sc.DialBit, and the ones dialled to it under ids from nextID.
	links  map[uint32]*link
	nextID uint32
}

// safeHello is the part of host.hello the control plane keeps. Hostname, user and home are
// never sent to it: a paired client reads them from host.info, inside the encryption.
type safeHello struct {
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	AgentVersion string `json:"agentVersion"`
	Protocol     int64  `json:"protocol"`
}

type clientConn struct {
	clientType string
	traffic    *relayTraffic
	ws         *websocket.Conn
	out        chan []byte
	done       chan struct{}
	// drained is closed once the writer has stopped, after writing whatever was already queued.
	drained chan struct{}
	// told is closed once the reason frame has been written (or there was none to write).
	told  chan struct{}
	once  sync.Once
	seen  map[string]int
	tMode string
	tDir  string
	tN    int
}

func (s *Server) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// spend redeems a ticket once.
func (s *Server) spend(t string) (ticket, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.tickets[t]
	delete(s.tickets, t)
	if !ok || time.Now().After(v.expires) {
		return ticket{}, false
	}
	return v, true
}

// Observe records what the relay could see in one forwarded frame.
func (s *Server) Observe(kind byte, payload []byte) {
	s.Stats.Frames.Add(1)
	s.Stats.Bytes.Add(int64(len(payload)))
	if kind == sc.KindTransport {
		s.Stats.TransportFrames.Add(1)
	}
	for {
		m := s.Stats.MaxFrame.Load()
		if int64(len(payload)) <= m || s.Stats.MaxFrame.CompareAndSwap(m, int64(len(payload))) {
			break
		}
	}
	if len(s.Canary) > 0 && bytes.Contains(payload, s.Canary) {
		s.Stats.CanaryHits.Add(1)
	}
}

func (h *hostConn) write(typ websocket.MessageType, b []byte) error {
	h.wmu.Lock()
	defer h.wmu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	err := h.ws.Write(ctx, typ, b)
	if err == nil {
		stream := relayOut
		if typ == websocket.MessageText {
			stream = controlOut
		}
		h.traffic.record(stream, len(b))
	}
	return err
}

func (h *hostConn) frame(ch uint32, kind byte, payload []byte) error {
	b := make([]byte, 5, 5+len(payload))
	binary.BigEndian.PutUint32(b, ch)
	b[4] = kind
	return h.write(websocket.MessageBinary, append(b, payload...))
}

func (h *hostConn) reply(msg *wire.Message) {
	if data, err := json.Marshal(msg); err == nil {
		_ = h.write(websocket.MessageText, data)
	}
}

func (s *Server) hostSocket(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get("X-Device-Id")
	if id == "" || len(id) > 128 {
		http.Error(w, "X-Device-Id is required", http.StatusBadRequest)
		return
	}
	if !validDeviceID(id) {
		http.Error(w, "bad device id", http.StatusBadRequest)
		return
	}
	owner, err := s.Auth.HostToken(r.Context(), bearer(r))
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	dev, err := s.Devices.Get(r.Context(), id)
	if err == nil && dev == nil && s.AutoEnrol {
		err = s.Devices.Enrol(r.Context(), Device{ID: id, Owner: owner})
		dev = &Device{ID: id, Owner: owner}
	}
	switch {
	case err != nil:
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	case dev == nil || dev.Owner != owner:
		// 403 tells the agent to stop and ask for `outpost-host enrol`, not to retry.
		http.Error(w, "this device is not enrolled to this account", http.StatusForbidden)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(frameLimit)
	h := &hostConn{traffic: s.traffic, id: id, owner: owner, ws: ws, clients: map[uint32]*clientConn{}, connectedAt: time.Now().UTC()}
	s.mu.Lock()
	if s.hosts == nil {
		s.hosts = map[string]*hostConn{}
	}
	old := s.hosts[id]
	if old != nil && old.owner != owner {
		s.mu.Unlock()
		ws.Close(websocket.StatusPolicyViolation, "device belongs to another account")
		return
	}
	// A live connection that has proved its key (or is still proving it) is only replaced by
	// one that proves the same key: until then the new one waits, unregistered, so another
	// machine cannot take the device id over. Otherwise the newer connection wins at once, as
	// it always has, and proves its key alongside.
	var waitingOn *hostConn
	if old != nil && old.holdsProof() {
		waitingOn = old
	} else {
		s.hosts[id] = h
	}
	s.mu.Unlock()
	if old != nil && waitingOn == nil {
		old.ws.Close(closeReplaced, "replaced by a newer connection")
	}
	defer func() {
		s.mu.Lock()
		h.gone = true
		if s.hosts[id] == h {
			delete(s.hosts, id)
		}
		s.mu.Unlock()
		h.mu.Lock()
		clients := h.clients
		h.clients = nil
		h.mu.Unlock()
		for _, c := range clients {
			c.close([]byte(sc.ReasonHostGone))
		}
		h.dropLinks()
		s.logf("host %s disconnected", id)
	}()
	// Look again now that the socket is registered. A removal that landed between the first
	// look and the registration found nothing to close, so without this the machine would
	// stay reachable after its owner was told it was gone. removeDevice deletes the row before
	// it looks in the map, and this looks at the row after the socket is in the map, so one of
	// the two always sees the other.
	if waitingOn == nil {
		dev, err = s.Devices.Get(r.Context(), id)
		switch {
		case err != nil:
			// Not a removal: a storage hiccup must not tell the agent to stop for good.
			ws.Close(websocket.StatusTryAgainLater, "storage error")
			return
		case dev == nil || dev.Owner != owner:
			s.revoke(h)
			return
		}
	}
	if s.applePushOn() {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		h.push = make(chan pushAlert, 32)
		go s.deliverPush(ctx, h)
	}
	s.logf("host %s connected", id)
	go s.proveHost(r.Context(), h, waitingOn)
	for {
		typ, data, err := ws.Read(r.Context())
		if err != nil {
			return
		}
		if typ == websocket.MessageText {
			s.traffic.record(controlIn, len(data))
			if !s.hostControl(h, data) {
				return
			}
			continue
		}
		s.traffic.record(relayIn, len(data))
		if len(data) < 5 {
			continue
		}
		ch, kind, payload := binary.BigEndian.Uint32(data), data[4], data[5:]
		if kind == sc.KindDial {
			s.dial(h, ch, payload)
			continue
		}
		if h.relayLink(ch, kind, payload) {
			s.Observe(kind, payload)
			continue
		}
		h.mu.Lock()
		c := h.clients[ch]
		h.mu.Unlock()
		if c == nil {
			continue
		}
		if kind == sc.KindClose {
			s.Observe(kind, payload)
			c.close(payload)
			continue
		}
		for _, p := range c.tamper("h2c", kind, payload) {
			s.Observe(kind, p)
			if !c.enqueue(append([]byte{kind}, p...)) {
				// The client is not keeping up. End its channel; the host and its other
				// clients are unaffected.
				c.close([]byte(sc.ReasonBackpressure))
				_ = h.frame(ch, sc.KindClose, []byte("client_gone"))
			}
		}
	}
}

// revoke drops a removed machine's socket. It leaves the map first: closing waits for the
// agent's reply to the close frame, and a browser asking for the machine in that wait must
// already find it gone.
func (s *Server) revoke(h *hostConn) {
	s.mu.Lock()
	if s.hosts[h.id] == h {
		delete(s.hosts, h.id)
	}
	s.mu.Unlock()
	h.ws.Close(closeRevoked, "device removed")
}

// hostControl answers the host's own cleartext JSON-RPC: hello, its key, wakes, ping and auth,
// nothing else.
func (s *Server) hostControl(h *hostConn, data []byte) bool {
	var msg wire.Message
	if json.Unmarshal(data, &msg) != nil || msg.JSONRPC != wire.Version {
		return true
	}
	if msg.IsResponse() {
		h.answered(&msg)
		return true
	}
	switch msg.Method {
	case wire.MethodHostHello:
		var hello safeHello
		if json.Unmarshal(msg.Params, &hello) == nil {
			h.hello.Store(&hello)
		}
	case wire.MethodHostKey:
		var p wire.HostKeyParams
		if json.Unmarshal(msg.Params, &p) == nil && len(p.PublicKey) == 64 {
			h.key.Store(&p.PublicKey)
		}
	case wire.MethodHostWakeReady:
		h.wakesEnabled = true
		s.deliverWakes(h)
	case wire.MethodHostWakeSet, wire.MethodHostWakeClear:
		s.changeWake(h, &msg)
	case wire.MethodGithubToken:
		s.githubToken(h, &msg)
	case wire.MethodGithubList:
		s.githubList(h, &msg)
	case wire.MethodHostAccess:
		s.hostAccess(h, &msg)
	case wire.MethodHostLifecycle:
		s.queuePush(h, &msg)
	case wire.MethodHostNotifyOperator:
		s.notifyOperator(h, &msg)
	case wire.MethodHostPing:
		if msg.IsRequest() {
			pong := wire.HostPingResult{At: time.Now().UTC().Format(time.RFC3339Nano)}
			h.pushEnabled = s.pushEnabled(h)
			if h.pushEnabled {
				pong.PushEnabled = &h.pushEnabled
				pong.PushRequestLinks = wire.Ptr(true)
			}
			res, _ := wire.NewResult(msg.ID, pong)
			h.reply(res)
			s.deliverWakes(h)
		}
	case wire.MethodHostAuth:
		var p wire.HostAuthParams
		_ = json.Unmarshal(msg.Params, &p)
		if owner, err := s.Auth.HostToken(context.Background(), p.Token); err != nil || owner != h.owner {
			h.reply(wire.NewError(msg.ID, wire.Errorf(401, "token refused")))
			h.ws.Close(closeUnauthorized, "token refused")
			return false
		}
		res, _ := wire.NewResult(msg.ID, wire.HostAuthResult{Ok: true})
		h.reply(res)
	default:
		if msg.IsRequest() {
			h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeMethodNotFound, "method not found: %s", msg.Method)))
		}
	}
	return true
}

func (c *clientConn) enqueue(b []byte) bool {
	select {
	case c.out <- b:
		return true
	case <-c.done:
		return true
	default:
		return false
	}
}

// close tells the client why (a cleartext reason frame) and ends its socket.
func (c *clientConn) close(reason []byte) {
	c.once.Do(func() {
		close(c.done)
		// Off the caller's goroutine: a dead client must not stall the host's read loop.
		go func() {
			// Frames the host queued before it closed go out first, then the reason.
			<-c.drained
			if reason != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = c.write(ctx, append([]byte{sc.KindClose}, reason...))
				cancel()
			}
			close(c.told)
			c.ws.Close(websocket.StatusNormalClosure, "")
		}()
	})
}

func (c *clientConn) write(ctx context.Context, data []byte) error {
	err := c.ws.Write(ctx, websocket.MessageBinary, data)
	if err == nil {
		c.traffic.record(relayOut, len(data))
	}
	return err
}

func (c *clientConn) writer() {
	defer close(c.drained)
	for {
		select {
		case b := <-c.out:
			ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
			err := c.write(ctx, b)
			cancel()
			if err != nil {
				c.close(nil)
				return
			}
		case <-c.done:
			// A host that answers and closes at once (an auth.token refusal) queues the
			// answer just before the close; write what is queued so it is not lost. The whole
			// drain shares one write timeout, so a slow client closed for falling behind still
			// goes promptly.
			ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
			defer cancel()
			for {
				select {
				case b := <-c.out:
					if c.write(ctx, b) != nil {
						return
					}
				default:
					return
				}
			}
		}
	}
}

func (c *clientConn) tamper(dir string, kind byte, payload []byte) [][]byte {
	if kind != sc.KindTransport || c.tDir != dir {
		return [][]byte{payload}
	}
	c.seen[dir]++
	if c.seen[dir] != c.tN {
		return [][]byte{payload}
	}
	switch c.tMode {
	case "flip":
		cp := bytes.Clone(payload)
		cp[len(cp)/2] ^= 1
		return [][]byte{cp}
	case "replay":
		return [][]byte{payload, payload}
	case "drop":
		return nil
	}
	return [][]byte{payload}
}

func (s *Server) clientSocket(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pass, ok := s.spend(q.Get("ticket"))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	h := s.hosts[q.Get("host")]
	s.mu.Unlock()
	// One answer for "no such host" and "not your host", so ids cannot be probed.
	if h == nil || h.owner != pass.owner {
		http.Error(w, "host is not connected", http.StatusNotFound)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(frameLimit)
	c := &clientConn{clientType: classifyClient(r, pass.clientType), traffic: s.traffic, ws: ws, out: make(chan []byte, clientQueue), done: make(chan struct{}), drained: make(chan struct{}), told: make(chan struct{}), seen: map[string]int{}}
	if t := q.Get("tamper"); t != "" && s.TestHooks {
		if mode, rest, ok := strings.Cut(t, "-"); ok {
			if dir, n, ok := strings.Cut(rest, ":"); ok {
				c.tMode, c.tDir = mode, dir
				c.tN, _ = strconv.Atoi(n)
			}
		}
	}
	h.mu.Lock()
	if h.clients == nil {
		h.mu.Unlock()
		http.Error(w, "host is not connected", http.StatusNotFound)
		return
	}
	h.nextID++
	ch := h.nextID
	h.clients[ch] = c
	h.mu.Unlock()
	go c.writer()
	defer func() {
		h.mu.Lock()
		if h.clients != nil {
			delete(h.clients, ch)
		}
		h.mu.Unlock()
		_ = h.frame(ch, sc.KindClose, []byte("client_gone"))
		c.close(nil)
		<-c.told // let the reason reach the client before the socket is torn down
	}()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		// Cancelling a read closes the socket, so wait until the reason has been written.
		select {
		case <-c.done:
			<-c.told
			cancel()
		case <-ctx.Done():
		}
	}()
	for {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			return
		}
		s.traffic.record(relayIn, len(data))
		if typ != websocket.MessageBinary || len(data) < 1 {
			continue
		}
		kind, payload := data[0], data[1:]
		if kind == sc.KindClose {
			return
		}
		for _, p := range c.tamper("c2h", kind, payload) {
			s.Observe(kind, p)
			if h.frame(ch, kind, p) != nil {
				return
			}
		}
	}
}

// ErrNotLoopback: DevAuth was asked to listen where others can reach it.
var ErrNotLoopback = errors.New("--dev (no authentication) only listens on a loopback address")
