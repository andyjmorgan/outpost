package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// muxClient is a client on its one socket (API v2).
type muxClient struct {
	t      *testing.T
	ws     *websocket.Conn
	frames chan []byte
	texts  chan wire.Message
	closed chan error
}

func muxURL(base, ticket string) string {
	return "ws" + strings.TrimPrefix(base, "http") + sc.ConnectPath + "?ticket=" + ticket
}

// mux opens the account's one socket at a process, with a ticket from another, and takes the
// relay's hello.
func (c *cluster) mux(ticketPod, pod int, owner string) *muxClient {
	c.t.Helper()
	m, code := openMux(c.t, c.h[pod].srv.URL, c.h[ticketPod].ticket("web:"+owner), http.Header{"X-Outpost-Client": {"browser"}})
	if m == nil {
		c.t.Fatalf("opening the socket: %d", code)
	}
	return m
}

// openMux opens a client socket at base with ticket and takes the relay's hello. When the
// upgrade is refused it returns nil and the status.
func openMux(t *testing.T, base, ticket string, header http.Header) (*muxClient, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, resp, err := websocket.Dial(ctx, muxURL(base, ticket), &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		if resp != nil {
			return nil, resp.StatusCode
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	ws.SetReadLimit(frameLimit + 4)
	m := &muxClient{t: t, ws: ws, frames: make(chan []byte, 4096), texts: make(chan wire.Message, 64), closed: make(chan error, 1)}
	go func() {
		for {
			typ, data, err := ws.Read(context.Background())
			if err != nil {
				m.closed <- err
				return
			}
			if typ == websocket.MessageBinary {
				m.frames <- data
				continue
			}
			var msg wire.Message
			if json.Unmarshal(data, &msg) == nil {
				m.texts <- msg
			}
		}
	}()
	hello := m.text()
	var p RelayHelloParams
	json.Unmarshal(hello.Params, &p)
	if hello.Method != sc.MethodRelayHello || p.Protocol != MuxProtocol || p.MaxChannels != muxMaxChannels {
		t.Fatalf("the relay's first message: %s %s", hello.Method, hello.Params)
	}
	return m, 101
}

func (m *muxClient) text() wire.Message {
	m.t.Helper()
	select {
	case msg := <-m.texts:
		return msg
	case <-time.After(5 * time.Second):
		m.t.Fatal("no message from the relay")
	}
	return wire.Message{}
}

func (m *muxClient) send(ch uint32, kind byte, payload string) {
	m.t.Helper()
	if err := m.ws.Write(context.Background(), websocket.MessageBinary, sc.Frame(ch, kind, []byte(payload))); err != nil {
		m.t.Fatal(err)
	}
}

func (m *muxClient) dial(ch uint32, host string) {
	m.t.Helper()
	m.send(ch, sc.KindDial, `{"host":"`+host+`"}`)
}

// frame is the next frame on any channel.
func (m *muxClient) frame() (uint32, byte, string) {
	m.t.Helper()
	select {
	case b := <-m.frames:
		ch, kind, payload, _ := sc.SplitFrame(b)
		return ch, kind, string(payload)
	case <-time.After(5 * time.Second):
		m.t.Fatal("the client got no frame")
	}
	return 0, 0, ""
}

func (m *muxClient) want(ch uint32, kind byte, payload string) {
	m.t.Helper()
	if gotCh, gotKind, got := m.frame(); gotCh != ch || gotKind != kind || got != payload {
		m.t.Fatalf("got channel %d kind %d %q, want channel %d kind %d %q", gotCh, gotKind, got, ch, kind, payload)
	}
}

func (m *muxClient) quiet(d time.Duration) {
	m.t.Helper()
	select {
	case b := <-m.frames:
		ch, kind, payload, _ := sc.SplitFrame(b)
		m.t.Fatalf("an unexpected frame on channel %d: kind %d %q", ch, kind, payload)
	case err := <-m.closed:
		m.t.Fatalf("the socket closed: %v", err)
	case <-time.After(d):
	}
}

func (m *muxClient) closeCode() websocket.StatusCode {
	m.t.Helper()
	select {
	case err := <-m.closed:
		return websocket.CloseStatus(err)
	case <-time.After(5 * time.Second):
		m.t.Fatal("the socket stayed open")
	}
	return -1
}

func (c *cluster) muxCount(pod int) int {
	c.s[pod].mu.Lock()
	defer c.s[pod].mu.Unlock()
	return len(c.s[pod].muxes)
}

// One socket reaches machines at this process and at another. Each channel is a v1
// conversation: what the client sends without waiting for the dial stays in order, a machine
// closing its channel gives its reason and leaves the others and the socket alone, and the
// client closing one tells that machine alone.
func TestOneSocketReachesMachinesAtEveryProcess(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "near", "far")
	near := c.machine(0, "alice", "near", newKey(t))
	far := c.machine(1, "alice", "far", newKey(t))
	m := c.mux(1, 0, "alice")

	// Dialled, opened and written to in one go, on both.
	m.dial(1, "near")
	m.send(1, sc.KindOpen, `{"to":"near"}`)
	m.dial(2, "far")
	m.send(2, sc.KindOpen, `{"to":"far"}`)
	for i := range 40 {
		m.send(1, sc.KindTransport, fmt.Sprintf("near %d", i))
		m.send(2, sc.KindTransport, fmt.Sprintf("far %d", i))
	}
	chans := map[*machine]uint32{}
	for mach, name := range map[*machine]string{near: "near", far: "far"} {
		ch, kind, payload := mach.frame(t)
		if kind != sc.KindOpen || string(payload) != `{"to":"`+name+`"}` {
			t.Fatalf("%s got %d %q first", name, kind, payload)
		}
		chans[mach] = ch
		for i := range 40 {
			if _, k, p := mach.frame(t); k != sc.KindTransport || string(p) != fmt.Sprintf("%s %d", name, i) {
				t.Fatalf("%s frame %d: %d %q", name, i, k, p)
			}
		}
	}
	// Each machine answers on its own channel.
	near.sendFrame(chans[near], sc.KindTransport, []byte("from near"))
	m.want(1, sc.KindTransport, "from near")
	far.sendFrame(chans[far], sc.KindTransport, []byte("from far"))
	m.want(2, sc.KindTransport, "from far")

	// The far machine ends its channel: what it sent first arrives, then its reason.
	far.sendFrame(chans[far], sc.KindTransport, []byte("last"))
	far.sendFrame(chans[far], sc.KindClose, []byte("refused"))
	m.want(2, sc.KindTransport, "last")
	m.want(2, sc.KindClose, "refused")
	if _, k, p := far.frame(t); k != sc.KindClose || string(p) != "client_gone" {
		t.Fatalf("the far machine was told %d %q", k, p)
	}
	// The other channel carries on, and a frame late for the ended one is dropped.
	m.send(2, sc.KindTransport, "late")
	m.send(1, sc.KindTransport, "still here")
	if _, k, p := near.frame(t); k != sc.KindTransport || string(p) != "still here" {
		t.Fatalf("the near machine got %d %q", k, p)
	}
	// The same machine again, on a new channel of the same socket.
	m.dial(3, "far")
	m.send(3, sc.KindOpen, `{"again":true}`)
	ch3, k, p := far.frame(t)
	if k != sc.KindOpen || string(p) != `{"again":true}` {
		t.Fatalf("the far machine got %d %q", k, p)
	}
	// The client ends a channel: that machine is told, nothing comes back, the rest goes on.
	m.send(1, sc.KindClose, "")
	if got, k, p := near.frame(t); got != chans[near] || k != sc.KindClose || string(p) != "client_gone" {
		t.Fatalf("the near machine was told %d %q", k, p)
	}
	far.sendFrame(ch3, sc.KindTransport, []byte("after"))
	m.want(3, sc.KindTransport, "after")
	m.quiet(100 * time.Millisecond)

	// The socket closing ends what is left.
	m.ws.Close(websocket.StatusNormalClosure, "")
	if got, k, p := far.frame(t); got != ch3 || k != sc.KindClose || string(p) != "client_gone" {
		t.Fatalf("the far machine was told %d %q", k, p)
	}
	waitFor(t, "the socket to be forgotten", func() bool { return c.muxCount(0) == 0 })
	if n := c.s[0].stats.muxChannels.Load(); n != 0 {
		t.Fatalf("%d channels still counted", n)
	}
	if ok, failed := c.s[0].stats.muxDials[0].Load(), c.s[0].stats.muxDials[1].Load(); ok != 3 || failed != 0 {
		t.Fatalf("dials counted: %d answered, %d refused", ok, failed)
	}
}

// A channel that cannot be opened is refused with a reason on that channel, with one answer
// for a machine that is not connected, not the client's, or not there at all. The socket and
// its other channels are untouched.
func TestARefusedChannelLeavesTheSocketOpen(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1", "off")
	c.enrol("bob", "bobbox")
	box := c.machine(1, "alice", "box1", newKey(t))
	c.machine(0, "bob", "bobbox", newKey(t))
	m := c.mux(0, 0, "alice")
	m.dial(1, "box1")
	m.send(1, sc.KindOpen, `{}`)
	box.frame(t)
	for i, host := range []string{"off", "bobbox", "nobody"} {
		ch := uint32(2 + i)
		m.dial(ch, host)
		m.want(ch, sc.KindClose, sc.ReasonHostOffline)
	}
	m.send(5, sc.KindDial, `not json`)
	m.want(5, sc.KindClose, sc.ReasonProtocolError)
	// As many channels as a socket may have, and one more.
	for ch := uint32(6); ch < 6+muxMaxChannels-1; ch++ {
		m.dial(ch, "box1")
	}
	over := uint32(6 + muxMaxChannels - 1)
	m.dial(over, "box1")
	m.want(over, sc.KindClose, sc.ReasonTooManyChannels)
	m.send(1, sc.KindTransport, "still here")
	for {
		if _, k, p := box.frame(t); k == sc.KindTransport && string(p) == "still here" {
			break
		}
	}
	// The relay answers a ping, and says so when it is asked for something it does not know.
	ask := func(method string) wire.Message {
		req, _, _ := wire.NewRequest(method, struct{}{})
		data, _ := json.Marshal(req)
		if err := m.ws.Write(context.Background(), websocket.MessageText, data); err != nil {
			t.Fatal(err)
		}
		return m.text()
	}
	if reply := ask(MethodRelayPing); reply.Error != nil || reply.Result == nil {
		t.Fatalf("ping: %+v", reply)
	}
	if reply := ask("relay.nothing"); reply.Error == nil || reply.Error.Code != wire.CodeMethodNotFound {
		t.Fatalf("an unknown method: %+v", reply)
	}
	// A channel number that does not go up cannot be told from a late frame: the socket ends.
	m.dial(3, "box1")
	if code := m.closeCode(); code != websocket.StatusPolicyViolation {
		t.Fatalf("a reused channel number closed the socket with %d", code)
	}
}

// A ticket opens one socket, at any process; without one there is none.
func TestTheOneSocketNeedsATicket(t *testing.T) {
	c := newCluster(t, 2)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	code := func(pod int, ticket string) int {
		ws, resp, err := websocket.Dial(ctx, muxURL(c.h[pod].srv.URL, ticket), nil)
		if err == nil {
			ws.CloseNow()
			return 101
		}
		if resp == nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
	if got := code(0, "nonsense"); got != 401 {
		t.Fatalf("a made-up ticket: %d", got)
	}
	// The v2 ticket endpoint is the v1 one under its new name.
	status, body := c.h[0].do("POST", "/api/v2/ws-ticket", "web:alice", "")
	var out struct{ Ticket string }
	json.Unmarshal([]byte(body), &out)
	if status != 200 || out.Ticket == "" {
		t.Fatalf("ticket: %d %s", status, body)
	}
	if got := code(1, out.Ticket); got != 101 {
		t.Fatalf("first use: %d", got)
	}
	for pod := range c.h {
		if got := code(pod, out.Ticket); got != 401 {
			t.Fatalf("second use at pod %d: %d", pod, got)
		}
	}
}

// The one socket is always served, whatever OUTPOST_FEATURE_CLIENT_MUX says, and the feature
// list always names it: clients from before v1 was removed look for it there before they use
// it, and would otherwise try the v1 paths, which are gone.
func TestTheOneSocketIsAlwaysServedAndListed(t *testing.T) {
	for _, env := range [][]string{nil, {"OUTPOST_FEATURE_CLIENT_MUX=true"}, {"OUTPOST_FEATURE_CLIENT_MUX=false"}} {
		c := newCluster(t, 1)
		c.s[0].Features = FeaturesFromEnv(env)
		c.enrol("alice", "box1")
		box := c.machine(0, "alice", "box1", newKey(t))
		m := c.mux(0, 0, "alice")
		m.dial(1, "box1")
		m.send(1, sc.KindOpen, `{}`)
		if _, k, _ := box.frame(t); k != sc.KindOpen {
			t.Fatalf("%v: the machine got kind %d", env, k)
		}
		code, body := c.h[0].do("GET", "/api/v1/features", "", "")
		var listed map[string]bool
		if json.Unmarshal([]byte(body), &listed) != nil || code != 200 || !listed[FeatureClientMux] {
			t.Fatalf("%v: features %d %s", env, code, body)
		}
	}
}

// A machine that moves to another process ends its channel with relay_moved, here and across
// the mesh, and is reached again at once on a new channel of the same socket.
func TestAMachineMovingEndsOnlyItsChannel(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "mover", "stays")
	key := newKey(t)
	first := c.machine(0, "alice", "mover", key)
	stays := c.machine(0, "alice", "stays", newKey(t))
	local, remote := c.mux(0, 0, "alice"), c.mux(1, 1, "alice")
	for _, m := range []*muxClient{local, remote} {
		// Both channels are in place before the machine moves: a dial still on its way would
		// simply find the machine at its new home.
		m.dial(1, "mover")
		m.send(1, sc.KindOpen, `{}`)
		first.frame(t)
		m.dial(2, "stays")
		m.send(2, sc.KindOpen, `{}`)
		stays.frame(t)
	}
	moved := c.machine(1, "alice", "mover", key)
	for name, m := range map[string]*muxClient{"at the old process": local, "at the new process": remote} {
		if ch, k, p := m.frame(); ch != 1 || k != sc.KindClose || p != sc.ReasonRelayMoved {
			t.Fatalf("the client %s got channel %d kind %d %q", name, ch, k, p)
		}
		m.dial(3, "mover")
		m.send(3, sc.KindOpen, `{"who":"`+name+`"}`)
		if _, k, p := moved.frame(t); k != sc.KindOpen || string(p) != `{"who":"`+name+`"}` {
			t.Fatalf("the moved machine got %d %q", k, p)
		}
		m.send(2, sc.KindTransport, "untouched")
		if _, k, p := stays.frame(t); k != sc.KindTransport || string(p) != "untouched" {
			t.Fatalf("the other machine got %d %q", k, p)
		}
	}
}

// A machine whose socket goes ends its channel with host_gone; the socket stays, and the
// machine is reached on a new channel when it is back.
func TestAMachineGoingOfflineEndsOnlyItsChannel(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1")
	key := newKey(t)
	box := c.machine(1, "alice", "box1", key)
	m := c.mux(0, 0, "alice")
	m.dial(1, "box1")
	m.send(1, sc.KindOpen, `{}`)
	box.frame(t)
	box.ws.CloseNow()
	m.want(1, sc.KindClose, sc.ReasonHostGone)
	waitFor(t, "the machine to be listed offline", func() bool { return c.hosts(0, "alice")["box1"]["online"] == false })
	m.dial(2, "box1")
	m.want(2, sc.KindClose, sc.ReasonHostOffline)
	back := c.machine(0, "alice", "box1", key)
	m.dial(3, "box1")
	m.send(3, sc.KindOpen, `{"back":true}`)
	if _, k, p := back.frame(t); k != sc.KindOpen || string(p) != `{"back":true}` {
		t.Fatalf("the machine got %d %q", k, p)
	}
}

// A process that is told to stop asks the client to move. The client opens a second socket,
// which the balancer sends to a process that stays, moves its channels there and closes the
// first: the process is then empty long before its time is up, and no channel was refused.
func TestDrainingMovesTheOneSocket(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1")
	box := c.machine(1, "alice", "box1", newKey(t))
	old := c.mux(0, 0, "alice")
	old.dial(1, "box1")
	old.send(1, sc.KindOpen, `{}`)
	box.frame(t)

	const grace = 20 * time.Second
	began := time.Now()
	done := make(chan struct{})
	go func() { c.s[0].Drain(0, grace); close(done) }()
	msg := old.text()
	var p RelayRelocateParams
	json.Unmarshal(msg.Params, &p)
	if msg.Method != MethodRelayRelocate || p.WithinSeconds != int64(grace.Seconds()) {
		t.Fatalf("the relay said %s %s", msg.Method, msg.Params)
	}
	// The old socket still works while the new one is made.
	old.send(1, sc.KindTransport, "meanwhile")
	if _, k, p := box.frame(t); k != sc.KindTransport || string(p) != "meanwhile" {
		t.Fatalf("on the old socket the machine got %d %q", k, p)
	}
	// A new channel on the old socket belongs on the new one.
	old.dial(2, "box1")
	old.want(2, sc.KindClose, sc.ReasonRelayMoved)
	if _, _, err := websocket.Dial(context.Background(), muxURL(c.h[0].srv.URL, c.h[1].ticket("web:alice")), nil); err == nil {
		t.Fatal("a draining process took a new socket")
	}
	fresh := c.mux(1, 1, "alice")
	fresh.dial(1, "box1")
	fresh.send(1, sc.KindOpen, `{"new":true}`)
	if _, k, p := box.frame(t); k != sc.KindOpen || string(p) != `{"new":true}` {
		t.Fatalf("on the new socket the machine got %d %q", k, p)
	}
	old.ws.Close(websocket.StatusNormalClosure, "")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the drain did not finish once the client had moved")
	}
	if took := time.Since(began); took > grace/2 {
		t.Fatalf("the drain took %s of its %s", took, grace)
	}
	if st := &c.s[0].stats; st.drainClientsLeft.Load() != 1 || st.drainClientsClosed.Load() != 0 {
		t.Fatalf("the drain counted %d clients moved and %d closed", st.drainClientsLeft.Load(), st.drainClientsClosed.Load())
	}
	fresh.quiet(100 * time.Millisecond)
}

// A client that does not move is told, channel by channel, that the path has gone, and its
// socket is closed with the code that says connect again.
func TestDrainingClosesAOneSocketThatDidNotMove(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1")
	box := c.machine(1, "alice", "box1", newKey(t))
	m := c.mux(0, 0, "alice")
	m.dial(1, "box1")
	m.send(1, sc.KindOpen, `{}`)
	ch, _, _ := box.frame(t)
	go c.s[0].Drain(0, 300*time.Millisecond)
	if msg := m.text(); msg.Method != MethodRelayRelocate {
		t.Fatalf("the relay said %s", msg.Method)
	}
	m.want(1, sc.KindClose, sc.ReasonRelayMoved)
	if code := m.closeCode(); code != closeGoingAway {
		t.Fatalf("the socket closed with %d", code)
	}
	if got, k, p := box.frame(t); got != ch || k != sc.KindClose || string(p) != "client_gone" {
		t.Fatalf("the machine was told %d %q", k, p)
	}
}

// The same for a machine held by the draining process itself, whose agent did not move: the
// client is told the path has gone before the machine's socket closing can say otherwise.
func TestDrainingTellsChannelsOfAMachineThatDidNotMove(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1")
	box := c.machine(0, "alice", "box1", newKey(t))
	m := c.mux(0, 0, "alice")
	m.dial(1, "box1")
	m.send(1, sc.KindOpen, `{}`)
	box.frame(t)
	go c.s[0].Drain(0, 300*time.Millisecond)
	if msg := m.text(); msg.Method != MethodRelayRelocate {
		t.Fatalf("the relay said %s", msg.Method)
	}
	m.want(1, sc.KindClose, sc.ReasonRelayMoved)
	if code := m.closeCode(); code != closeGoingAway {
		t.Fatalf("the socket closed with %d", code)
	}
}

// A channel never just stops. When the machine's side lets go of one without having said why
// (its socket stopped taking frames), the client is told the machine has gone.
func TestAChannelNeverEndsWithoutAReason(t *testing.T) {
	c := newCluster(t, 1)
	c.enrol("alice", "box1")
	box := c.machine(0, "alice", "box1", newKey(t))
	m := c.mux(0, 0, "alice")
	m.dial(1, "box1")
	m.send(1, sc.KindOpen, `{}`)
	box.frame(t)
	var cc *clientConn
	waitFor(t, "the channel to be attached", func() bool {
		c.s[0].mu.Lock()
		defer c.s[0].mu.Unlock()
		for sock := range c.s[0].muxes {
			sock.mu.Lock()
			ch := sock.chans[1]
			sock.mu.Unlock()
			if ch != nil {
				ch.mu.Lock()
				cc = ch.cc
				ch.mu.Unlock()
			}
		}
		return cc != nil
	})
	// What carryClient does when a write to the machine fails.
	cc.close(nil)
	m.want(1, sc.KindClose, sc.ReasonHostGone)
	m.dial(2, "box1")
	m.send(2, sc.KindOpen, `{"again":true}`)
	for {
		if _, k, p := box.frame(t); k == sc.KindOpen && string(p) == `{"again":true}` {
			break
		}
	}
}

// Closing a channel frees its place at once, even while the machine has not yet been told.
func TestClosingAChannelFreesItsPlace(t *testing.T) {
	c := newCluster(t, 1)
	c.enrol("alice", "box1")
	c.machine(0, "alice", "box1", newKey(t))
	m := c.mux(0, 0, "alice")
	for ch := uint32(1); ch <= muxMaxChannels; ch++ {
		m.dial(ch, "box1")
	}
	for round := uint32(0); round < 20; round++ {
		m.send(1+round, sc.KindClose, "")
		m.dial(muxMaxChannels+1+round, "box1")
	}
	m.quiet(300 * time.Millisecond)
	if ok, failed := c.s[0].stats.muxDials[0].Load(), c.s[0].stats.muxDials[1].Load(); ok != muxMaxChannels+20 || failed != 0 {
		t.Fatalf("dials counted: %d answered, %d refused", ok, failed)
	}
	m.ws.Close(websocket.StatusNormalClosure, "")
	waitFor(t, "every channel to be let go", func() bool {
		return c.muxCount(0) == 0 && c.s[0].stats.muxChannels.Load() == 0
	})
}

// A socket whose other end has stopped answering is closed, and its channels with it.
func TestASocketThatStopsAnsweringIsClosed(t *testing.T) {
	c := newCluster(t, 1)
	c.s[0].MuxPingEvery, c.s[0].MuxPingTimeout = 50*time.Millisecond, 200*time.Millisecond
	c.enrol("alice", "box1")
	box := c.machine(0, "alice", "box1", newKey(t))
	// A client that reads keeps its socket.
	alive := c.mux(0, 0, "alice")
	// One that never reads again does not answer the relay's pings.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, muxURL(c.h[0].srv.URL, c.h[0].ticket("web:alice")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	_ = ws.Write(ctx, websocket.MessageBinary, sc.Frame(1, sc.KindDial, []byte(`{"host":"box1"}`)))
	_ = ws.Write(ctx, websocket.MessageBinary, sc.Frame(1, sc.KindOpen, []byte(`{}`)))
	ch, _, _ := box.frame(t)
	if got, k, p := box.frame(t); got != ch || k != sc.KindClose || string(p) != "client_gone" {
		t.Fatalf("the machine was told %d %q", k, p)
	}
	waitFor(t, "the dead socket to be forgotten", func() bool { return c.muxCount(0) == 1 })
	time.Sleep(400 * time.Millisecond)
	alive.quiet(10 * time.Millisecond)
	if c.muxCount(0) != 1 {
		t.Fatal("the socket that answers was closed too")
	}
}

// A machine that stops reading must not stall the socket: its channel is closed for falling
// behind, and the others go on.
func TestASlowMachineLosesOnlyItsChannel(t *testing.T) {
	c := newCluster(t, 1)
	c.enrol("alice", "slow", "fine")
	fine := c.machine(0, "alice", "fine", newKey(t))
	// A machine that proves its key and then reads nothing more.
	slow := c.machine(0, "alice", "slow", newKey(t))
	stuck := make(chan struct{})
	defer close(stuck)
	go func() {
		// Take the one reader's place: frames pile up unread in slow.frames, which is full
		// after 1024, and then in the socket.
		for range 1024 {
			slow.frames <- nil
		}
		<-stuck
	}()
	m := c.mux(0, 0, "alice")
	m.dial(1, "slow")
	m.dial(2, "fine")
	m.send(2, sc.KindOpen, `{}`)
	fine.frame(t)
	big := strings.Repeat("x", 64<<10)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			ch, k, p := m.frame()
			if ch == 1 && k == sc.KindClose {
				if p != sc.ReasonBackpressure {
					t.Errorf("the slow machine's channel closed with %q", p)
				}
				return
			}
		}
	}()
	deadline := time.Now().Add(20 * time.Second)
sending:
	for time.Now().Before(deadline) {
		select {
		case <-closed:
			break sending
		default:
			m.send(1, sc.KindTransport, big)
		}
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the slow machine's channel was never closed")
	}
	m.send(2, sc.KindTransport, "still here")
	if _, k, p := fine.frame(t); k != sc.KindTransport || string(p) != "still here" {
		t.Fatalf("the other machine got %d %q", k, p)
	}
}

// An account may hold only so many client sockets at one process. The one past the limit is
// refused before it is accepted, other accounts are not affected, and a socket that closes
// gives its place back.
func TestTheRelayLimitsSocketsPerAccount(t *testing.T) {
	c := newCluster(t, 1)
	c.s[0].MaxClientSockets = 2
	a1 := c.mux(0, 0, "alice")
	c.mux(0, 0, "alice")
	if m, code := openMux(t, c.h[0].srv.URL, c.h[0].ticket("web:alice"), nil); m != nil || code != http.StatusTooManyRequests {
		t.Fatalf("a third socket for alice: %v %d", m, code)
	}
	c.mux(0, 0, "bob")
	a1.ws.Close(websocket.StatusNormalClosure, "")
	waitFor(t, "alice's closed socket to be given back", func() bool {
		c.s[0].mu.Lock()
		defer c.s[0].mu.Unlock()
		return c.s[0].muxOwners["alice"] == 1
	})
	c.mux(0, 0, "alice")
}

// The default limit applies when none is set, and a negative one turns it off.
func TestTheSocketLimitDefaults(t *testing.T) {
	s := &Server{}
	for range DefaultMaxClientSockets {
		if !s.holdSocket("alice") {
			t.Fatal("refused under the default limit")
		}
	}
	if s.holdSocket("alice") {
		t.Fatal("took one past the default limit")
	}
	s.dropSocket("alice")
	if !s.holdSocket("alice") {
		t.Fatal("a socket given back was not reusable")
	}
	s = &Server{MaxClientSockets: -1}
	for range DefaultMaxClientSockets + 1 {
		if !s.holdSocket("alice") {
			t.Fatal("refused with no limit")
		}
	}
}

// A refused dial sets nothing up for its channel, and a client that dials faster than it
// takes its refusals loses the socket rather than costing the relay a goroutine each.
func TestRefusalsAreBounded(t *testing.T) {
	accepted := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accepted <- ws
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseNow()
	closed := make(chan error, 1)
	go func() {
		for {
			if _, _, err := client.Read(ctx); err != nil {
				closed <- err
				return
			}
		}
	}()
	ws := <-accepted
	mctx, mcancel := context.WithCancel(ctx)
	defer mcancel()
	m := &muxSocket{s: &Server{}, ws: ws, ctx: mctx, cancel: mcancel, chans: map[uint32]*muxChan{},
		refusals: make(chan []byte, 1)}
	// Nothing writes the refusals here: the first waits, the second finds the queue full.
	if !m.dial(1, []byte(`not json`)) {
		t.Fatal("a refused dial broke the numbering")
	}
	if len(m.chans) != 0 || m.active != 0 || m.s.stats.muxChannels.Load() != 0 || len(m.refusals) != 1 {
		t.Fatalf("a refused dial left %d channels, %d active, %d counted, %d refusals queued",
			len(m.chans), m.active, m.s.stats.muxChannels.Load(), len(m.refusals))
	}
	if mctx.Err() != nil {
		t.Fatal("the socket closed with room for the refusal")
	}
	m.dial(2, []byte(`not json`))
	if mctx.Err() == nil {
		t.Fatal("the socket stayed open with its refusals queue full")
	}
	select {
	case err := <-closed:
		if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			t.Fatalf("the socket closed with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the client was not told")
	}
}

// Refused dials a client reads in time are each told, and the socket stays open.
func TestManyRefusalsAreEachTold(t *testing.T) {
	c := newCluster(t, 1)
	m := c.mux(0, 0, "alice")
	for ch := uint32(1); ch <= muxRefusing; ch++ {
		m.send(ch, sc.KindDial, `not json`)
	}
	for ch := uint32(1); ch <= muxRefusing; ch++ {
		m.want(ch, sc.KindClose, sc.ReasonProtocolError)
	}
	m.dial(muxRefusing+1, "nobody")
	m.want(muxRefusing+1, sc.KindClose, sc.ReasonHostOffline)
}
