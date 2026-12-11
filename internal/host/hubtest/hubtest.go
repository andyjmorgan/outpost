// Package hubtest is a fake control-plane hub: it accepts the agent's socket at
// /api/v1/hosts/connect and speaks the wire from the control plane's side (calls, channels with
// offsets and acks, pings and host.auth answered). Tests drive the agent with it; cmd/devhub
// wraps it for driving an agent by hand.
package hubtest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Path is where the hub accepts the agent.
const Path = "/api/v1/hosts/connect"

// Hub accepts agent connections.
type Hub struct {
	// URL is the ws:// URL to give the agent.
	URL string
	// AutoAck acknowledges every byte the agent sends as it arrives (default true).
	AutoAck atomic.Bool
	// Refuse is how many of the next connections are answered 503, as a relay process that is
	// restarting answers.
	Refuse atomic.Int64
	// Trace, when set, sees every message in both directions ("<-" from the agent, "->" to it).
	Trace func(dir string, msg *wire.Message)
	// Answer, when set, answers a request from the agent that the hub has no answer of its
	// own for (nil: method not found, as without it).
	Answer func(msg *wire.Message) *wire.Message
	// AgentIdentity sets pushAgentIdentity in each pong, as a relay does for an owner who
	// wants the sender on phone alerts.
	AgentIdentity atomic.Bool

	server *http.Server
	conns  chan *Host
	mu     sync.Mutex
	hosts  []*Host
}

// New starts a hub on a random loopback port.
func New() *Hub {
	return mustListen("127.0.0.1:0")
}

// Listen starts a hub on addr.
func Listen(addr string) (*Hub, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	h := &Hub{conns: make(chan *Host, 16)}
	h.AutoAck.Store(true)
	h.server = &http.Server{Handler: http.HandlerFunc(h.accept), ReadHeaderTimeout: 10 * time.Second}
	h.URL = "ws://" + ln.Addr().String() + Path
	go func() { _ = h.server.Serve(ln) }()
	return h, nil
}

func mustListen(addr string) *Hub {
	h, err := Listen(addr)
	if err != nil {
		panic(err)
	}
	return h
}

// Close stops the hub and drops every connection.
func (h *Hub) Close() {
	h.mu.Lock()
	hosts := h.hosts
	h.mu.Unlock()
	for _, host := range hosts {
		host.Drop()
	}
	_ = h.server.Close()
}

func (h *Hub) accept(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != Path {
		http.NotFound(w, r)
		return
	}
	if h.Refuse.Add(-1) >= 0 {
		http.Error(w, "this server is restarting", http.StatusServiceUnavailable)
		return
	}
	h.Refuse.Store(0)
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(wire.MessageLimit)
	host := &Host{hub: h, ws: ws, Header: r.Header.Clone(), pending: map[string]chan *wire.Message{},
		chans: map[int64]*Chan{}, hello: make(chan struct{}), done: make(chan struct{}), noteSig: make(chan struct{}, 1)}
	host.ctx, host.cancel = context.WithCancel(context.Background())
	h.mu.Lock()
	h.hosts = append(h.hosts, host)
	h.mu.Unlock()
	h.conns <- host
	host.readLoop()
}

// Next waits for the next agent connection.
func (h *Hub) Next(ctx context.Context) (*Host, error) {
	select {
	case host := <-h.conns:
		return host, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Host is one agent connection.
type Host struct {
	hub    *Hub
	ws     *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	// Header is the agent's upgrade request headers.
	Header http.Header

	helloMsg wire.HostHelloParams
	hello    chan struct{}
	helloOne sync.Once
	done     chan struct{}
	// Pings and Auths count host.ping and host.auth requests from the agent.
	Pings, Auths atomic.Int64

	mu      sync.Mutex
	pending map[string]chan *wire.Message
	notes   []*wire.Message
	noteSig chan struct{}
	chans   map[int64]*Chan
}

func (h *Host) trace(dir string, msg *wire.Message) {
	if h.hub.Trace != nil {
		h.hub.Trace(dir, msg)
	}
}

func (h *Host) send(msg *wire.Message) error {
	h.trace("->", msg)
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
	defer cancel()
	return h.ws.Write(ctx, websocket.MessageText, data)
}

func (h *Host) notify(method string, params any) error {
	msg, err := wire.NewNotification(method, params)
	if err != nil {
		return err
	}
	return h.send(msg)
}

func (h *Host) readLoop() {
	defer func() {
		h.cancel()
		close(h.done)
		h.mu.Lock()
		for _, c := range h.chans {
			c.wake()
		}
		h.mu.Unlock()
	}()
	for {
		_, data, err := h.ws.Read(h.ctx)
		if err != nil {
			return
		}
		var msg wire.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		h.trace("<-", &msg)
		h.handle(&msg)
	}
}

func (h *Host) handle(msg *wire.Message) {
	if msg.IsResponse() {
		h.mu.Lock()
		ch := h.pending[msg.IDString()]
		h.mu.Unlock()
		if ch != nil {
			ch <- msg
		}
		return
	}
	switch msg.Method {
	case wire.MethodHostHello:
		h.helloOne.Do(func() {
			_ = json.Unmarshal(msg.Params, &h.helloMsg)
			close(h.hello)
		})
	case wire.MethodHostPing:
		h.Pings.Add(1)
		pong := wire.HostPingResult{At: time.Now().UTC().Format(time.RFC3339Nano)}
		if h.hub.AgentIdentity.Load() {
			pong.PushAgentIdentity = wire.Ptr(true)
		}
		if resp, err := wire.NewResult(msg.ID, pong); err == nil && msg.IsRequest() {
			_ = h.send(resp)
		}
	case wire.MethodHostAuth:
		h.Auths.Add(1)
		if resp, err := wire.NewResult(msg.ID, wire.HostAuthResult{Ok: true}); err == nil && msg.IsRequest() {
			_ = h.send(resp)
		}
	case wire.MethodStreamData:
		var p wire.StreamDataParams
		if json.Unmarshal(msg.Params, &p) == nil {
			data, _ := base64.StdEncoding.DecodeString(p.Data)
			h.Chan(p.Channel).receive(p.Offset, data)
		}
	case wire.MethodStreamEof:
		var p wire.StreamEOFParams
		if json.Unmarshal(msg.Params, &p) == nil {
			h.Chan(p.Channel).receiveEOF(p.Offset)
		}
	case wire.MethodStreamError:
		var p wire.StreamErrorParams
		if json.Unmarshal(msg.Params, &p) == nil {
			h.Chan(p.Channel).receiveError(p.Message)
		}
	case wire.MethodStreamAck:
		var p wire.StreamACKParams
		if json.Unmarshal(msg.Params, &p) == nil {
			h.Chan(p.Channel).receiveAck(p.Offset)
		}
	default:
		if msg.IsRequest() {
			if answer := h.hub.Answer; answer != nil {
				if resp := answer(msg); resp != nil {
					_ = h.send(resp)
					return
				}
			}
			_ = h.send(wire.NewError(msg.ID, wire.Errorf(wire.CodeMethodNotFound, "hub: method not found: %s", msg.Method)))
			return
		}
		h.mu.Lock()
		h.notes = append(h.notes, msg)
		h.mu.Unlock()
		select {
		case h.noteSig <- struct{}{}:
		default:
		}
	}
}

// Done is closed when the socket ended.
func (h *Host) Done() <-chan struct{} { return h.done }

// WaitHello returns the agent's host.hello.
func (h *Host) WaitHello(ctx context.Context) (wire.HostHelloParams, error) {
	select {
	case <-h.hello:
		return h.helloMsg, nil
	case <-ctx.Done():
		return wire.HostHelloParams{}, ctx.Err()
	case <-h.done:
		return wire.HostHelloParams{}, errors.New("socket closed before host.hello")
	}
}

// Call sends a request and decodes its result into result (when not nil). An error answer is
// returned as *wire.Error.
func (h *Host) Call(ctx context.Context, method string, params any, result any) error {
	resp, err := h.CallRaw(ctx, method, params)
	if err != nil {
		return err
	}
	if resp.Error != nil {
		return resp.Error
	}
	if result != nil {
		return json.Unmarshal(resp.Result, result)
	}
	return nil
}

// CallRaw sends a request and returns the answer message.
func (h *Host) CallRaw(ctx context.Context, method string, params any) (*wire.Message, error) {
	msg, id, err := wire.NewRequest(method, params)
	if err != nil {
		return nil, err
	}
	ch := make(chan *wire.Message, 1)
	h.mu.Lock()
	h.pending[id] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.pending, id)
		h.mu.Unlock()
	}()
	if err := h.send(msg); err != nil {
		return nil, err
	}
	select {
	case resp := <-ch:
		return resp, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%s: %w", method, ctx.Err())
	case <-h.done:
		return nil, fmt.Errorf("%s: socket closed", method)
	}
}

// SendRaw sends a message as it is.
func (h *Host) SendRaw(msg *wire.Message) error { return h.send(msg) }

// Notification waits for (and removes) the next notification of method from the agent.
func (h *Host) Notification(ctx context.Context, method string) (*wire.Message, error) {
	for {
		h.mu.Lock()
		for i, n := range h.notes {
			if n.Method == method {
				h.notes = append(h.notes[:i], h.notes[i+1:]...)
				h.mu.Unlock()
				return n, nil
			}
		}
		h.mu.Unlock()
		select {
		case <-h.noteSig:
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for %s: %w", method, ctx.Err())
		case <-h.done:
			return nil, fmt.Errorf("waiting for %s: socket closed", method)
		}
	}
}

// SendBinary writes one binary frame, as the relay does for a client's channel.
func (h *Host) SendBinary(frame []byte) error {
	ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
	defer cancel()
	return h.ws.Write(ctx, websocket.MessageBinary, frame)
}

// Notify sends the agent a notification.
func (h *Host) Notify(method string, params any) error { return h.notify(method, params) }

// Drop closes the socket without a close handshake (a network failure, as the agent sees it).
func (h *Host) Drop() { h.ws.CloseNow() }

// Close closes the socket with a close code.
func (h *Host) Close(code int, reason string) error {
	return h.ws.Close(websocket.StatusCode(code), reason)
}

// Chan returns the hub's view of a channel (created on first use).
func (h *Host) Chan(id int64) *Chan {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.chans[id]
	if c == nil {
		c = &Chan{ID: id, host: h, base: -1, changed: make(chan struct{}), autoAck: h.hub.AutoAck.Load()}
		h.chans[id] = c
	}
	return c
}

// Chan is one channel seen from the hub.
type Chan struct {
	ID   int64
	host *Host

	mu      sync.Mutex
	autoAck bool
	base    int64 // offset of data[0]; -1 until the first data
	data    []byte
	next    int64
	eof     bool
	errMsg  string
	acked   int64
	// Outbound (hub to agent).
	sent, peerAcked int64
	// changed is closed and replaced on every change (a broadcast to all waiters).
	changed chan struct{}
}

func (c *Chan) wake() {
	c.mu.Lock()
	close(c.changed)
	c.changed = make(chan struct{})
	c.mu.Unlock()
}

func (c *Chan) watch() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.changed
}

// SetAutoAck turns per-chunk acknowledgement on or off for this channel.
func (c *Chan) SetAutoAck(on bool) {
	c.mu.Lock()
	c.autoAck = on
	c.mu.Unlock()
}

func (c *Chan) receive(offset int64, data []byte) {
	c.mu.Lock()
	if c.base < 0 {
		c.base, c.next = offset, offset
	}
	if offset != c.next {
		c.errMsg = fmt.Sprintf("hub: out of order data at %d, expected %d", offset, c.next)
		c.mu.Unlock()
		c.wake()
		return
	}
	c.data = append(c.data, data...)
	c.next += int64(len(data))
	auto, next := c.autoAck, c.next
	c.mu.Unlock()
	if auto {
		c.Ack(next)
	}
	c.wake()
}

func (c *Chan) receiveEOF(offset int64) {
	c.mu.Lock()
	if c.base < 0 {
		c.base, c.next = offset, offset
	}
	c.eof = true
	if offset != c.next {
		c.errMsg = fmt.Sprintf("hub: eof at %d, expected %d", offset, c.next)
	}
	c.mu.Unlock()
	c.wake()
}

func (c *Chan) receiveError(message string) {
	c.mu.Lock()
	if c.errMsg == "" {
		c.errMsg = message
	}
	c.mu.Unlock()
	c.wake()
}

func (c *Chan) receiveAck(offset int64) {
	c.mu.Lock()
	if offset > c.peerAcked {
		c.peerAcked = offset
	}
	c.mu.Unlock()
	c.wake()
}

// Ack acknowledges the agent's bytes up to offset.
func (c *Chan) Ack(offset int64) {
	c.mu.Lock()
	if offset <= c.acked {
		c.mu.Unlock()
		return
	}
	c.acked = offset
	c.mu.Unlock()
	_ = c.host.notify(wire.MethodStreamAck, wire.StreamACKParams{Channel: c.ID, Offset: offset})
}

// State is a snapshot of the channel.
type State struct {
	Base, Next, PeerAcked int64
	Data                  []byte
	EOF                   bool
	Err                   string
}

// State returns a snapshot.
func (c *Chan) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return State{Base: c.base, Next: c.next, PeerAcked: c.peerAcked, Data: append([]byte(nil), c.data...), EOF: c.eof, Err: c.errMsg}
}

// Wait blocks until pred holds for the channel's state.
func (c *Chan) Wait(ctx context.Context, pred func(State) bool) (State, error) {
	for {
		changed := c.watch()
		st := c.State()
		if pred(st) {
			return st, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return st, fmt.Errorf("channel %d: %w (have %d bytes, eof %v, err %q)", c.ID, ctx.Err(), len(st.Data), st.EOF, st.Err)
		case <-c.host.done:
			if st := c.State(); pred(st) {
				return st, nil
			}
			return c.State(), fmt.Errorf("channel %d: socket closed", c.ID)
		}
	}
}

// WaitFor waits until the received text contains s.
func (c *Chan) WaitFor(ctx context.Context, s string) (State, error) {
	return c.Wait(ctx, func(st State) bool { return strings.Contains(string(st.Data), s) || st.Err != "" })
}

// ReadAll waits for eof (or an error) and returns everything received.
func (c *Chan) ReadAll(ctx context.Context) ([]byte, error) {
	st, err := c.Wait(ctx, func(st State) bool { return st.EOF || st.Err != "" })
	if err != nil {
		return st.Data, err
	}
	if st.Err != "" {
		return st.Data, errors.New(st.Err)
	}
	return st.Data, nil
}

// SetOutOffset sets where the hub's outbound data starts (stdin after a reattach).
func (c *Chan) SetOutOffset(offset int64) {
	c.mu.Lock()
	c.sent, c.peerAcked = offset, offset
	c.mu.Unlock()
}

// Send writes data to the agent in 64 KiB chunks, keeping at most 1 MiB unacknowledged.
func (c *Chan) Send(ctx context.Context, data []byte) error {
	for len(data) > 0 {
		c.mu.Lock()
		room := wire.StreamWindow - (c.sent - c.peerAcked)
		if room <= 0 {
			changed := c.changed
			c.mu.Unlock()
			select {
			case <-changed:
				continue
			case <-ctx.Done():
				return ctx.Err()
			case <-c.host.done:
				return errors.New("socket closed")
			}
		}
		n := min(int64(len(data)), wire.StreamChunk, room)
		offset := c.sent
		c.sent += n
		c.mu.Unlock()
		if err := c.host.notify(wire.MethodStreamData, wire.StreamDataParams{Channel: c.ID, Offset: offset,
			Data: base64.StdEncoding.EncodeToString(data[:n])}); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

// SendUnbounded writes data ignoring the window (to test the agent's flow-control guard).
func (c *Chan) SendUnbounded(data []byte) error {
	for len(data) > 0 {
		n := min(len(data), wire.StreamChunk)
		c.mu.Lock()
		offset := c.sent
		c.sent += int64(n)
		c.mu.Unlock()
		if err := c.host.notify(wire.MethodStreamData, wire.StreamDataParams{Channel: c.ID, Offset: offset,
			Data: base64.StdEncoding.EncodeToString(data[:n])}); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

// EOF ends the hub's direction of the channel.
func (c *Chan) EOF() error {
	c.mu.Lock()
	offset := c.sent
	c.mu.Unlock()
	return c.host.notify(wire.MethodStreamEof, wire.StreamEOFParams{Channel: c.ID, Offset: offset})
}

// WaitAcked waits until the agent acknowledged everything the hub sent.
func (c *Chan) WaitAcked(ctx context.Context) error {
	_, err := c.Wait(ctx, func(State) bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.peerAcked >= c.sent
	})
	return err
}
