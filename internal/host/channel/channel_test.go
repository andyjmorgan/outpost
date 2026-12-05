package channel

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

const patience = 10 * time.Second

// wireSpy is the connection under a Mux: it keeps every notification, in order.
type wireSpy struct {
	mu      sync.Mutex
	sent    []note
	fail    error
	changed chan struct{}
}

type note struct {
	method string
	params any
}

func newSpy() *wireSpy { return &wireSpy{changed: make(chan struct{})} }

func (w *wireSpy) Notify(method string, params any) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fail != nil {
		return w.fail
	}
	w.sent = append(w.sent, note{method, params})
	close(w.changed)
	w.changed = make(chan struct{})
	return nil
}

func (w *wireSpy) breakWith(err error) {
	w.mu.Lock()
	w.fail = err
	w.mu.Unlock()
}

func (w *wireSpy) notes() []note {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]note(nil), w.sent...)
}

func (w *wireSpy) count(method string) int {
	n := 0
	for _, s := range w.notes() {
		if s.method == method {
			n++
		}
	}
	return n
}

// errors are the stream.error notifications sent so far.
func (w *wireSpy) errors() []wire.StreamErrorParams {
	var out []wire.StreamErrorParams
	for _, s := range w.notes() {
		if p, ok := s.params.(wire.StreamErrorParams); ok {
			out = append(out, p)
		}
	}
	return out
}

// data is the stream.data sent on one channel: the offset just past the last byte, and the
// bytes, after checking that the chunks are contiguous from base and no larger than allowed.
func (w *wireSpy) data(t *testing.T, id, base int64) (end int64, all []byte) {
	t.Helper()
	end = base
	for _, s := range w.notes() {
		p, ok := s.params.(wire.StreamDataParams)
		if !ok || p.Channel != id {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(p.Data)
		if err != nil {
			t.Fatalf("stream.data is not base64: %v", err)
		}
		if p.Offset != end {
			t.Fatalf("stream.data at offset %d, expected %d", p.Offset, end)
		}
		if len(raw) == 0 || len(raw) > wire.StreamChunk {
			t.Fatalf("stream.data carries %d bytes", len(raw))
		}
		end += int64(len(raw))
		all = append(all, raw...)
	}
	return end, all
}

// until waits for the notifications to satisfy ok.
func (w *wireSpy) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(patience)
	for {
		w.mu.Lock()
		changed := w.changed
		w.mu.Unlock()
		if ok() {
			return
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func open(t *testing.T, m *Mux, opt Options) *Channel {
	t.Helper()
	c, err := m.Open(opt)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func isDone(c *Channel) bool {
	select {
	case <-c.Done():
		return true
	default:
		return false
	}
}

// mustFail checks that the channel ended with a stream.error of this code and text, and that
// nothing is left half-open: it is out of the table, its Done is closed, and a write returns
// the error.
func mustFail(t *testing.T, m *Mux, c *Channel, code int, text string) {
	t.Helper()
	var re *RemoteError
	if err := c.Err(); !errors.As(err, &re) || re.Code != code || !strings.Contains(re.Message, text) {
		t.Fatalf("channel error is %v, want code %d mentioning %q", err, code, text)
	}
	if !isDone(c) {
		t.Fatal("a failed channel is not done")
	}
	if m.Get(c.ID) != nil {
		t.Fatal("a failed channel is still in the table")
	}
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	if err := c.Write(ctx, []byte("x")); !errors.As(err, &re) {
		t.Fatalf("write on a failed channel: %v", err)
	}
}

func readAll(t *testing.T, c *Channel) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	var out []byte
	for {
		data, err := c.Read(ctx)
		if err != nil {
			return string(out), err
		}
		out = append(out, data...)
	}
}

// buffered is how many bytes a channel holds for its reader.
func buffered(c *Channel) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, d := range c.inbox {
		n += len(d)
	}
	return n
}

// A channel id belongs to one connection for the life of the agent, so a frame meant for a
// channel of an earlier connection can never land in a channel of a later one.
func TestIDsAreOddAndNeverReused(t *testing.T) {
	a, b := NewMux(newSpy()), NewMux(newSpy())
	seen := map[int64]bool{}
	var last int64
	for i := range 200 {
		m := a
		if i%3 == 0 {
			m = b
		}
		c := open(t, m, Options{})
		if c.ID%2 != 1 || c.ID <= last || seen[c.ID] {
			t.Fatalf("channel id %d after %d", c.ID, last)
		}
		seen[c.ID], last = true, c.ID
		if i%2 == 0 {
			c.Close() // closing one does not free its id
		}
	}
	// Opened concurrently they are still unique.
	var wg sync.WaitGroup
	ids := make(chan int64, 400)
	for range 8 {
		wg.Go(func() {
			for range 50 {
				ids <- open(t, a, Options{}).ID
			}
		})
	}
	wg.Wait()
	close(ids)
	for id := range ids {
		if seen[id] {
			t.Fatalf("channel id %d was handed out twice", id)
		}
		seen[id] = true
	}
}

func TestFramesForAChannelThatIsNotOpenGoNowhere(t *testing.T) {
	spy, other := newSpy(), newSpy()
	m, elsewhere := NewMux(spy), NewMux(other)
	mine := open(t, m, Options{Inbound: true})
	theirs := open(t, elsewhere, Options{Inbound: true})

	// Ids nobody opened, the peer's own (even) ids, and a channel of another connection.
	for _, id := range []int64{0, -1, 2, mine.ID + 1000, math.MaxInt64, math.MinInt64, theirs.ID} {
		before := len(spy.errors())
		m.HandleData(wire.StreamDataParams{Channel: id, Offset: 0, Data: b64("intruder")})
		errs := spy.errors()
		if len(errs) != before+1 || errs[before].Channel != id || wire.Val(errs[before].Code, 0) != wire.CodeNotFound {
			t.Fatalf("data for channel %d: %+v", id, errs[before:])
		}
		// The other kinds are ignored outright.
		m.HandleEOF(wire.StreamEOFParams{Channel: id})
		m.HandleAck(wire.StreamACKParams{Channel: id, Offset: 10})
		m.HandleError(wire.StreamErrorParams{Channel: id, Message: "x"})
		if len(spy.notes()) != before+1 {
			t.Fatalf("frames for channel %d drew %d answers", id, len(spy.notes())-before)
		}
	}
	if buffered(mine) != 0 || buffered(theirs) != 0 || mine.Err() != nil || theirs.Err() != nil || len(other.notes()) != 0 {
		t.Fatal("a frame for another channel reached this one")
	}
	if m.Len() != 1 || elsewhere.Len() != 1 {
		t.Fatalf("tables hold %d and %d channels", m.Len(), elsewhere.Len())
	}

	// A channel that was open and is now closed: what the peer still had in flight is dropped
	// without an answer, and without bringing the channel back.
	mine.Close()
	before := len(spy.notes())
	m.HandleData(wire.StreamDataParams{Channel: mine.ID, Offset: 0, Data: b64("late")})
	m.HandleEOF(wire.StreamEOFParams{Channel: mine.ID})
	m.HandleAck(wire.StreamACKParams{Channel: mine.ID, Offset: 1})
	m.HandleError(wire.StreamErrorParams{Channel: mine.ID, Message: "late"})
	if len(spy.notes()) != before || buffered(mine) != 0 || m.Get(mine.ID) != nil || m.Len() != 0 {
		t.Fatal("frames for a closed channel had an effect")
	}
	if !errors.Is(mine.Err(), ErrClosed) {
		t.Fatalf("a late stream.error replaced the reason the channel closed: %v", mine.Err())
	}
}

// An output channel (a process's stdout, a file being pulled) takes nothing from the peer.
func TestOnlyAnInboundChannelTakesData(t *testing.T) {
	spy := newSpy()
	m := NewMux(spy)
	out := open(t, m, Options{})
	m.HandleData(wire.StreamDataParams{Channel: out.ID, Offset: 0, Data: b64("injected")})
	mustFail(t, m, out, wire.CodeConflict, "does not accept data")
	if buffered(out) != 0 {
		t.Fatal("data was kept on an output channel")
	}
	errs := spy.errors()
	if len(errs) != 1 || errs[0].Channel != out.ID || wire.Val(errs[0].Code, 0) != wire.CodeConflict {
		t.Fatalf("the peer was told %+v", errs)
	}
	// More of the same is dropped quietly: one error per channel.
	m.HandleData(wire.StreamDataParams{Channel: out.ID, Offset: 0, Data: b64("again")})
	if len(spy.errors()) != 1 {
		t.Fatal("a failed channel answered again")
	}
}

func TestMalformedDataFailsTheChannel(t *testing.T) {
	for _, bad := range []string{"not base64!", "aGVsbG8", "aGVsbG8=\n=", "\x00\x01", "aGVs bG8="} {
		spy := newSpy()
		m := NewMux(spy)
		c := open(t, m, Options{Inbound: true})
		m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: 0, Data: bad})
		mustFail(t, m, c, wire.CodeBadParams, "not base64")
		if buffered(c) != 0 || len(spy.errors()) != 1 {
			t.Fatalf("after %q: %d bytes kept, %d errors sent", bad, buffered(c), len(spy.errors()))
		}
	}
}

// Input is applied exactly once and in order: what was already received is skipped when it is
// sent again (a client resends after a reconnect), and a hole is an error, never a guess.
func TestDataArrivesOnceAndInOrder(t *testing.T) {
	spy := newSpy()
	m := NewMux(spy)
	c := open(t, m, Options{Inbound: true, InOffset: 100})
	send := func(offset int64, s string) {
		m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: offset, Data: b64(s)})
	}
	send(100, "rm -rf ")
	send(100, "rm -rf ") // the same chunk again
	send(103, "-rf ")    // part of it again
	send(100, "rm -rf build\n")
	send(107, "build\n")
	send(50, "long ago")
	send(113, "ls\n")
	m.HandleEOF(wire.StreamEOFParams{Channel: c.ID, Offset: 116})
	got, err := readAll(t, c)
	if got != "rm -rf build\nls\n" || !errors.Is(err, io.EOF) {
		t.Fatalf("read %q, %v", got, err)
	}
	if c.Err() != nil || len(spy.errors()) != 0 {
		t.Fatalf("resent data failed the channel: %v", c.Err())
	}

	for name, offset := range map[string]int64{"one byte ahead": 4, "far ahead": 1 << 40, "at the end of the range": math.MaxInt64} {
		spy := newSpy()
		m := NewMux(spy)
		c := open(t, m, Options{Inbound: true})
		m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: 0, Data: b64("abc")})
		m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: offset, Data: b64("z")})
		mustFail(t, m, c, wire.CodeConflict, "gap in stream")
		if len(spy.errors()) != 1 {
			t.Fatalf("%s: %d errors sent", name, len(spy.errors()))
		}
		// What arrived before the hole is still there to read; nothing after it is.
		got, err := readAll(t, c)
		var re *RemoteError
		if got != "abc" || !errors.As(err, &re) {
			t.Fatalf("%s: read %q, %v", name, got, err)
		}
	}
}

func TestEOF(t *testing.T) {
	t.Run("ends the input once it is read", func(t *testing.T) {
		m := NewMux(newSpy())
		c := open(t, m, Options{Inbound: true})
		m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: 0, Data: b64("last words")})
		m.HandleEOF(wire.StreamEOFParams{Channel: c.ID, Offset: 10})
		got, err := readAll(t, c)
		if got != "last words" || !errors.Is(err, io.EOF) {
			t.Fatalf("read %q, %v", got, err)
		}
		if c.Err() != nil || m.Get(c.ID) != c {
			t.Fatal("eof closed the channel: the output side must stay open")
		}
	})
	t.Run("data after it fails the channel", func(t *testing.T) {
		spy := newSpy()
		m := NewMux(spy)
		c := open(t, m, Options{Inbound: true})
		m.HandleEOF(wire.StreamEOFParams{Channel: c.ID, Offset: 0})
		m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: 0, Data: b64("more")})
		mustFail(t, m, c, wire.CodeConflict, "data after eof")
		if buffered(c) != 0 {
			t.Fatal("data after eof was kept")
		}
	})
	t.Run("at the wrong offset fails the channel", func(t *testing.T) {
		for _, offset := range []int64{0, 2, 4, -1, math.MaxInt64} {
			spy := newSpy()
			m := NewMux(spy)
			c := open(t, m, Options{Inbound: true})
			m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: 0, Data: b64("abc")})
			m.HandleEOF(wire.StreamEOFParams{Channel: c.ID, Offset: offset})
			mustFail(t, m, c, wire.CodeConflict, "eof at offset")
			if len(spy.errors()) != 1 {
				t.Fatalf("eof at %d: %d errors sent", offset, len(spy.errors()))
			}
		}
	})
}

// The peer may have at most one window of bytes the agent has not acknowledged, so a consumer
// that stops reading (a child that does not read its stdin) bounds what the agent holds.
func TestAPeerCannotSendPastTheWindow(t *testing.T) {
	spy := newSpy()
	m := NewMux(spy)
	c := open(t, m, Options{Inbound: true})
	chunk := strings.Repeat("x", wire.StreamChunk)
	var offset int64
	for offset < wire.StreamWindow {
		m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: offset, Data: b64(chunk)})
		offset += int64(len(chunk))
	}
	if c.Err() != nil || buffered(c) != wire.StreamWindow {
		t.Fatalf("a full window: %d bytes buffered, %v", buffered(c), c.Err())
	}
	// Reading alone does not open the window; acknowledging does.
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	data, err := c.Read(ctx)
	if err != nil || len(data) != len(chunk) {
		t.Fatalf("read %d bytes, %v", len(data), err)
	}
	c.Ack(10)
	acks := spy.notes()
	if p, ok := acks[len(acks)-1].params.(wire.StreamACKParams); !ok || p.Channel != c.ID || p.Offset != 10 {
		t.Fatalf("after Ack(10) the peer was sent %+v", acks[len(acks)-1])
	}
	m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: offset, Data: b64("0123456789")})
	if c.Err() != nil {
		t.Fatalf("ten acknowledged bytes did not make room for ten more: %v", c.Err())
	}
	m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: offset + 10, Data: b64("!")})
	mustFail(t, m, c, wire.CodeConflict, "flow control")
	if got := buffered(c); got != wire.StreamWindow-len(chunk)+10 {
		t.Fatalf("the byte over the window was kept: %d buffered", got)
	}

	// One frame larger than the whole window is refused outright.
	m = NewMux(newSpy())
	c = open(t, m, Options{Inbound: true})
	m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: 0, Data: b64(strings.Repeat("x", wire.StreamWindow+1))})
	mustFail(t, m, c, wire.CodeConflict, "flow control")
	if buffered(c) != 0 {
		t.Fatal("an oversize frame was kept")
	}
}

// Frames with no bytes cost the sender nothing against the window, so they must not pile up for
// a reader that has stopped.
func TestEmptyDataFramesAreNotQueued(t *testing.T) {
	m := NewMux(newSpy())
	c := open(t, m, Options{Inbound: true})
	for range 10000 {
		m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: 0, Data: ""})
	}
	c.mu.Lock()
	queued := len(c.inbox)
	c.mu.Unlock()
	if queued > 1 && c.Err() == nil {
		t.Fatalf("%d empty chunks are queued for the reader and the channel is still open", queued)
	}
}

// Offsets no honest peer sends must not panic, and must not make the agent hold more than a
// window or lose track of where the stream is.
func TestOddOffsetsKeepTheBooksStraight(t *testing.T) {
	offsets := []int64{0, -1, -5, 3, 2, math.MinInt64, math.MinInt64 + 1, -math.MaxInt64, math.MaxInt64, 1 << 62, 7}
	for _, start := range []int64{0, 1000, math.MaxInt64 - 2} {
		for _, first := range offsets {
			for _, second := range offsets {
				m := NewMux(newSpy())
				c := open(t, m, Options{Inbound: true, InOffset: start})
				m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: first, Data: b64("abcdefgh")})
				m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: second, Data: b64("ijkl")})
				m.HandleEOF(wire.StreamEOFParams{Channel: c.ID, Offset: second})
				c.mu.Lock()
				next, consumed := c.recvNext, c.consumed
				c.mu.Unlock()
				if consumed != start {
					t.Fatalf("start %d, offsets %d then %d: consumed moved to %d", start, first, second, consumed)
				}
				if got := int64(buffered(c)); got > 12 || got != next-start {
					t.Fatalf("start %d, offsets %d then %d: %d bytes buffered, position %d", start, first, second, got, next)
				}
			}
		}
	}
}

// The agent sends at most one window past what the peer acknowledged, and a peer cannot widen
// that by acknowledging bytes that were never sent.
func TestWritingStaysInsideTheWindow(t *testing.T) {
	spy := newSpy()
	m := NewMux(spy)
	const base = 5000
	c := open(t, m, Options{OutOffset: base})
	payload := make([]byte, 2*wire.StreamWindow+wire.StreamChunk/2+7)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	wrote := make(chan error, 1)
	go func() { wrote <- c.Write(ctx, payload) }()

	acked := func() int64 { c.mu.Lock(); defer c.mu.Unlock(); return c.acked }
	sentTo := func(want int64) {
		t.Helper()
		spy.until(t, "the sender to reach its window", func() bool { end, _ := spy.data(t, c.ID, base); return end >= want })
		if end, _ := spy.data(t, c.ID, base); end != want || c.Sent() != want {
			t.Fatalf("sent up to %d (Sent %d), want %d", end, c.Sent(), want)
		}
	}
	sentTo(base + wire.StreamWindow)

	// Acknowledgements that prove nothing: past what was sent, before the start, backwards.
	for _, bogus := range []int64{base + wire.StreamWindow + 1, math.MaxInt64, base - 1, 0, -1, math.MinInt64, base} {
		m.HandleAck(wire.StreamACKParams{Channel: c.ID, Offset: bogus})
		if got := acked(); got != base {
			t.Fatalf("ack of offset %d moved the acknowledged offset to %d", bogus, got)
		}
	}
	select {
	case err := <-wrote:
		t.Fatalf("the write finished with the window full: %v", err)
	default:
	}

	// A real one lets exactly that much more through.
	m.HandleAck(wire.StreamACKParams{Channel: c.ID, Offset: base + 1000})
	sentTo(base + 1000 + wire.StreamWindow)
	m.HandleAck(wire.StreamACKParams{Channel: c.ID, Offset: base + 500}) // stale: ignored
	if got := acked(); got != base+1000 {
		t.Fatalf("a stale ack moved the acknowledged offset back to %d", got)
	}
	m.HandleAck(wire.StreamACKParams{Channel: c.ID, Offset: base + wire.StreamWindow + 1000})
	sentTo(base + 1000 + 2*wire.StreamWindow)

	// The rest, then everything acknowledged.
	end := int64(base + len(payload))
	m.HandleAck(wire.StreamACKParams{Channel: c.ID, Offset: base + 2*wire.StreamWindow})
	if err := <-wrote; err != nil {
		t.Fatal(err)
	}
	sentTo(end)
	waited := make(chan error, 1)
	go func() { waited <- c.WaitAcked(ctx) }()
	m.HandleAck(wire.StreamACKParams{Channel: c.ID, Offset: end})
	if err := <-waited; err != nil {
		t.Fatal(err)
	}
	if _, all := spy.data(t, c.ID, base); !bytes.Equal(all, payload) {
		t.Fatal("the bytes sent are not the bytes written")
	}

	// eof goes out once, at the end, and nothing may follow it.
	if err := c.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if err := c.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if spy.count(wire.MethodStreamEof) != 1 {
		t.Fatalf("%d eofs sent", spy.count(wire.MethodStreamEof))
	}
	notes := spy.notes()
	if p, ok := notes[len(notes)-1].params.(wire.StreamEOFParams); !ok || p.Channel != c.ID || p.Offset != end {
		t.Fatalf("eof was %+v", notes[len(notes)-1])
	}
	if err := c.Write(ctx, []byte("more")); err == nil {
		t.Fatal("wrote after eof")
	}
	if e, _ := spy.data(t, c.ID, base); e != end {
		t.Fatal("data was sent after eof")
	}
}

func TestAPeerErrorEndsTheChannelBothWays(t *testing.T) {
	spy := newSpy()
	m := NewMux(spy)
	c := open(t, m, Options{Inbound: true})
	bystander := open(t, m, Options{Inbound: true})
	m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: 0, Data: b64("abc")})
	m.HandleError(wire.StreamErrorParams{Channel: c.ID, Message: "client gave up", Code: wire.Ptr[int64](wire.CodeConflict)})
	mustFail(t, m, c, wire.CodeConflict, "client gave up")
	if len(spy.notes()) != 0 {
		t.Fatalf("a stream.error from the peer was answered: %+v", spy.notes())
	}
	if bystander.Err() != nil || m.Get(bystander.ID) != bystander {
		t.Fatal("an error on one channel touched another")
	}
	// Local calls after it send nothing either.
	c.Ack(3)
	c.Fail(wire.CodeConflict, "too late")
	c.Close()
	if err := c.CloseWrite(); err == nil {
		t.Fatal("CloseWrite succeeded on a failed channel")
	}
	if len(spy.notes()) != 0 {
		t.Fatalf("a failed channel still sent %+v", spy.notes())
	}
	var re *RemoteError
	if !errors.As(c.Err(), &re) || re.Message != "client gave up" {
		t.Fatalf("the first error was replaced: %v", c.Err())
	}
}

func TestFailTellsThePeerOnceAndTheFirstReasonStands(t *testing.T) {
	spy := newSpy()
	m := NewMux(spy)
	c := open(t, m, Options{Inbound: true})
	c.Fail(wire.CodeConflict, "reattached")
	c.Fail(wire.CodeBadParams, "second thoughts")
	c.Close()
	m.HandleError(wire.StreamErrorParams{Channel: c.ID, Message: "from the peer"})
	mustFail(t, m, c, wire.CodeConflict, "reattached")
	errs := spy.errors()
	if len(errs) != 1 || errs[0].Channel != c.ID || errs[0].Message != "reattached" || wire.Val(errs[0].Code, 0) != wire.CodeConflict {
		t.Fatalf("the peer was told %+v", errs)
	}

	// Close says nothing at all.
	quiet := open(t, m, Options{})
	quiet.Close()
	quiet.Close()
	if len(spy.notes()) != 1 || !errors.Is(quiet.Err(), ErrClosed) || !isDone(quiet) || m.Len() != 0 {
		t.Fatalf("after Close: %d notes, err %v, %d channels", len(spy.notes()), quiet.Err(), m.Len())
	}
}

func TestASendFailureEndsTheChannel(t *testing.T) {
	spy := newSpy()
	m := NewMux(spy)
	c := open(t, m, Options{Inbound: true})
	m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: 0, Data: b64("abc")})
	broken := errors.New("socket is gone")
	spy.breakWith(broken)
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	if err := c.Write(ctx, []byte("hello")); !errors.Is(err, broken) {
		t.Fatalf("write on a broken connection: %v", err)
	}
	if !isDone(c) || !errors.Is(c.Err(), broken) {
		t.Fatalf("the channel is still open after a failed send: %v", c.Err())
	}
	if err := c.Write(ctx, []byte("again")); !errors.Is(err, broken) {
		t.Fatalf("second write: %v", err)
	}
	// New input is no longer taken.
	m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: 3, Data: b64("def")})
	if buffered(c) != 3 {
		t.Fatalf("a dead channel took more input: %d bytes buffered", buffered(c))
	}
}

func TestNothingWorksAfterTheConnectionIsGone(t *testing.T) {
	spy := newSpy()
	m := NewMux(spy)
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()

	reader := open(t, m, Options{Inbound: true})
	writer := open(t, m, Options{})
	waiter := open(t, m, Options{})
	if err := waiter.Write(ctx, []byte("unacked")); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 3)
	go func() { _, err := reader.Read(ctx); results <- err }()
	go func() { results <- writer.Write(ctx, make([]byte, wire.StreamWindow+1)) }()
	go func() { results <- waiter.WaitAcked(ctx) }()
	// The writer is parked on a full window before the connection goes.
	spy.until(t, "the writer to fill its window", func() bool { end, _ := spy.data(t, writer.ID, 0); return end == wire.StreamWindow })

	m.Close()
	m.Close()
	for range 3 {
		if err := <-results; !errors.Is(err, ErrClosed) {
			t.Fatalf("a blocked call returned %v", err)
		}
	}
	select {
	case <-m.Done():
	default:
		t.Fatal("the mux is not done")
	}
	for _, c := range []*Channel{reader, writer, waiter} {
		if !isDone(c) || !errors.Is(c.Err(), ErrClosed) || m.Get(c.ID) != nil {
			t.Fatalf("channel %d survived its connection: %v", c.ID, c.Err())
		}
	}
	if m.Len() != 0 {
		t.Fatalf("%d channels left", m.Len())
	}

	// Nothing is sent from here on, whatever arrives or is called.
	before := len(spy.notes())
	if _, err := m.Open(Options{Inbound: true}); !errors.Is(err, ErrClosed) {
		t.Fatalf("opened a channel on a closed connection: %v", err)
	}
	if err := m.Notify("process.exited", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("notify on a closed connection: %v", err)
	}
	for _, id := range []int64{reader.ID, writer.ID, 4242} {
		m.HandleData(wire.StreamDataParams{Channel: id, Offset: 0, Data: b64("late")})
		m.HandleData(wire.StreamDataParams{Channel: id, Offset: 0, Data: "!!"})
		m.HandleEOF(wire.StreamEOFParams{Channel: id, Offset: 0})
		m.HandleAck(wire.StreamACKParams{Channel: id, Offset: 1})
		m.HandleError(wire.StreamErrorParams{Channel: id, Message: "late"})
	}
	reader.Ack(1)
	reader.Fail(wire.CodeConflict, "late")
	reader.Close()
	if err := writer.CloseWrite(); !errors.Is(err, ErrClosed) {
		t.Fatalf("CloseWrite after the connection went: %v", err)
	}
	if err := writer.Write(ctx, []byte("x")); !errors.Is(err, ErrClosed) {
		t.Fatalf("write after the connection went: %v", err)
	}
	if _, err := reader.Read(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("read after the connection went: %v", err)
	}
	if len(spy.notes()) != before || buffered(reader) != 0 {
		t.Fatalf("a closed connection sent %d more notifications", len(spy.notes())-before)
	}
}

func TestBlockedCallsEndWithTheirContext(t *testing.T) {
	spy := newSpy()
	m := NewMux(spy)
	c := open(t, m, Options{Inbound: true})
	ctx, cancel := context.WithCancel(context.Background())
	results := make(chan error, 2)
	go func() { _, err := c.Read(ctx); results <- err }()
	go func() { results <- c.Write(ctx, make([]byte, wire.StreamWindow+1)) }()
	spy.until(t, "the writer to fill its window", func() bool { end, _ := spy.data(t, c.ID, 0); return end == wire.StreamWindow })
	cancel()
	for range 2 {
		select {
		case err := <-results:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("a blocked call returned %v", err)
			}
		case <-time.After(patience):
			t.Fatal("a blocked call ignored its context")
		}
	}
	// Giving up on one call does not end the channel.
	if c.Err() != nil || isDone(c) {
		t.Fatalf("a cancelled call closed the channel: %v", c.Err())
	}
	if err := c.WaitAcked(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("WaitAcked with a cancelled context: %v", err)
	}
}

// Everything at once, under the race detector: writers, readers, the peer's frames, and the
// channel and the connection closing underneath them. Every call must return.
func TestConcurrentUseAndClose(t *testing.T) {
	for round := range 20 {
		spy := newSpy()
		m := NewMux(spy)
		ctx, cancel := context.WithTimeout(context.Background(), patience)
		var chans []*Channel
		for range 4 {
			chans = append(chans, open(t, m, Options{Inbound: true}))
		}
		var wg sync.WaitGroup
		start, closing := make(chan struct{}), make(chan struct{})
		for i, c := range chans {
			wg.Go(func() {
				<-start
				for c.Write(ctx, make([]byte, wire.StreamChunk+17)) == nil {
				}
			})
			wg.Go(func() {
				<-start
				for {
					data, err := c.Read(ctx)
					if err != nil {
						return
					}
					c.Ack(len(data))
				}
			})
			wg.Go(func() {
				<-start
				var offset int64
				for !isDone(c) {
					m.HandleData(wire.StreamDataParams{Channel: c.ID, Offset: offset, Data: b64("0123456789abcdef")})
					offset += 16
					m.HandleAck(wire.StreamACKParams{Channel: c.ID, Offset: c.Sent()})
					_ = c.Err()
					_ = m.Len()
				}
			})
			wg.Go(func() {
				<-closing
				switch (round + i) % 4 {
				case 0:
					c.Close()
				case 1:
					c.Fail(wire.CodeConflict, "reattached")
				case 2:
					m.HandleError(wire.StreamErrorParams{Channel: c.ID, Message: "peer closed"})
				case 3:
					_ = c.CloseWrite()
					m.HandleEOF(wire.StreamEOFParams{Channel: c.ID, Offset: 0})
					m.Close()
				}
			})
		}
		close(start)
		// Let some traffic through first; how much does not matter. (A channel that fails early
		// says so with a stream.error, so this cannot wait on a connection gone quiet.)
		spy.until(t, "traffic on the connection", func() bool {
			return len(spy.notes()) > 200 || (isDone(chans[0]) && isDone(chans[1]) && isDone(chans[2]) && isDone(chans[3]))
		})
		close(closing)
		// Whatever the per-channel closers do, the connection going ends the rest.
		m.Close()
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(patience):
			t.Fatal("a goroutine is still blocked after the connection closed")
		}
		cancel()
		for _, c := range chans {
			if !isDone(c) || c.Err() == nil || m.Get(c.ID) != nil {
				t.Fatalf("round %d: channel %d is still open", round, c.ID)
			}
		}
	}
}
