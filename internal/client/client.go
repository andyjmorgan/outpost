// Package client is the reference client for a host's encrypted channel, in Go: the same
// contract the browser speaks. The tests use it, and a native client can be checked against it.
package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// CloseError carries the cleartext reason the host or relay gave for ending the channel.
type CloseError struct{ Reason string }

func (e *CloseError) Error() string { return "channel closed: " + e.Reason }

// Options for Dial.
type Options struct {
	// Server is the server's base URL, e.g. http://127.0.0.1:8080.
	Server string
	// Token is the bearer token that buys the socket ticket (anything for a dev server).
	Token   string
	HostID  string
	HostKey []byte // the host's Noise public key, as the server's host list announced it
	Static  noise.DHKey
	Pattern string // "IK" to pair, "KK" once paired
	// MaxMessage and MaxPartial lower what the channel will hold of one machine's: the size of
	// one message and how many may be in flight (zero keeps the channel's defaults).
	MaxMessage, MaxPartial int
	// CallsOnly is for a caller that only makes calls and reads their answers: byte streams and
	// notifications from the machine are dropped, not kept. A service that dials machines it
	// does not know (anyone may enrol one) sets it, so a machine cannot fill its memory with
	// data nobody asked for.
	CallsOnly bool
	// Tamper and PrologueHostID exist for tests.
	Tamper         string
	PrologueHostID string
}

// Ticket exchanges a bearer token for the short-lived, single-use ticket that opens a socket,
// so the token itself never appears in a URL.
func Ticket(ctx context.Context, server, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/api/v1/ws-ticket", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", &CloseError{fmt.Sprintf("http_%d", resp.StatusCode)}
	}
	var out struct {
		Ticket string `json:"ticket"`
	}
	return out.Ticket, json.NewDecoder(resp.Body).Decode(&out)
}

// Conn is one open channel.
type Conn struct {
	ws   *websocket.Conn
	sess *sc.Session
	wmu  sync.Mutex

	mu      sync.Mutex
	pending map[string]chan *wire.Message
	streams map[int64]*Stream
	// Notifications carries every notification that is not part of a byte stream.
	Notifications chan *wire.Message
	callsOnly     bool
	err           error
	done          chan struct{}
}

// Stream is the receiving side of one of the host's channels.
type Stream struct {
	mu   sync.Mutex
	data []byte
	eof  bool
	sig  chan struct{}
}

func (c *Conn) frame(ctx context.Context, kind byte, p []byte) error {
	return c.ws.Write(ctx, websocket.MessageBinary, append([]byte{kind}, p...))
}

func (c *Conn) readFrame(ctx context.Context) (byte, []byte, error) {
	_, data, err := c.ws.Read(ctx)
	if err != nil {
		return 0, nil, err
	}
	if len(data) < 1 {
		return 0, nil, errors.New("empty frame")
	}
	if data[0] == sc.KindClose {
		return 0, nil, &CloseError{string(data[1:])}
	}
	return data[0], data[1:], nil
}

// Dial opens a channel and completes the handshake.
func Dial(ctx context.Context, o Options) (*Conn, error) {
	ticket, err := Ticket(ctx, o.Server, o.Token)
	if err != nil {
		return nil, err
	}
	q := url.Values{"host": {o.HostID}, "ticket": {ticket}}
	if o.Tamper != "" {
		q.Set("tamper", o.Tamper)
	}
	ws, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(o.Server, "http")+"/api/v1/clients/connect?"+q.Encode(), nil)
	if err != nil && resp != nil {
		return nil, &CloseError{fmt.Sprintf("http_%d", resp.StatusCode)}
	}
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(1 << 20)
	c := &Conn{ws: ws, pending: map[string]chan *wire.Message{}, streams: map[int64]*Stream{}, done: make(chan struct{}),
		Notifications: make(chan *wire.Message, 4096)}
	fail := func(err error) (*Conn, error) {
		ws.CloseNow()
		return nil, err
	}
	clientID := sc.ClientID(o.Static.Public)
	prologueHost := o.HostID
	if o.PrologueHostID != "" {
		prologueHost = o.PrologueHostID
	}
	hs, err := sc.NewHandshake(sc.HandshakeConfig{Pattern: o.Pattern, Initiator: true, Static: o.Static, PeerStatic: o.HostKey,
		Prologue: sc.Prologue(o.Pattern, prologueHost, clientID)})
	if err != nil {
		return fail(err)
	}
	msg1, _, _, err := hs.WriteMessage(nil, nil)
	if err != nil {
		return fail(err)
	}
	open, _ := json.Marshal(map[string]any{"v": 1, "clientId": clientID, "pattern": o.Pattern})
	if err := c.frame(ctx, sc.KindOpen, open); err != nil {
		return fail(err)
	}
	if err := c.frame(ctx, sc.KindHandshake, msg1); err != nil {
		return fail(err)
	}
	kind, msg2, err := c.readFrame(ctx)
	if err != nil {
		return fail(err)
	}
	if kind != sc.KindHandshake {
		return fail(fmt.Errorf("unexpected frame kind %d", kind))
	}
	_, cs1, cs2, err := hs.ReadMessage(nil, msg2)
	if err != nil || cs1 == nil {
		return fail(fmt.Errorf("handshake: %v", err))
	}
	c.sess = sc.NewSession(true, cs1, cs2)
	c.sess.LimitReceive(o.MaxMessage, o.MaxPartial)
	c.callsOnly = o.CallsOnly
	go c.readLoop()
	return c, nil
}

func (c *Conn) fail(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
		close(c.done)
	}
	streams := c.streams
	c.mu.Unlock()
	c.ws.CloseNow()
	for _, s := range streams {
		s.wake()
	}
}

// Err is why the channel ended (nil while open).
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Done is closed when the channel ends.
func (c *Conn) Done() <-chan struct{} { return c.done }

func (c *Conn) readLoop() {
	for {
		kind, p, err := c.readFrame(context.Background())
		if err != nil {
			c.fail(err)
			return
		}
		if kind != sc.KindTransport {
			c.fail(fmt.Errorf("unexpected frame kind %d", kind))
			return
		}
		raw, err := c.sess.Open(p)
		if err != nil {
			c.fail(err)
			return
		}
		if raw == nil {
			continue
		}
		var msg wire.Message
		if err := json.Unmarshal(raw, &msg); err != nil {
			c.fail(err)
			return
		}
		c.dispatch(&msg)
	}
}

func (c *Conn) dispatch(msg *wire.Message) {
	if msg.IsResponse() {
		c.mu.Lock()
		ch := c.pending[msg.IDString()]
		c.mu.Unlock()
		if ch != nil {
			ch <- msg
		}
		return
	}
	if c.callsOnly {
		return
	}
	switch msg.Method {
	case wire.MethodStreamData:
		var p wire.StreamDataParams
		if json.Unmarshal(msg.Params, &p) != nil {
			return
		}
		data, err := base64.StdEncoding.DecodeString(p.Data)
		if err != nil {
			return
		}
		s := c.Stream(p.Channel)
		s.mu.Lock()
		s.data = append(s.data, data...)
		s.mu.Unlock()
		s.wake()
		_ = c.notify(wire.MethodStreamAck, wire.StreamACKParams{Channel: p.Channel, Offset: p.Offset + int64(len(data))})
	case wire.MethodStreamEof:
		var p wire.StreamEOFParams
		if json.Unmarshal(msg.Params, &p) == nil {
			s := c.Stream(p.Channel)
			s.mu.Lock()
			s.eof = true
			s.mu.Unlock()
			s.wake()
		}
	default:
		select {
		case c.Notifications <- msg:
		default: // a test that does not read them must not stall the channel
		}
	}
}

func (c *Conn) send(msg *wire.Message) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	recs, err := c.sess.Seal(data)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if err := c.frame(context.Background(), sc.KindTransport, r); err != nil {
			return err
		}
	}
	return nil
}

func (c *Conn) notify(method string, params any) error {
	msg, err := wire.NewNotification(method, params)
	if err != nil {
		return err
	}
	return c.send(msg)
}

// Call makes one JSON-RPC call and decodes the result into out (nil: discard).
func (c *Conn) Call(ctx context.Context, method string, params, out any) error {
	msg, id, err := wire.NewRequest(method, params)
	if err != nil {
		return err
	}
	ch := make(chan *wire.Message, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	if err := c.send(msg); err != nil {
		if cerr := c.Err(); cerr != nil {
			return cerr
		}
		return err
	}
	select {
	case resp := <-ch:
		if resp.Error != nil {
			return resp.Error
		}
		if out != nil {
			return json.Unmarshal(resp.Result, out)
		}
		return nil
	case <-c.done:
		return c.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stream returns the receive buffer of channel id.
func (c *Conn) Stream(id int64) *Stream {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.streams[id]
	if s == nil {
		s = &Stream{sig: make(chan struct{}, 1)}
		c.streams[id] = s
	}
	return s
}

// Write sends data on channel id at offset (stdin, say); eof ends the direction.
func (c *Conn) Write(id, offset int64, data []byte, eof bool) error {
	for len(data) > 0 {
		n := min(len(data), wire.StreamChunk)
		if err := c.notify(wire.MethodStreamData, wire.StreamDataParams{Channel: id, Offset: offset,
			Data: base64.StdEncoding.EncodeToString(data[:n])}); err != nil {
			return err
		}
		offset += int64(n)
		data = data[n:]
	}
	if eof {
		return c.notify(wire.MethodStreamEof, wire.StreamEOFParams{Channel: id, Offset: offset})
	}
	return nil
}

// Close ends the channel.
func (c *Conn) Close() {
	// Bounded: a peer that stopped reading must not hold the caller up.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = c.frame(ctx, sc.KindClose, nil)
	c.fail(&CloseError{"local_close"})
}

func (s *Stream) wake() {
	select {
	case s.sig <- struct{}{}:
	default:
	}
}

// Wait blocks until pred accepts the bytes received so far, or the stream has ended.
func (s *Stream) Wait(ctx context.Context, c *Conn, pred func(data []byte, eof bool) bool) ([]byte, error) {
	for {
		s.mu.Lock()
		data, eof := append([]byte(nil), s.data...), s.eof
		s.mu.Unlock()
		if pred(data, eof) {
			return data, nil
		}
		if eof {
			return data, errors.New("stream ended first")
		}
		select {
		case <-s.sig:
		case <-c.done:
			return data, c.Err()
		case <-ctx.Done():
			return data, ctx.Err()
		}
	}
}
