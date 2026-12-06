// Package server is Outpost's control plane: it accepts each host's outbound socket, accepts
// clients, and relays the clients' encrypted channels to the host they name.
//
// Any number of these processes serve one account store. Each holds the sockets that arrived
// at it; the store records which process holds each machine's socket (cluster.go), and a
// client or machine that arrives at another process is carried to it over the mesh (mesh.go).
//
// It holds no content keys. What it can see is who is connected, which host a client talks
// to, frame sizes and timing. It never has a method it can run on a host.
package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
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
	// closeReplaced stopped the agent for good. It is no longer sent: see closeFenced.
	closeReplaced websocket.StatusCode = 4409
	// closeFenced: a newer connection of this device has taken over, here or at another
	// process. The agent treats it as any other close and connects again, which is right when
	// the newer connection was its own (the usual case: a reconnect, or a move off a process
	// that is being restarted) and keeps a late claim from stopping a healthy machine for good.
	closeFenced websocket.StatusCode = 4410
	// closeGoingAway: this process is stopping. Connect again.
	closeGoingAway websocket.StatusCode = 4411
)

const (
	frameLimit  = 1 << 20
	clientQueue = 1024 // frames waiting for a slow client before its channel is closed
	// clientQueueBytes bounds the same queue by size: room for two of the largest messages a
	// channel carries (securechannel.MaxMessage), not the gigabyte 1024 full frames come to. A
	// client that reads nothing, or slowly on purpose, costs the relay this much at most.
	clientQueueBytes = 64 << 20
	// hostClients is how many channels one machine carries at once: far more than a person's
	// tabs and MCP calls, and a bound on what one account can make the relay hold.
	hostClients = 256
	// hostDials is how many machine-to-machine channels one machine may have dialled at once,
	// open or still looking for their target: each costs the relay a goroutine and a lookup, so
	// a machine that sends dial frames as fast as it can is refused past this many.
	hostDials = 64
	// hostLists is how many github.list requests one machine may have under way: each waits on
	// GitHub off the socket's read loop.
	hostLists    = 8
	writeTimeout = 15 * time.Second
)

// hostSilence is how long a machine's socket may say nothing before it is taken for dead. The
// agent pings every 15 s.
var hostSilence = 75 * time.Second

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
	Logf      func(format string, args ...any)
	// GitHub is the OAuth app accounts connect to start sessions from GitHub (nil: none).
	// Account deletion also revokes a saved grant when the feature is off.
	GitHub   *GitHub
	Keycloak *KeycloakAdmin
	// AccessTokenLifetime bounds how long a previously issued token can survive deletion.
	AccessTokenLifetime time.Duration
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
	// MeshListen is the address this process takes other processes' channels on, and
	// MeshAdvertise how they reach it (host:port). Empty: this process is the only one.
	MeshListen, MeshAdvertise string

	traffic *relayTraffic

	// What this process is to the others (cluster.go).
	startOnce sync.Once
	startErr  error
	pod       Pod
	stop      context.CancelFunc
	housekept chan struct{}
	stats     relayStats
	// holds are the alerts waiting for an app to say the person saw them (alerts.go).
	holds alertHolds
	// meshOpenTime records how long opening a channel on the mesh took, when telemetry is on.
	meshOpenTime atomic.Pointer[func(seconds float64, kind string, failed bool)]
	mesh         *mesh
	// notReady is set as soon as the process is asked to stop; draining once it refuses new
	// sockets.
	notReady, draining atomic.Bool

	mu sync.Mutex
	// hosts are the machine sockets this process holds, each the newest connection of its
	// device as far as this process knows.
	hosts map[string]*hostConn
	// edges are the clients whose socket is here and whose machine is at another process.
	edges map[*edge]struct{}
	// MuxPingEvery and MuxPingTimeout override how a client's v2 socket is checked for life
	// (tests). Zero: every 25 seconds, closed after 10 without an answer.
	MuxPingEvery, MuxPingTimeout time.Duration
	// drainUntil is when a drain's time is up (Unix nanoseconds), once one has begun.
	drainUntil atomic.Int64
	// muxes are the clients' v2 sockets at this process, each with channels to several machines.
	muxes map[*muxSocket]struct{}
	// dirDirty and dirPushing are each account's pending directory push (directoryChanged).
	dirDirty   map[string]bool
	dirPushing map[string]bool
}

// A ticket lets a browser open its socket without putting a bearer token in a URL:
// short-lived, single-use, bound to the account that asked for it. The store keeps its hash,
// so any process can redeem one another issued.
type ticket struct {
	owner      string
	clientType string
	// app is whether it was bought with the account's own app's token (the web client's: a
	// browser, the desktop app, the iOS app), not one another client was issued, which the MCP
	// service forwards. Only an app's socket says a person may be looking (hasApp).
	app bool
}

// ticketOutside is the client type stored for a ticket that was not bought by the account's
// own app. The store keeps one text per ticket and every app's ticket has a type, so no type
// says it: a ticket from a server before this was always stored with one.
const ticketOutside = ""

// client is the kind of client a socket opened with this ticket is. Only the account's own
// app says which it is: anything else is "other", whatever its headers say, so it is never
// taken for a person using an app.
func (t ticket) client(r *http.Request) string {
	if !t.app {
		return "other"
	}
	return classifyClient(r, t.clientType)
}

const ticketTTL = 30 * time.Second

type hostConn struct {
	traffic      *relayTraffic
	push         chan pushAlert
	pushEnabled  bool
	lastPushSeq  int64
	wakesEnabled atomic.Bool
	id, owner    string
	ws           *websocket.Conn
	wmu          sync.Mutex
	hello        atomic.Pointer[safeHello]
	key          atomic.Pointer[string] // the machine's Noise public key (hex), as it announced it
	connectedAt  time.Time
	// gen is the connection's generation in the store: 0 until it has been claimed.
	gen atomic.Int64
	// moved is set when a newer connection took the device over: the machine is still online,
	// so its clients are told to connect again, not that it has gone.
	moved atomic.Bool

	// proof is where this connection stands with host.prove (proofPending, …); provenKey is
	// the key it proved.
	proof     atomic.Int32
	provenKey atomic.Pointer[[]byte]
	// keyless is set, for a connection whose agent cannot prove a key, when its device has
	// never proved one (Server.proven).
	keyless atomic.Bool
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
	// dialing counts the dials whose target is still being looked for or that are carried over
	// the mesh (connectLink), and listing the github.list requests under way.
	dialing, listing atomic.Int32
}

// safeHello is the part of host.hello the control plane keeps. Hostname, user and home are
// never sent to it: a paired client reads them from host.info, inside the encryption.
type safeHello struct {
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	AgentVersion string `json:"agentVersion"`
	Protocol     int64  `json:"protocol"`
	// Capabilities are what the agent says it can do. The relay acts on clearedCapability.
	Capabilities []string `json:"capabilities"`
}

// clearedCapability is listed by an agent that reports when a pending request is answered or
// goes away (host.lifecycle with attention "cleared").
const clearedCapability = "host.lifecycle.cleared"

// clears reports whether the machine's agent says when a request needs nobody any more.
func (h *hostConn) clears() bool {
	hello := h.hello.Load()
	return hello != nil && slices.Contains(hello.Capabilities, clearedCapability)
}

// clientWire is where a client's frames are written: its websocket, or the mesh stream to the
// process that has its websocket.
type clientWire interface {
	// send writes one frame (kind and payload).
	send(ctx context.Context, frame []byte) error
	// end closes the client's socket normally, after everything sent.
	end()
}

type wsWire struct{ ws *websocket.Conn }

func (w wsWire) send(ctx context.Context, frame []byte) error {
	return w.ws.Write(ctx, websocket.MessageBinary, frame)
}
func (w wsWire) end() { w.ws.Close(websocket.StatusNormalClosure, "") }

type clientConn struct {
	clientType string
	traffic    *relayTraffic
	wire       clientWire
	out        chan []byte
	// queued is the bytes waiting in out.
	queued atomic.Int64
	done   chan struct{}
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
func (s *Server) spend(ctx context.Context, t string) (ticket, bool) {
	if t == "" {
		return ticket{}, false
	}
	hash := sha256.Sum256([]byte(t))
	owner, clientType, ok, err := s.Devices.SpendTicket(ctx, hash[:])
	if err != nil || !ok {
		return ticket{}, false
	}
	return ticket{owner: owner, clientType: clientType, app: clientType != ticketOutside}, true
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
	if s.draining.Load() {
		// The agent tries again and reaches a process that is staying.
		http.Error(w, "this server is restarting", http.StatusServiceUnavailable)
		return
	}
	dev, err := s.Devices.Get(r.Context(), id)
	if err == nil && dev == nil && s.AutoEnrol {
		err = s.Devices.Enrol(r.Context(), Device{ID: id, Owner: owner})
		dev = &Device{ID: id, Owner: owner}
	}
	switch {
	case errors.Is(err, ErrTooManyDevices):
		http.Error(w, "this account has as many machines as it may", http.StatusForbidden)
		return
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
	// A device with a proven key and a live connection, at any process, is only taken over by a
	// connection that proves the same key: until then the new one waits, unregistered, so
	// another machine cannot take the device id over. Otherwise the newer connection wins at
	// once, as it always has, and proves its key alongside.
	gen, waiting, err := s.Devices.Connect(r.Context(), owner, id, s.pod.ID)
	switch {
	case errors.Is(err, ErrNotEnrolled):
		ws.Close(closeRevoked, "device removed")
		return
	case err != nil:
		// Not a removal: a storage hiccup must not tell the agent to stop for good.
		ws.Close(websocket.StatusTryAgainLater, "storage error")
		return
	}
	h.gen.Store(gen)
	if !waiting {
		s.register(h)
	}
	defer func() {
		s.mu.Lock()
		h.gone = true
		if s.hosts[id] == h {
			delete(s.hosts, id)
		}
		s.mu.Unlock()
		reason := sc.ReasonHostGone
		if h.moved.Load() {
			reason = sc.ReasonRelayMoved
		}
		h.dropClients(reason)
		h.dropLinks()
		if gen := h.gen.Load(); gen != 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.Devices.Release(ctx, id, s.pod.ID, gen)
			cancel()
		}
		s.logf("host %s disconnected", id)
	}()
	// Look again now that the socket is registered. A removal that landed between the first
	// look and the registration found nothing to close, so without this the machine would
	// stay reachable after its owner was told it was gone. removeDevice deletes the row before
	// the socket's process is told, and this looks at the row after the socket is in the map,
	// so one of the two always sees the other.
	if !waiting {
		dev, err = s.Devices.Get(r.Context(), id)
		switch {
		case err != nil:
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
	go s.proveHost(r.Context(), h, waiting)
	for {
		// A machine that says nothing for this long is gone, whatever its socket looks like:
		// without this a half-open socket would keep the machine listed as connected here.
		rctx, alive := context.WithTimeout(r.Context(), hostSilence)
		typ, data, err := ws.Read(rctx)
		silent := rctx.Err() == context.DeadlineExceeded
		alive()
		if err != nil {
			if silent {
				s.stats.closes[closedSilent].Add(1)
				s.logf("host %s said nothing for %s: taken for dead", id, hostSilence)
			}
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

// register makes h the connection this process holds for its device. One it held before is
// older: it is fenced.
func (s *Server) register(h *hostConn) {
	s.mu.Lock()
	loser := s.place(h)
	s.mu.Unlock()
	if loser != nil {
		s.fence(loser)
	}
}

// place puts h in the map, with s.mu held, unless the connection already there is a newer one
// of the device. It returns whichever of the two lost, to be fenced, or nil.
func (s *Server) place(h *hostConn) *hostConn {
	if s.hosts == nil {
		s.hosts = map[string]*hostConn{}
	}
	old := s.hosts[h.id]
	if old != nil && old != h && old.gen.Load() > h.gen.Load() {
		return h
	}
	s.hosts[h.id] = h
	if old == h {
		return nil
	}
	return old
}

// local is the connection this process holds for the device at generation gen, or nil.
func (s *Server) local(id string, gen int64) *hostConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.hosts[id]; h != nil && h.gen.Load() == gen {
		return h
	}
	return nil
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
	s.stats.closes[closedRevoked].Add(1)
	// Not waited for: this is called from the goroutine every cluster event comes through.
	go h.ws.Close(closeRevoked, "device removed")
}

// fence drops a socket a newer connection of its device has replaced, here or at another
// process. The machine is still online, on that connection, so its clients are told to
// connect again at once.
func (s *Server) fence(h *hostConn) {
	s.mu.Lock()
	if s.hosts[h.id] == h {
		delete(s.hosts, h.id)
	}
	s.mu.Unlock()
	if h.moved.Swap(true) {
		return
	}
	s.stats.closes[closedFenced].Add(1)
	s.logf("host %s: a newer connection has taken over", h.id)
	// The clients first: closing the socket waits for the agent's reply to the close frame.
	h.dropClients(sc.ReasonRelayMoved)
	h.dropLinks()
	go h.ws.Close(closeFenced, "a newer connection of this device has taken over")
}

// dropClients ends every client channel of a machine whose socket is going, and takes no more.
func (h *hostConn) dropClients(reason string) {
	h.mu.Lock()
	clients := h.clients
	h.clients = nil
	h.mu.Unlock()
	for _, c := range clients {
		c.close([]byte(reason))
	}
}

// note records what a claimed connection said about itself, for the processes that do not
// hold it (the Machines page is answered from the store).
func (s *Server) note(h *hostConn, n ConnNote) {
	gen := h.gen.Load()
	if gen == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Devices.NoteConn(ctx, h.id, s.pod.ID, gen, n); err != nil {
		s.logf("host %s: recording its connection: %v", h.id, err)
	}
}

// proven reports whether h is the connection that speaks for its device: the one this process
// holds for it, with its key proved (host.prove). One still waiting to prove its key may be
// refused, and one that never proves it may be another machine with the device's id and a
// token of the account, so neither is told the device's wakes or handed anything of the
// account's.
//
// An agent from before host.prove cannot prove a key. It still speaks for a device that has
// never proved one (keyless), as it did before there was anything to prove. Once a device has
// proved a key, a connection that says it cannot is not believed.
func (s *Server) proven(h *hostConn) bool {
	s.mu.Lock()
	registered := s.hosts[h.id] == h
	s.mu.Unlock()
	if !registered {
		return false
	}
	p := h.proof.Load()
	return p == proofOK || (p == proofUnsupported && h.keyless.Load())
}

// errNotProven answers a request that needs a proven connection.
var errNotProven = wire.Errorf(403, "this connection has not proved its machine's key yet; if it stays this way, update Outpost on the machine")

// hostControl answers the host's own cleartext JSON-RPC: hello, its key, wakes, ping and auth,
// nothing else. The account's GitHub token and listings and the device's wakes are for a
// proven connection only.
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
			s.note(h, ConnNote{Hello: &hello})
		}
	case wire.MethodHostKey:
		var p wire.HostKeyParams
		if json.Unmarshal(msg.Params, &p) == nil && len(p.PublicKey) == 64 {
			h.key.Store(&p.PublicKey)
			s.note(h, ConnNote{Key: &p.PublicKey})
		}
	case wire.MethodHostWakeReady:
		h.wakesEnabled.Store(true)
		s.deliverWakes(h)
	case wire.MethodHostWakeSet, wire.MethodHostWakeClear, wire.MethodGithubToken, wire.MethodGithubList:
		if !s.proven(h) {
			if msg.IsRequest() {
				h.reply(wire.NewError(msg.ID, errNotProven))
			}
			return true
		}
		switch msg.Method {
		case wire.MethodGithubToken:
			s.githubToken(h, &msg)
		case wire.MethodGithubList:
			s.githubList(h, &msg)
		default:
			s.changeWake(h, &msg)
		}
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
	n := int64(len(b))
	// One frame always fits an empty queue; past that the queue is full by size as well as by
	// count.
	if c.queued.Add(n) > clientQueueBytes && c.queued.Load() > n {
		c.queued.Add(-n)
		return false
	}
	select {
	case c.out <- b:
		return true
	case <-c.done:
		c.queued.Add(-n)
		return true
	default:
		c.queued.Add(-n)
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
			c.wire.end()
		}()
	})
}

func (c *clientConn) write(ctx context.Context, data []byte) error {
	err := c.wire.send(ctx, data)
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
			c.queued.Add(-int64(len(b)))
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
					c.queued.Add(-int64(len(b)))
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
	// Before the ticket is spent: the client tries again at another process with the same one.
	if s.draining.Load() {
		http.Error(w, "this server is restarting", http.StatusServiceUnavailable)
		return
	}
	pass, ok := s.spend(r.Context(), q.Get("ticket"))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	// One answer for "no such host" and "not your host", so ids cannot be probed.
	gone := func() { http.Error(w, "host is not connected", http.StatusNotFound) }
	id := q.Get("host")
	clientType := pass.client(r)
	// The machine may move between the look and the attempt: look once more.
	for attempt := 0; ; attempt++ {
		route, err := s.Devices.Route(r.Context(), id)
		if err != nil {
			http.Error(w, "storage error", http.StatusInternalServerError)
			return
		}
		if route == nil || route.Owner != pass.owner {
			gone()
			return
		}
		if route.Pod.ID == s.pod.ID {
			if h := s.local(id, route.Gen); h != nil && h.owner == pass.owner {
				s.localClient(w, r, h, clientType)
				return
			}
		} else if up, err := s.mesh.open(r.Context(), route, meshClient, id, "", clientType); err == nil {
			s.spliceClient(w, r, up)
			return
		}
		if attempt == 1 {
			gone()
			return
		}
	}
}

// localClient serves a client whose machine's socket is at this process.
func (s *Server) localClient(w http.ResponseWriter, r *http.Request, h *hostConn, clientType string) {
	c := newClientConn(s.traffic, clientType)
	if t := r.URL.Query().Get("tamper"); t != "" && s.TestHooks {
		if mode, rest, ok := strings.Cut(t, "-"); ok {
			if dir, n, ok := strings.Cut(rest, ":"); ok {
				c.tMode, c.tDir = mode, dir
				c.tN, _ = strconv.Atoi(n)
			}
		}
	}
	ch, ok := h.attach(c)
	if !ok {
		http.Error(w, "host is not connected", http.StatusNotFound)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		h.detach(ch, c)
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(frameLimit)
	c.wire = wsWire{ws}
	s.carryClient(r.Context(), h, ch, c, func(ctx context.Context) ([]byte, error) {
		for {
			typ, data, err := ws.Read(ctx)
			if err != nil {
				return nil, err
			}
			s.traffic.record(relayIn, len(data))
			if typ == websocket.MessageBinary && len(data) >= 1 {
				return data, nil
			}
		}
	})
}

func newClientConn(traffic *relayTraffic, clientType string) *clientConn {
	return &clientConn{clientType: clientType, traffic: traffic, out: make(chan []byte, clientQueue), done: make(chan struct{}),
		drained: make(chan struct{}), told: make(chan struct{}), seen: map[string]int{}}
}

// attach gives c a channel on the machine; false when the machine's socket has gone, or it
// already carries as many channels as one machine may.
func (h *hostConn) attach(c *clientConn) (uint32, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.clients == nil || len(h.clients) >= hostClients {
		return 0, false
	}
	h.nextID++
	h.clients[h.nextID] = c
	return h.nextID, true
}

func (h *hostConn) detach(ch uint32, c *clientConn) {
	h.mu.Lock()
	if h.clients != nil && h.clients[ch] == c {
		delete(h.clients, ch)
	}
	h.mu.Unlock()
}

// carryClient carries one attached client's channel until either side ends it: next returns
// the client's next frame (kind and payload). c.wire must be set.
func (s *Server) carryClient(ctx context.Context, h *hostConn, ch uint32, c *clientConn, next func(context.Context) ([]byte, error)) {
	go c.writer()
	defer func() {
		h.detach(ch, c)
		_ = h.frame(ch, sc.KindClose, []byte("client_gone"))
		c.close(nil)
		<-c.told // let the reason reach the client before the socket is torn down
	}()
	ctx, cancel := context.WithCancel(ctx)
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
		data, err := next(ctx)
		if err != nil {
			return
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

// edge is a client whose socket is at this process and whose machine is at another: its
// frames are carried over the mesh, unread.
type edge struct {
	ws   *websocket.Conn
	up   *meshStream
	once sync.Once
}

// kick ends an edge client's socket with a reason, as the machine's process would.
func (e *edge) kick(reason string) {
	e.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = e.ws.Write(ctx, websocket.MessageBinary, append([]byte{sc.KindClose}, reason...))
		// The mesh channel first: closing the socket waits for the client to answer.
		e.up.close()
		e.ws.Close(websocket.StatusNormalClosure, "")
	})
}

// spliceClient serves a client whose machine's socket is at another process: up is the
// channel that process opened for it.
func (s *Server) spliceClient(w http.ResponseWriter, r *http.Request, up *meshStream) {
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		up.close()
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(frameLimit)
	e := &edge{ws: ws, up: up}
	s.mu.Lock()
	if s.edges == nil {
		s.edges = map[*edge]struct{}{}
	}
	s.edges[e] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.edges, e)
		s.mu.Unlock()
	}()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	down := make(chan struct{})
	go func() {
		// What the machine's process sends, in order; its reason frame is the last of it.
		defer close(down)
		for {
			frame, err := up.recv()
			if err != nil {
				break
			}
			wctx, done := context.WithTimeout(ctx, writeTimeout)
			err = ws.Write(wctx, websocket.MessageBinary, frame)
			done()
			if err != nil {
				break
			}
			s.traffic.record(relayOut, len(frame))
		}
		e.once.Do(func() {
			up.close()
			ws.Close(websocket.StatusNormalClosure, "")
		})
		cancel()
	}()
	for {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			break
		}
		s.traffic.record(relayIn, len(data))
		if typ != websocket.MessageBinary || len(data) < 1 {
			continue
		}
		if data[0] == sc.KindClose || up.send(data) != nil {
			break
		}
	}
	up.close()
	<-down
}

// ErrNotLoopback: DevAuth was asked to listen where others can reach it.
var ErrNotLoopback = errors.New("--dev (no authentication) only listens on a loopback address")
