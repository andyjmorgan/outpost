package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// The client's one socket (API v2), the only way a client reaches a machine through the relay.
// A client opens a single socket to the relay and reaches each of its machines on a channel of
// it. (API v1 took a socket per machine; it is gone.) A channel's frames carry the channel's
// number in front, the way a machine's socket carries its clients:
//
//	[channel u32 big-endian][kind][payload]
//
// The client picks the number and opens the channel by naming the machine in a dial frame;
// what follows on the channel is the open, the handshake and the records, which the relay
// cannot read. A
// close frame from either side ends the channel and leaves the socket open. Text messages
// are JSON-RPC 2.0 between the client and the relay itself. docs/contract.md section 14 is the contract.

const (
	// MuxProtocol is the version relay.hello announces.
	MuxProtocol = 1
	// muxMaxChannels is how many channels one socket may have open at once.
	muxMaxChannels = 64
	// muxQueue, muxChanBytes and muxSocketBytes are how much of what a client sent may wait
	// for its machines before a channel is closed for falling behind: frames and bytes for one
	// channel, bytes for the whole socket. The socket's read loop never waits for a machine.
	muxQueue       = 256
	muxChanBytes   = 4 << 20
	muxSocketBytes = 32 << 20
	// muxMaxServing is how many channels of one socket may be on their way up or down at
	// once, those the client has already closed included.
	muxMaxServing = 2 * muxMaxChannels
	// muxControlLimit is the longest message the relay reads from the client for itself.
	muxControlLimit = 4 << 10
	// muxRefusing is how many refused dials of one socket may wait to be told. A client that
	// dials faster than it reads its refusals has its socket closed.
	muxRefusing = muxMaxChannels

	// DefaultMaxClientSockets is how many client sockets one account may have open at one
	// process at once, unless Server.MaxClientSockets says otherwise. A browser tab, the
	// desktop app and the phone hold one each; the MCP service opens one per machine per
	// tool call.
	DefaultMaxClientSockets = 64

	// MethodRelayRelocate asks the client to open a new socket and move its channels to it:
	// the process this one is at is about to stop.
	MethodRelayRelocate = "relay.relocate"
	// MethodRelayPing is a request the client may send to find out whether the socket is alive.
	MethodRelayPing = "relay.ping"
)

// How often the relay pings a client's socket, and how long it waits for the answer before
// it closes the socket (Server.MuxPingEvery and MuxPingTimeout, when they are not set).
const muxPingEvery, muxPingTimeout = 25 * time.Second, 10 * time.Second

// RelayHelloParams is what the relay says first on a client's socket.
type RelayHelloParams struct {
	Protocol    int `json:"protocol"`
	MaxChannels int `json:"maxChannels"`
}

// RelayRelocateParams is how long the client has to move to a new socket.
type RelayRelocateParams struct {
	WithinSeconds int64 `json:"withinSeconds"`
}

type muxDial struct {
	Host string `json:"host"`
}

// muxSocket is one client's socket.
type muxSocket struct {
	s          *Server
	ws         *websocket.Conn
	owner      string
	clientType string
	ctx        context.Context
	cancel     context.CancelFunc
	serving    sync.WaitGroup
	// replies are the relay's answers to the client's own requests, written by one goroutine.
	replies chan *wire.Message
	// refusals are the close frames for dials refused before they were served, written by
	// one goroutine (refuse).
	refusals chan []byte
	// tamper is ?tamper= on the socket, for tests (Server.TestHooks): every channel to a machine
	// at this process is damaged as it says (clientConn.setTamper).
	tamper string

	mu    sync.Mutex
	chans map[uint32]*muxChan
	// last is the highest channel number dialled: numbers only go up, so a frame that is late
	// for a channel that has ended is never taken for a new one.
	last uint32
	// active counts the channels being served, and queued the bytes waiting in their queues.
	active int
	queued int
}

// muxChan is one channel of a socket: one machine, as that client sees it.
type muxChan struct {
	m      *muxSocket
	id     uint32
	in     chan []byte // the client's frames: kind and payload
	ctx    context.Context
	cancel context.CancelFunc
	// wmu is held for each write. dead is set under it once the channel has ended, by the
	// frame that closed it or by finish: nothing is written for the channel after that.
	wmu  sync.Mutex
	dead atomic.Bool
	// fromClient is set when the client ended the channel: it is not told what it said.
	fromClient atomic.Bool
	// kicked is set once the read loop has ended the channel for falling behind, so a client
	// that keeps sending on it starts no more than one kick.
	kicked atomic.Bool
	// queued is the bytes waiting in in, with m.mu held.
	queued int
	// held counts the same bytes, and the frame being written to the machine, against the
	// account (held.go). lent is that frame's size: only the goroutine serving the channel
	// uses it.
	held *heldQueue
	lent int

	mu sync.Mutex
	cc *clientConn // set once attached to a machine held by this process
}

// muxWire is a channel as the machine's side writes to it.
type muxWire struct{ c *muxChan }

func (w muxWire) send(ctx context.Context, frame []byte) error { return w.c.write(ctx, frame) }

// end is called when the machine's side has finished with the channel. If nothing has told
// the client so (the machine's socket stopped taking frames), it is told here: a channel never
// ends on the client without a close frame, unless the client ended it.
func (w muxWire) end() { w.c.finish(sc.ReasonHostGone) }

// write sends one frame (kind and payload) to the client on this channel. A close frame is
// the channel's last.
func (c *muxChan) write(ctx context.Context, frame []byte) error {
	c.wmu.Lock()
	if c.dead.Load() {
		c.wmu.Unlock()
		return io.ErrClosedPipe
	}
	err := c.m.ws.Write(ctx, websocket.MessageBinary, sc.OnChannel(c.id, frame))
	last := err == nil && len(frame) > 0 && frame[0] == sc.KindClose
	if last {
		c.dead.Store(true)
	}
	c.wmu.Unlock()
	if err != nil {
		// The socket is going, and with it every channel.
		c.m.cancel()
	}
	if last {
		c.ended()
	}
	return err
}

// finish ends the channel, telling the client why unless it already knows: it ended the
// channel itself, was told by the frame that closed it, or its socket has gone. An empty
// reason says nothing.
func (c *muxChan) finish(reason string) {
	c.wmu.Lock()
	if c.dead.Load() {
		c.wmu.Unlock()
		return
	}
	if reason != "" && !c.fromClient.Load() && c.m.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = c.m.ws.Write(ctx, websocket.MessageBinary, sc.Frame(c.id, sc.KindClose, []byte(reason)))
		cancel()
	}
	c.dead.Store(true)
	c.wmu.Unlock()
	c.ended()
}

// ended runs once, when the channel has just been marked dead.
func (c *muxChan) ended() {
	c.cancel()
	c.m.mu.Lock()
	if c.m.chans[c.id] == c {
		delete(c.m.chans, c.id)
	}
	c.m.mu.Unlock()
	c.m.s.stats.muxChannels.Add(-1)
}

// release ends the channel without a word to the client.
func (c *muxChan) release() { c.finish("") }

// kick ends the channel from the relay's side, whatever state it is in. What it returns is
// closed once the client has been told. It may wait for a write: not for the read loop.
func (c *muxChan) kick(reason string) <-chan struct{} {
	c.mu.Lock()
	cc := c.cc
	c.mu.Unlock()
	if cc != nil {
		// What the machine already sent goes out first, then the reason.
		cc.close([]byte(reason))
		return cc.told
	}
	c.finish(reason)
	done := make(chan struct{})
	close(done)
	return done
}

// next is the client's next frame on the channel. A channel the relay ended gives up what is
// still waiting; one the client ended is read to its close frame.
func (c *muxChan) next(ctx context.Context) ([]byte, error) {
	// The frame handed out last has been written by now: it was held until then.
	c.held.sub(c.lent)
	c.lent = 0
	if ctx.Err() != nil || (c.ctx.Err() != nil && !c.fromClient.Load()) {
		return nil, io.EOF
	}
	select {
	case b := <-c.in:
		return c.took(b), nil
	default:
	}
	select {
	case b := <-c.in:
		return c.took(b), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.ctx.Done():
		return nil, io.EOF
	}
}

func (c *muxChan) took(b []byte) []byte {
	c.m.mu.Lock()
	c.queued -= len(b)
	c.m.queued -= len(b)
	c.m.mu.Unlock()
	c.lent = len(b)
	return b
}

// shed closes the channel as one that fell behind and drops what the client queued for its
// machine. It is how a limit on what is held closes a channel from this side (held.go).
func (c *muxChan) shed() {
	// Nothing more is queued: the count is closed already, so the read loop adds nothing.
	c.m.mu.Lock()
	for more := true; more; {
		select {
		case b := <-c.in:
			// No more than is still counted: a channel that has since ended gave it all back.
			n := min(len(b), c.queued)
			c.queued -= n
			c.m.queued -= n
		default:
			more = false
		}
	}
	c.m.mu.Unlock()
	if c.kicked.CompareAndSwap(false, true) {
		c.kick(sc.ReasonBackpressure)
	}
}

func (s *Server) muxSocket(w http.ResponseWriter, r *http.Request) {
	// Before the ticket is spent: the client tries again at another process with the same one.
	if s.draining.Load() {
		http.Error(w, "this server is restarting", http.StatusServiceUnavailable)
		return
	}
	// Near the memory limit, likewise before the ticket is spent (memshed.go).
	if s.shed(w, shedClient) {
		return
	}
	pass, ok := s.spend(r.Context(), r.URL.Query().Get("ticket"))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !s.holdSocket(pass.owner) {
		// Never more than the account's tickets, each a row in the store: no rate limit needed.
		s.logf("relay: refused a client socket: the account is at its limit at this process")
		http.Error(w, "too many connections for this account", http.StatusTooManyRequests)
		return
	}
	defer s.dropSocket(pass.owner)
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(frameLimit + 4)
	ctx, cancel := context.WithCancel(r.Context())
	m := &muxSocket{s: s, ws: ws, owner: pass.owner, clientType: pass.client(r), ctx: ctx, cancel: cancel,
		chans: map[uint32]*muxChan{}, replies: make(chan *wire.Message, 8),
		refusals: make(chan []byte, muxRefusing)}
	if s.TestHooks {
		m.tamper = r.URL.Query().Get("tamper")
	}
	s.mu.Lock()
	if s.muxes == nil {
		s.muxes = map[*muxSocket]struct{}{}
	}
	s.muxes[m] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.muxes, m)
		s.mu.Unlock()
		// Every channel ends with the socket; each tells its machine the client has gone.
		cancel()
		m.serving.Wait()
	}()
	// Catch deletion between spending the ticket and registering this socket.
	if deleted, err := s.Devices.RevokedOwners(ctx, []string{pass.owner}); err != nil || len(deleted) != 0 {
		return
	}
	if m.notify(sc.MethodRelayHello, RelayHelloParams{Protocol: MuxProtocol, MaxChannels: muxMaxChannels}) != nil {
		return
	}
	go m.keepAlive()
	go m.answer()
	go m.refuse()
	// A drain that began while this socket was being accepted did not see it.
	if until := s.drainUntil.Load(); s.draining.Load() && until != 0 {
		go m.relocate(max(time.Until(time.Unix(0, until)), 0))
	}
	for {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			return
		}
		if typ == websocket.MessageText {
			s.traffic.record(controlIn, len(data))
			m.control(data)
			continue
		}
		s.traffic.record(relayIn, len(data))
		ch, frame, valid := sc.OffChannel(data)
		if !valid {
			continue
		}
		kind := frame[0]
		if kind == sc.KindDial {
			if !m.dial(ch, frame[1:]) {
				ws.Close(websocket.StatusPolicyViolation, "channel numbers must go up, from 1")
				return
			}
			continue
		}
		m.mu.Lock()
		c := m.chans[ch]
		if c == nil {
			// Late for a channel that has ended.
			m.mu.Unlock()
			continue
		}
		if kind == sc.KindClose {
			// The number is free of the channel from here; the frame follows what was sent
			// before it to the machine.
			c.fromClient.Store(true)
			delete(m.chans, ch)
		}
		ok := c.queued+len(frame) <= muxChanBytes && m.queued+len(frame) <= muxSocketBytes
		// A channel that has ended, or was just closed for what the account or the process
		// holds (shed), keeps nothing more; whoever closed it tells the client.
		if ok && c.held.add(len(frame)) {
			select {
			case c.in <- frame:
				c.queued += len(frame)
				m.queued += len(frame)
			default:
				c.held.sub(len(frame))
				ok = false
			}
		}
		m.mu.Unlock()
		if !ok && c.kicked.CompareAndSwap(false, true) {
			go c.kick(sc.ReasonBackpressure)
		}
	}
}

// holdSocket counts a new client socket against its account's limit at this process. False
// when the account already has as many as it may.
func (s *Server) holdSocket(owner string) bool {
	limit := s.MaxClientSockets
	if limit == 0 {
		limit = DefaultMaxClientSockets
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit > 0 && s.muxOwners[owner] >= limit {
		return false
	}
	if s.muxOwners == nil {
		s.muxOwners = map[string]int{}
	}
	s.muxOwners[owner]++
	return true
}

// dropSocket gives back what holdSocket took.
func (s *Server) dropSocket(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.muxOwners[owner] <= 1 {
		delete(s.muxOwners, owner)
	} else {
		s.muxOwners[owner]--
	}
}

// refuse writes the close frames of dials refused before they were served, one at a time,
// so refusals cost the relay a slot in a queue and not a goroutine each.
func (m *muxSocket) refuse() {
	for {
		select {
		case <-m.ctx.Done():
			return
		case frame := <-m.refusals:
			// As long as a channel's own close may wait (muxChan.finish).
			ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
			err := m.ws.Write(ctx, websocket.MessageBinary, frame)
			cancel()
			if err != nil {
				m.cancel()
				return
			}
		}
	}
}

// answer writes the relay's replies to the client's own requests.
func (m *muxSocket) answer() {
	for {
		select {
		case <-m.ctx.Done():
			return
		case reply := <-m.replies:
			if m.send(reply) != nil {
				return
			}
		}
	}
}

// keepAlive closes a socket whose other end has stopped answering: with no channel open
// nothing else would notice.
func (m *muxSocket) keepAlive() {
	every, timeout := m.s.MuxPingEvery, m.s.MuxPingTimeout
	if every <= 0 {
		every = muxPingEvery
	}
	if timeout <= 0 {
		timeout = muxPingTimeout
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
			ctx, cancel := context.WithTimeout(m.ctx, timeout)
			err := m.ws.Ping(ctx)
			cancel()
			if err != nil {
				m.cancel()
				return
			}
		}
	}
}

func (m *muxSocket) send(msg *wire.Message) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(m.ctx, writeTimeout)
	defer cancel()
	if err = m.ws.Write(ctx, websocket.MessageText, data); err == nil {
		m.s.traffic.record(controlOut, len(data))
	}
	return err
}

func (m *muxSocket) notify(method string, params any) error {
	msg, err := wire.NewNotification(method, params)
	if err != nil {
		return err
	}
	return m.send(msg)
}

// control answers what the client asks of the relay itself.
func (m *muxSocket) control(data []byte) {
	var msg wire.Message
	if len(data) > muxControlLimit || json.Unmarshal(data, &msg) != nil || msg.JSONRPC != wire.Version || !msg.IsRequest() {
		return
	}
	var reply *wire.Message
	if msg.Method == MethodRelayPing {
		reply, _ = wire.NewResult(msg.ID, struct{}{})
	} else {
		reply = wire.NewError(msg.ID, wire.Errorf(wire.CodeMethodNotFound, "unknown method %q", msg.Method))
	}
	if reply != nil {
		// A client that asks faster than it reads loses answers, not the relay's memory.
		select {
		case m.replies <- reply:
		default:
		}
	}
}

// dial opens channel ch to the machine the payload names. False when the client broke the
// numbering, which ends the socket: nothing after that can be told apart.
func (m *muxSocket) dial(ch uint32, payload []byte) bool {
	m.mu.Lock()
	if ch == 0 || ch <= m.last {
		m.mu.Unlock()
		return false
	}
	m.last = ch
	var d muxDial
	reason := ""
	switch {
	case len(m.chans) >= muxMaxChannels || m.active >= muxMaxServing:
		reason = sc.ReasonTooManyChannels
	case json.Unmarshal(payload, &d) != nil || !validDeviceID(d.Host):
		reason = sc.ReasonProtocolError
	}
	if reason != "" {
		m.mu.Unlock()
		m.s.stats.muxDials[1].Add(1)
		// Not on the read loop: the write may wait behind another channel's. Nothing was
		// set up for the channel, and a client that does not read its refusals loses the socket.
		select {
		case m.refusals <- sc.Frame(ch, sc.KindClose, []byte(reason)):
			return true
		default:
			m.ws.Close(websocket.StatusPolicyViolation, "too many refused channels waiting")
			m.cancel()
			return true
		}
	}
	ctx, cancel := context.WithCancel(m.ctx)
	c := &muxChan{m: m, id: ch, in: make(chan []byte, muxQueue), ctx: ctx, cancel: cancel}
	c.held = m.s.heldOpen(m.owner, heldMachine, c.shed)
	m.chans[ch] = c
	m.active++
	m.mu.Unlock()
	m.s.stats.muxChannels.Add(1)
	m.serving.Go(func() { m.serve(c, d.Host) })
	return true
}

// serve finds the machine and carries the channel until either side ends it.
func (m *muxSocket) serve(c *muxChan, host string) {
	s := m.s
	defer func() {
		c.release()
		// Nothing reads the queue any more, and nothing is added to a channel that has ended.
		m.mu.Lock()
		m.queued -= c.queued
		c.queued = 0
		m.active--
		m.mu.Unlock()
		c.held.end()
	}()
	refuse := func(reason string) {
		s.stats.muxDials[1].Add(1)
		c.finish(reason)
	}
	if s.draining.Load() {
		// The client has been asked to move: this belongs on its new socket.
		refuse(sc.ReasonRelayMoved)
		return
	}
	// The machine may move between the look and the attempt: look once more.
	for attempt := 0; ; attempt++ {
		route, err := s.Devices.Route(c.ctx, host)
		if err != nil {
			if c.ctx.Err() == nil {
				refuse(sc.ReasonRelayUnavailable)
			}
			return
		}
		// One answer for "no such machine", "not yours" and "not connected", so ids cannot be probed.
		if route == nil || route.Owner != m.owner {
			refuse(sc.ReasonHostOffline)
			return
		}
		if route.Pod.ID == s.pod.ID {
			if h := s.local(host, route.Gen); h != nil && h.owner == m.owner {
				cc := newClientConn(s.traffic, m.clientType)
				cc.wire = muxWire{c}
				if m.tamper != "" {
					cc.setTamper(m.tamper)
				}
				if ch, ok := h.attach(cc); ok {
					c.mu.Lock()
					c.cc = cc
					c.mu.Unlock()
					s.stats.muxDials[0].Add(1)
					s.carryClient(c.ctx, h, ch, cc, c.next)
					return
				}
			}
		} else if up, err := s.mesh.open(c.ctx, route, meshClient, host, "", m.clientType); err == nil {
			s.stats.muxDials[0].Add(1)
			c.splice(up)
			return
		}
		if attempt == 1 {
			refuse(sc.ReasonHostOffline)
			return
		}
	}
}

// splice carries a channel whose machine's socket is at another process: up is the channel
// that process opened for it.
func (c *muxChan) splice(up *meshStream) {
	s := c.m.s
	down := make(chan struct{})
	go func() {
		// What the machine's process sends, in order; its reason frame is the last of it.
		defer close(down)
		for {
			frame, err := up.recv()
			if err != nil {
				break
			}
			ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
			err = c.write(ctx, frame)
			cancel()
			if err != nil {
				break
			}
			s.traffic.record(relayOut, len(frame))
		}
		// The other process went without a reason, unless the channel has already ended.
		c.finish(sc.ReasonHostGone)
	}()
	// A send waiting on the other process is not left waiting once the channel has ended.
	stop := context.AfterFunc(c.ctx, func() {
		if !c.fromClient.Load() {
			up.close()
		}
	})
	defer stop()
	for {
		b, err := c.next(c.ctx)
		if err != nil || b[0] == sc.KindClose {
			// The client's doing, or the channel has ended: there is nothing to tell it.
			c.release()
			break
		}
		if up.send(b) != nil {
			break
		}
	}
	up.close()
	<-down
}

// relocate asks the client to move to a new socket at another process.
func (m *muxSocket) relocate(within time.Duration) {
	_ = m.notify(MethodRelayRelocate, RelayRelocateParams{WithinSeconds: int64(within.Seconds())})
}

// tell ends every channel with a reason, and returns once each has been written or the
// client has stopped taking them.
func (m *muxSocket) tell(reason string) {
	m.mu.Lock()
	chans := make([]*muxChan, 0, len(m.chans))
	for _, c := range m.chans {
		chans = append(chans, c)
	}
	m.mu.Unlock()
	told := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		for _, c := range chans {
			wg.Go(func() { <-c.kick(reason) })
		}
		wg.Wait()
		close(told)
	}()
	select {
	case <-told:
	case <-time.After(3 * time.Second):
	case <-m.ctx.Done():
	}
}

// shut closes the socket with the code that says connect again. It waits for the client to
// answer the close, as closing any socket does.
func (m *muxSocket) shut() {
	m.ws.Close(closeGoingAway, "this server is restarting")
	m.cancel()
}
