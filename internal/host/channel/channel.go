// Package channel multiplexes byte streams over one connection's stream.* notifications.
//
// A channel has an integer id (odd when the agent opened it) and two directions, each with an
// absolute byte offset. The sender keeps at most wire.StreamWindow bytes past the receiver's last
// stream.ack in flight; the receiver acknowledges what it has consumed. Channels belong to one
// connection (a Mux): when the socket goes, every channel fails locally and whatever fed it (a
// process's ring buffer, a file) stays where it is, to be re-opened on the next connection.
package channel

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Sender sends one notification on the connection.
type Sender interface {
	Notify(method string, params any) error
}

// ErrClosed is returned by a channel whose connection or channel is gone.
var ErrClosed = errors.New("channel closed")

// RemoteError is a stream.error (sent or received): the channel failed.
type RemoteError struct {
	Message string
	Code    int
}

func (e *RemoteError) Error() string { return "channel failed: " + e.Message }

// ids is process-wide, so a channel id is never reused across connections of one agent run.
var ids atomic.Int64

func nextID() int64 { return ids.Add(1)*2 - 1 }

// Mux is the channel table of one connection.
type Mux struct {
	send   Sender
	mu     sync.Mutex
	chans  map[int64]*Channel
	gone   map[int64]struct{}
	closed bool
	done   chan struct{}
}

// NewMux returns an empty table sending through send.
func NewMux(send Sender) *Mux {
	return &Mux{send: send, chans: map[int64]*Channel{}, gone: map[int64]struct{}{}, done: make(chan struct{})}
}

// Notify sends a notification on the mux's connection (for owners that report beside a stream).
func (m *Mux) Notify(method string, params any) error {
	select {
	case <-m.done:
		return ErrClosed
	default:
	}
	return m.send.Notify(method, params)
}

// Done is closed with the connection.
func (m *Mux) Done() <-chan struct{} { return m.done }

// Options shape a new channel.
type Options struct {
	// Inbound: the peer may send data on it (stdin, a tty, a push).
	Inbound bool
	// OutOffset and InOffset are where the two directions start (a reattach replays from an
	// offset; stdin resumes at the process's stdin position).
	OutOffset, InOffset int64
}

// Open allocates a channel with a fresh odd id.
func (m *Mux) Open(opt Options) (*Channel, error) {
	c := &Channel{
		ID: nextID(), mux: m, inbound: opt.Inbound,
		sent: opt.OutOffset, acked: opt.OutOffset,
		recvNext: opt.InOffset, consumed: opt.InOffset,
		outSig: make(chan struct{}, 1), inSig: make(chan struct{}, 1), done: make(chan struct{}),
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	m.chans[c.ID] = c
	return c, nil
}

// Get returns an open channel or nil.
func (m *Mux) Get(id int64) *Channel {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.chans[id]
}

// Len is the number of open channels.
func (m *Mux) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.chans)
}

func (m *Mux) remove(id int64) {
	m.mu.Lock()
	if _, ok := m.chans[id]; ok {
		delete(m.chans, id)
		// Remember it, so data the peer already had in flight is dropped quietly.
		if len(m.gone) >= 4096 {
			m.gone = map[int64]struct{}{}
		}
		m.gone[id] = struct{}{}
	}
	m.mu.Unlock()
}

func (m *Mux) wasOpen(id int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.gone[id]
	return ok
}

// Close fails every channel locally (the connection is gone); nothing is sent.
func (m *Mux) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	chans := m.chans
	m.chans = map[int64]*Channel{}
	close(m.done)
	m.mu.Unlock()
	for _, c := range chans {
		c.terminate(ErrClosed)
	}
}

// HandleData routes a stream.data from the peer. It never blocks on the channel's consumer.
func (m *Mux) HandleData(p wire.StreamDataParams) {
	c := m.Get(p.Channel)
	if c == nil {
		if m.wasOpen(p.Channel) {
			return
		}
		_ = m.Notify(wire.MethodStreamError, wire.StreamErrorParams{Channel: p.Channel, Message: "unknown channel", Code: wire.Ptr[int64](wire.CodeNotFound)})
		return
	}
	data, err := base64.StdEncoding.DecodeString(p.Data)
	if err != nil {
		c.Fail(wire.CodeBadParams, "stream.data is not base64")
		return
	}
	c.receive(p.Offset, data)
}

// HandleEOF routes a stream.eof from the peer.
func (m *Mux) HandleEOF(p wire.StreamEOFParams) {
	if c := m.Get(p.Channel); c != nil {
		c.receiveEOF(p.Offset)
	}
}

// HandleError routes a stream.error from the peer: the channel is gone both ways.
func (m *Mux) HandleError(p wire.StreamErrorParams) {
	if c := m.Get(p.Channel); c != nil {
		m.remove(c.ID)
		c.terminate(&RemoteError{Message: p.Message, Code: int(wire.Val(p.Code, 0))})
	}
}

// HandleAck routes a stream.ack from the peer. Acks for channels already closed are normal.
func (m *Mux) HandleAck(p wire.StreamACKParams) {
	if c := m.Get(p.Channel); c != nil {
		c.ack(p.Offset)
	}
}

// Channel is one stream on a Mux.
type Channel struct {
	ID      int64
	mux     *Mux
	inbound bool

	mu sync.Mutex
	// Outbound (agent to peer).
	sent, acked int64
	eofSent     bool
	// Inbound (peer to agent).
	recvNext, consumed int64
	inbox              [][]byte
	eofRecv            bool
	// Terminal state.
	err error
	// Separate wake-ups for a writer waiting on acks and a reader waiting on data, so one
	// cannot swallow the other's (a tty channel has both).
	outSig, inSig chan struct{}
	done          chan struct{}
}

func wake(sig chan struct{}) {
	select {
	case sig <- struct{}{}:
	default:
	}
}

// Done is closed when the channel failed or closed.
func (c *Channel) Done() <-chan struct{} { return c.done }

// Err is why the channel ended (nil while open).
func (c *Channel) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Sent is the outbound offset reached so far.
func (c *Channel) Sent() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sent
}

func (c *Channel) terminate(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	close(c.done)
	c.mu.Unlock()
	wake(c.outSig)
	wake(c.inSig)
}

// Write sends p as stream.data chunks, waiting for acks whenever the window is full.
func (c *Channel) Write(ctx context.Context, p []byte) error {
	for len(p) > 0 {
		c.mu.Lock()
		for c.err == nil && c.sent-c.acked >= wire.StreamWindow {
			c.mu.Unlock()
			select {
			case <-c.outSig:
			case <-c.done:
			case <-ctx.Done():
				return ctx.Err()
			}
			c.mu.Lock()
		}
		if c.err != nil {
			err := c.err
			c.mu.Unlock()
			return err
		}
		if c.eofSent {
			c.mu.Unlock()
			return errors.New("write after eof")
		}
		n := min(len(p), wire.StreamChunk, int(wire.StreamWindow-(c.sent-c.acked)))
		offset := c.sent
		c.sent += int64(n)
		c.mu.Unlock()
		if err := c.mux.Notify(wire.MethodStreamData, wire.StreamDataParams{
			Channel: c.ID, Offset: offset, Data: base64.StdEncoding.EncodeToString(p[:n]),
		}); err != nil {
			c.terminate(err)
			return err
		}
		p = p[n:]
	}
	return nil
}

// CloseWrite sends stream.eof at the outbound offset.
func (c *Channel) CloseWrite() error {
	c.mu.Lock()
	if c.err != nil || c.eofSent {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.eofSent = true
	offset := c.sent
	c.mu.Unlock()
	return c.mux.Notify(wire.MethodStreamEof, wire.StreamEOFParams{Channel: c.ID, Offset: offset})
}

// WaitAcked blocks until the peer acknowledged everything sent (or the channel ended).
func (c *Channel) WaitAcked(ctx context.Context) error {
	for {
		c.mu.Lock()
		done, err := c.acked >= c.sent, c.err
		c.mu.Unlock()
		if done {
			return nil
		}
		if err != nil {
			return err
		}
		select {
		case <-c.outSig:
		case <-c.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Fail sends stream.error and closes the channel both ways.
func (c *Channel) Fail(code int, message string) {
	c.mux.remove(c.ID)
	c.mu.Lock()
	open := c.err == nil
	c.mu.Unlock()
	if open {
		_ = c.mux.Notify(wire.MethodStreamError, wire.StreamErrorParams{Channel: c.ID, Message: message, Code: wire.Ptr(int64(code))})
	}
	c.terminate(&RemoteError{Message: message, Code: code})
}

// Close removes the channel from its mux without a message (its streams are finished).
func (c *Channel) Close() {
	c.mux.remove(c.ID)
	c.terminate(ErrClosed)
}

func (c *Channel) ack(offset int64) {
	c.mu.Lock()
	if offset > c.acked && offset <= c.sent {
		c.acked = offset
	}
	c.mu.Unlock()
	wake(c.outSig)
}

func (c *Channel) receive(offset int64, data []byte) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	var problem string
	switch {
	case !c.inbound:
		problem = "channel does not accept data"
	case c.eofRecv:
		problem = "data after eof"
	case offset > c.recvNext:
		problem = fmt.Sprintf("gap in stream: expected offset %d, got %d", c.recvNext, offset)
	}
	if problem == "" {
		// A resend (after a reconnect) skips what already arrived.
		if skip := c.recvNext - offset; skip > 0 {
			if skip >= int64(len(data)) {
				c.mu.Unlock()
				return
			}
			data = data[skip:]
		}
		if c.recvNext+int64(len(data))-c.consumed > wire.StreamWindow {
			problem = "flow control: more than 1 MiB unacknowledged"
		}
	}
	if problem != "" {
		c.mu.Unlock()
		c.Fail(wire.CodeConflict, problem)
		return
	}
	if len(data) == 0 {
		// Nothing to deliver. Queued, empty frames would cost memory the window never counts.
		c.mu.Unlock()
		return
	}
	c.recvNext += int64(len(data))
	c.inbox = append(c.inbox, data)
	c.mu.Unlock()
	wake(c.inSig)
}

func (c *Channel) receiveEOF(offset int64) {
	c.mu.Lock()
	if offset != c.recvNext {
		next := c.recvNext
		c.mu.Unlock()
		c.Fail(wire.CodeConflict, fmt.Sprintf("eof at offset %d, expected %d", offset, next))
		return
	}
	c.eofRecv = true
	c.mu.Unlock()
	wake(c.inSig)
}

// Read returns the next inbound chunk, io.EOF after the peer's eof, or the channel's error.
// The caller acknowledges what it consumed with Ack.
func (c *Channel) Read(ctx context.Context) ([]byte, error) {
	for {
		c.mu.Lock()
		if len(c.inbox) > 0 {
			data := c.inbox[0]
			c.inbox[0] = nil
			c.inbox = c.inbox[1:]
			c.mu.Unlock()
			return data, nil
		}
		if c.eofRecv {
			c.mu.Unlock()
			return nil, io.EOF
		}
		if c.err != nil {
			err := c.err
			c.mu.Unlock()
			return nil, err
		}
		c.mu.Unlock()
		select {
		case <-c.inSig:
		case <-c.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Ack records n more bytes consumed and sends stream.ack with the new offset.
func (c *Channel) Ack(n int) {
	c.mu.Lock()
	c.consumed += int64(n)
	offset, open := c.consumed, c.err == nil
	c.mu.Unlock()
	if open {
		_ = c.mux.Notify(wire.MethodStreamAck, wire.StreamACKParams{Channel: c.ID, Offset: offset})
	}
}
