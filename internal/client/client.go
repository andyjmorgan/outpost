// Package client is the reference client for a host's encrypted channel, in Go: the same
// contract the browser speaks. The tests and the MCP service use it, and a native client can be
// checked against it.
//
// It reaches the machine through the relay's client socket (API v2, docs/contract.md section 14). Each
// Conn opens a socket of its own and uses one channel on it. The callers open a connection per
// task and close it when done, so a socket each costs about what a channel would, and no Conn
// depends on another.
package client

import (
	"context"
	"encoding/base64"
	"encoding/binary"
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
// relay_moved (securechannel.ReasonRelayMoved) says only the path went: the machine is still
// online, and the caller should connect again at once.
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
	// MaxStream and MaxStreams bound the bytes kept of the machine's byte streams: of one
	// stream, and of all the connection's together (zero: DefaultMaxStream and
	// DefaultMaxStreams). Nothing is taken out of a stream once received, so a machine that
	// sends more ends the channel.
	MaxStream, MaxStreams int
	// Tamper and PrologueHostID exist for tests.
	Tamper         string
	PrologueHostID string
}

// The client socket (docs/contract.md section 14).
const (
	// TicketPath buys a ticket, and ConnectPath opens the socket with it.
	TicketPath  = "/api/v2/ws-ticket"
	ConnectPath = "/api/v2/clients/connect"
	// MethodRelayHello is the relay's first message on a socket.
	MethodRelayHello = "relay.hello"
	// CloseGoingAway closes a socket whose process stopped before the client moved: connect
	// again at once. A Conn reports it as relay_moved.
	CloseGoingAway websocket.StatusCode = 4411
	// channel is the number of a Conn's one channel on its socket.
	channel uint32 = 1
	// tries is how many sockets Dial opens for one connection. A process that is stopping
	// refuses a dial with relay_moved, or answers the upgrade with 503, and the next try lands
	// at a process that stays.
	tries = 3
)

// Ticket exchanges a bearer token for the short-lived, single-use ticket that opens a socket,
// so the token itself never appears in a URL.
func Ticket(ctx context.Context, server, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+TicketPath, nil)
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

// What a Conn keeps of what a machine sends unasked. The machine is the other end of the
// encryption, not a party this client need trust with its memory.
const (
	// DefaultMaxStream and DefaultMaxStreams are the bytes kept of one byte stream and of all
	// of a connection's (Options.MaxStream, Options.MaxStreams).
	DefaultMaxStream  = 16 << 20
	DefaultMaxStreams = 64 << 20
	// maxStreams is how many streams a machine may open on one connection.
	maxStreams = 1024
	// maxNotifications and maxNotificationBytes are the notifications that may wait to be read
	// from Conn.Notifications, by count and by size. Past either, new ones are dropped.
	maxNotifications     = 4096
	maxNotificationBytes = 32 << 20
)

// Conn is one open channel.
type Conn struct {
	ws   *websocket.Conn
	sess *sc.Session
	wmu  sync.Mutex

	mu      sync.Mutex
	pending map[string]chan *wire.Message
	streams map[int64]*Stream
	// streamBytes is the bytes held in streams, and maxStream and maxStreams their bounds.
	streamBytes, maxStream, maxStreams int
	// Notifications carries every notification that is not part of a byte stream. Those not
	// yet read wait in notes, up to maxNotifications and maxNotificationBytes.
	Notifications chan *wire.Message
	nmu           sync.Mutex
	notes         []*wire.Message
	noteBytes     int
	noted         chan struct{}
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
	// size is the bytes received, as the connection counts them (Conn.take).
	size int
}

func (c *Conn) frame(ctx context.Context, kind byte, p []byte) error {
	b := make([]byte, 5, 5+len(p))
	binary.BigEndian.PutUint32(b, channel)
	b[4] = kind
	return c.ws.Write(ctx, websocket.MessageBinary, append(b, p...))
}

// readFrame is the next frame on the channel. What the relay says for itself (text messages)
// is read and never answered: the contract asks nothing of a client there. relay.relocate needs
// nothing either: the channel works until the relay ends it with relay_moved or closes the
// socket with CloseGoingAway, and both end the Conn as relay_moved.
func (c *Conn) readFrame(ctx context.Context) (byte, []byte, error) {
	for {
		typ, data, err := c.ws.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) == CloseGoingAway {
				return 0, nil, &CloseError{sc.ReasonRelayMoved}
			}
			return 0, nil, err
		}
		if typ != websocket.MessageBinary {
			continue
		}
		if len(data) < 5 {
			return 0, nil, errors.New("short frame")
		}
		if binary.BigEndian.Uint32(data) != channel {
			// The socket has no other channel: ignore it, as a frame late for an ended one.
			continue
		}
		if data[4] == sc.KindClose {
			return 0, nil, &CloseError{string(data[5:])}
		}
		return data[4], data[5:], nil
	}
}

// socket opens a client socket and reads the relay's hello.
func socket(ctx context.Context, o Options) (*websocket.Conn, error) {
	ticket, err := Ticket(ctx, o.Server, o.Token)
	if err != nil {
		return nil, err
	}
	q := url.Values{"ticket": {ticket}}
	if o.Tamper != "" {
		q.Set("tamper", o.Tamper)
	}
	u := "ws" + strings.TrimPrefix(o.Server, "http") + ConnectPath + "?" + q.Encode()
	var ws *websocket.Conn
	for try := 1; ; try++ {
		var resp *http.Response
		ws, resp, err = websocket.Dial(ctx, u, nil)
		if err == nil {
			break
		}
		// The process is restarting and did not spend the ticket: try again with it.
		if resp != nil && resp.StatusCode == http.StatusServiceUnavailable && try < tries {
			select {
			case <-time.After(time.Duration(try) * 100 * time.Millisecond):
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if resp != nil {
			return nil, &CloseError{fmt.Sprintf("http_%d", resp.StatusCode)}
		}
		return nil, err
	}
	// A frame is at most 1 MiB, with the channel number and kind in front.
	ws.SetReadLimit(1<<20 + 5)
	typ, data, err := ws.Read(ctx)
	if err != nil {
		ws.CloseNow()
		if websocket.CloseStatus(err) == CloseGoingAway {
			return nil, &CloseError{sc.ReasonRelayMoved}
		}
		return nil, err
	}
	var hello wire.Message
	if typ != websocket.MessageText || json.Unmarshal(data, &hello) != nil || hello.Method != MethodRelayHello {
		ws.CloseNow()
		return nil, errors.New("the relay did not say relay.hello first")
	}
	return ws, nil
}

// Dial opens a channel and completes the handshake. A dial the relay refuses with relay_moved
// before the handshake is done is made again at once on a new socket, a few times. A Conn that
// ends with relay_moved later is the caller's to dial again.
func Dial(ctx context.Context, o Options) (*Conn, error) {
	for try := 1; ; try++ {
		c, err := dialOnce(ctx, o)
		var ce *CloseError
		if try < tries && errors.As(err, &ce) && ce.Reason == sc.ReasonRelayMoved && ctx.Err() == nil {
			continue
		}
		return c, err
	}
}

// dialOnce is one try at Dial, on a socket of its own.
func dialOnce(ctx context.Context, o Options) (*Conn, error) {
	ws, err := socket(ctx, o)
	if err != nil {
		return nil, err
	}
	c := &Conn{ws: ws, pending: map[string]chan *wire.Message{}, streams: map[int64]*Stream{}, done: make(chan struct{}),
		Notifications: make(chan *wire.Message), noted: make(chan struct{}, 1),
		maxStream: DefaultMaxStream, maxStreams: DefaultMaxStreams}
	if o.MaxStream > 0 {
		c.maxStream = o.MaxStream
	}
	if o.MaxStreams > 0 {
		c.maxStreams = o.MaxStreams
	}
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
	// The dial, the open and the first handshake message go out together: the relay keeps them
	// in order, and a refusal comes back as a close frame on the channel.
	target, _ := json.Marshal(map[string]string{"host": o.HostID})
	if err := c.frame(ctx, sc.KindDial, target); err != nil {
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
	if !c.callsOnly {
		go c.deliver()
	}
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
			// The first answer is the answer. A machine that answers a call twice must not
			// park this loop on a call that has its answer and may never be read again.
			select {
			case ch <- msg:
			default:
			}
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
		s, err := c.take(p.Channel, len(data))
		if err != nil {
			c.fail(err)
			return
		}
		s.mu.Lock()
		s.data = append(s.data, data...)
		s.mu.Unlock()
		s.wake()
		_ = c.notify(wire.MethodStreamAck, wire.StreamACKParams{Channel: p.Channel, Offset: p.Offset + int64(len(data))})
	case wire.MethodStreamEof:
		var p wire.StreamEOFParams
		if json.Unmarshal(msg.Params, &p) == nil {
			s, err := c.take(p.Channel, 0)
			if err != nil {
				c.fail(err)
				return
			}
			s.mu.Lock()
			s.eof = true
			s.mu.Unlock()
			s.wake()
		}
	default:
		c.note(msg)
	}
}

// take makes room for n more bytes of the machine's stream id and returns the stream, or says
// which bound the machine has passed: the channel ends on it.
func (c *Conn) take(id int64, n int) (*Stream, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.streams[id]
	if s == nil {
		if len(c.streams) >= maxStreams {
			return nil, fmt.Errorf("the machine opened more than %d streams", maxStreams)
		}
		s = &Stream{sig: make(chan struct{}, 1)}
		c.streams[id] = s
	}
	// s.size is only written here, on the read loop.
	switch {
	case s.size+n > c.maxStream:
		return nil, fmt.Errorf("stream %d: the machine sent more than the %d bytes kept of one stream", id, c.maxStream)
	case c.streamBytes+n > c.maxStreams:
		return nil, fmt.Errorf("stream %d: the machine sent more than the %d bytes kept of all its streams", id, c.maxStreams)
	}
	s.size += n
	c.streamBytes += n
	return s, nil
}

// note queues a notification for Notifications. A reader that does not keep up loses the ones
// past the bounds: the channel is never stalled for it, and never holds more than they allow
// (one notification of any size still fits an empty queue).
func (c *Conn) note(msg *wire.Message) {
	n := len(msg.Params)
	c.nmu.Lock()
	if len(c.notes) >= maxNotifications || (len(c.notes) > 0 && c.noteBytes+n > maxNotificationBytes) {
		c.nmu.Unlock()
		return
	}
	c.notes = append(c.notes, msg)
	c.noteBytes += n
	c.nmu.Unlock()
	select {
	case c.noted <- struct{}{}:
	default:
	}
}

// deliver hands queued notifications to whoever reads Notifications, in order, until the
// channel ends.
func (c *Conn) deliver() {
	for {
		c.nmu.Lock()
		var msg *wire.Message
		if len(c.notes) > 0 {
			msg = c.notes[0]
		}
		c.nmu.Unlock()
		if msg == nil {
			select {
			case <-c.noted:
				continue
			case <-c.done:
				return
			}
		}
		select {
		case c.Notifications <- msg:
			c.nmu.Lock()
			c.notes[0] = nil
			c.notes = c.notes[1:]
			c.noteBytes -= len(msg.Params)
			c.nmu.Unlock()
		case <-c.done:
			return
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
