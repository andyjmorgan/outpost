// Package server is Outpost's control plane in one process: it accepts each host's outbound
// socket, accepts clients, and relays the clients' encrypted channels to the host they name.
//
// It holds no content keys. What it can see is who is connected, which host a client talks
// to, frame sizes and timing. It never has a method it can run on a host.
package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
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
	// Canary, when set, is searched for in every relayed frame (tests prove it never appears).
	Canary []byte
	// TestHooks allows ?tamper= on client sockets. Never set outside tests.
	TestHooks bool
	Stats     Stats

	mu      sync.Mutex
	hosts   map[string]*hostConn
	tickets map[string]ticket
}

// ticket lets a browser open its socket without putting a bearer token in a URL: short-lived,
// single-use, bound to the account that asked for it.
type ticket struct {
	owner   string
	expires time.Time
}

const ticketTTL = 30 * time.Second

type hostConn struct {
	id, owner   string
	ws          *websocket.Conn
	wmu         sync.Mutex
	hello       atomic.Pointer[safeHello]
	key         atomic.Pointer[string] // the machine's Noise public key (hex), as it announced it
	connectedAt time.Time

	mu      sync.Mutex
	clients map[uint32]*clientConn
	nextID  uint32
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
	ws   *websocket.Conn
	out  chan []byte
	done chan struct{}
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

// Handler is the server's routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /api/v1/config", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, s.Auth.Public()) })
	mux.HandleFunc("GET /api/v1/hosts", s.listHosts)
	mux.HandleFunc("POST /api/v1/devices/enrol", s.enrolDevice)
	mux.HandleFunc("DELETE /api/v1/devices/{id}", s.removeDevice)
	mux.HandleFunc("POST /api/v1/ws-ticket", s.newTicket)
	mux.HandleFunc("GET /api/v1/preferences", s.getPreferences)
	mux.HandleFunc("PUT /api/v1/preferences", s.putPreferences)
	mux.HandleFunc("GET /api/v1/shapes", s.listShapes)
	mux.HandleFunc("POST /api/v1/shapes", s.reportShapes)
	mux.HandleFunc("POST /api/v1/auth/token", s.exchangeToken)
	mux.HandleFunc("GET /api/v1/hosts/connect", s.hostSocket)
	mux.HandleFunc("GET /api/v1/clients/connect", s.clientSocket)
	if s.Web != nil {
		mux.Handle("/", s.Web)
	}
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

// client authenticates a browser request by its bearer token.
func (s *Server) client(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := s.Auth.ClientToken(r.Context(), bearer(r))
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return "", false
	}
	return owner, true
}

func (s *Server) listHosts(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	devices, err := s.Devices.List(r.Context(), owner)
	if err != nil {
		s.logf("listing devices: %v", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	type row struct {
		Device
		Online      bool       `json:"online"`
		ConnectedAt *time.Time `json:"connectedAt,omitempty"`
		// HostKey is the key the machine announced. Browsers pin it the first time they see it.
		HostKey string `json:"hostKey,omitempty"`
	}
	rows := make([]row, 0, len(devices))
	s.mu.Lock()
	for _, d := range devices {
		rw := row{Device: d}
		if h := s.hosts[d.ID]; h != nil && h.owner == owner {
			rw.Online, rw.ConnectedAt = true, &h.connectedAt
			if k := h.key.Load(); k != nil {
				rw.HostKey = *k
			}
			// What the agent reports now is fresher than what it enrolled with.
			if hello := h.hello.Load(); hello != nil {
				rw.OS, rw.Arch, rw.AgentVersion = hello.OS, hello.Arch, hello.AgentVersion
			}
		}
		rows = append(rows, rw)
	}
	s.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	writeJSON(w, map[string]any{"hosts": rows})
}

func validDeviceID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// enrolDevice is what `outpost-host enrol` calls after the device sign-in: it ties the machine's
// id to the signed-in account, with the name the owner will see it under.
func (s *Server) enrolDevice(w http.ResponseWriter, r *http.Request) {
	owner, err := s.Auth.HostToken(r.Context(), bearer(r))
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var body struct {
		DeviceID     string `json:"deviceId"`
		Name         string `json:"name"`
		OS           string `json:"os"`
		Arch         string `json:"arch"`
		AgentVersion string `json:"agentVersion"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body) != nil || !validDeviceID(body.DeviceID) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	clip := func(v string) string { return v[:min(len(v), 64)] }
	err = s.Devices.Enrol(r.Context(), Device{ID: body.DeviceID, Owner: owner, Name: clip(strings.TrimSpace(body.Name)),
		OS: clip(body.OS), Arch: clip(body.Arch), AgentVersion: clip(body.AgentVersion)})
	switch {
	case errors.Is(err, ErrOtherOwner):
		http.Error(w, "this device id belongs to another account", http.StatusConflict)
	case err != nil:
		s.logf("enrolling a device: %v", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
	default:
		name := clip(strings.TrimSpace(body.Name))
		if name == "" {
			name = body.DeviceID
		}
		writeJSON(w, map[string]string{"deviceId": body.DeviceID, "name": name})
	}
}

// removeDevice forgets a machine and drops its socket. The agent stops for good on 4403.
func (s *Server) removeDevice(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	found, err := s.Devices.Remove(r.Context(), owner, id)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	h := s.hosts[id]
	s.mu.Unlock()
	if h != nil && h.owner == owner {
		h.ws.Close(closeRevoked, "device removed")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) newTicket(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	t := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now()
	s.mu.Lock()
	if s.tickets == nil {
		s.tickets = map[string]ticket{}
	}
	for k, v := range s.tickets {
		if now.After(v.expires) {
			delete(s.tickets, k)
		}
	}
	s.tickets[t] = ticket{owner: owner, expires: now.Add(ticketTTL)}
	s.mu.Unlock()
	writeJSON(w, map[string]string{"ticket": t})
}

// exchangeToken is the web client's token endpoint (see TokenExchanger).
func (s *Server) exchangeToken(w http.ResponseWriter, r *http.Request) {
	ex, ok := s.Auth.(TokenExchanger)
	if !ok {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	status, body, err := ex.ExchangeToken(r.Context(), r.PostForm)
	if err != nil {
		s.logf("token exchange: %v", err)
		http.Error(w, "the sign-in service is unreachable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(body)
}

// spend redeems a ticket once.
func (s *Server) spend(t string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.tickets[t]
	delete(s.tickets, t)
	if !ok || time.Now().After(v.expires) {
		return "", false
	}
	return v.owner, true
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
	return h.ws.Write(ctx, typ, b)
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
	h := &hostConn{id: id, owner: owner, ws: ws, clients: map[uint32]*clientConn{}, connectedAt: time.Now().UTC()}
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
	s.hosts[id] = h
	s.mu.Unlock()
	if old != nil {
		old.ws.Close(closeReplaced, "replaced by a newer connection")
	}
	s.logf("host %s connected", id)
	defer func() {
		s.mu.Lock()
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
		s.logf("host %s disconnected", id)
	}()
	for {
		typ, data, err := ws.Read(r.Context())
		if err != nil {
			return
		}
		if typ == websocket.MessageText {
			if !s.hostControl(h, data) {
				return
			}
			continue
		}
		if len(data) < 5 {
			continue
		}
		ch, kind, payload := binary.BigEndian.Uint32(data), data[4], data[5:]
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

// hostControl answers the host's own cleartext JSON-RPC: hello, ping and auth, nothing else.
func (s *Server) hostControl(h *hostConn, data []byte) bool {
	var msg wire.Message
	if json.Unmarshal(data, &msg) != nil || msg.JSONRPC != wire.Version || msg.IsResponse() {
		return true
	}
	switch msg.Method {
	case wire.MethodHostHello:
		var hello safeHello
		if json.Unmarshal(msg.Params, &hello) == nil {
			h.hello.Store(&hello)
		}
	case "host.key":
		var p struct {
			PublicKey string `json:"publicKey"`
		}
		if json.Unmarshal(msg.Params, &p) == nil && len(p.PublicKey) == 64 {
			h.key.Store(&p.PublicKey)
		}
	case wire.MethodHostPing:
		if msg.IsRequest() {
			res, _ := wire.NewResult(msg.ID, wire.HostPingResult{At: time.Now().UTC().Format(time.RFC3339Nano)})
			h.reply(res)
		}
	case wire.MethodHostAuth:
		var p wire.HostAuthParams
		_ = json.Unmarshal(msg.Params, &p)
		if owner, err := s.Auth.HostToken(context.Background(), p.Token); err != nil || owner != h.owner {
			h.reply(wire.NewError(msg.ID, wire.Errorf(401, "token refused")))
			h.ws.Close(closeUnauthorized, "token refused")
			return false
		}
		res, _ := wire.NewResult(msg.ID, struct{}{})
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
			if reason != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = c.ws.Write(ctx, websocket.MessageBinary, append([]byte{sc.KindClose}, reason...))
				cancel()
			}
			close(c.told)
			c.ws.Close(websocket.StatusNormalClosure, "")
		}()
	})
}

func (c *clientConn) writer() {
	for {
		select {
		case b := <-c.out:
			ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
			err := c.ws.Write(ctx, websocket.MessageBinary, b)
			cancel()
			if err != nil {
				c.close(nil)
				return
			}
		case <-c.done:
			return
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
	owner, ok := s.spend(q.Get("ticket"))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	h := s.hosts[q.Get("host")]
	s.mu.Unlock()
	// One answer for "no such host" and "not your host", so ids cannot be probed.
	if h == nil || h.owner != owner {
		http.Error(w, "host is not connected", http.StatusNotFound)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(frameLimit)
	c := &clientConn{ws: ws, out: make(chan []byte, clientQueue), done: make(chan struct{}), told: make(chan struct{}), seen: map[string]int{}}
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
