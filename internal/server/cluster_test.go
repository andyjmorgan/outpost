package server

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/flynn/noise"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Several server processes over one store, with a real mesh between them. With
// OUTPOST_TEST_DATABASE_URL set the store is PostgreSQL, each process with its own pool and
// its own LISTEN connection; otherwise it is one MemoryStore they share.

type cluster struct {
	t *testing.T
	s []*Server
	h []*harness
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func newCluster(t *testing.T, n int) *cluster {
	t.Helper()
	stores := make([]DeviceStore, n)
	if dsn := os.Getenv("OUTPOST_TEST_DATABASE_URL"); dsn != "" {
		for i := range stores {
			p, err := OpenPostgres(context.Background(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.pool.Close)
			if i == 0 {
				if _, err := p.pool.Exec(context.Background(), `TRUNCATE devices, directory, preferences, relay_pods, relay_tickets, relay_presence, relay_leases CASCADE`); err != nil {
					t.Fatal(err)
				}
			}
			stores[i] = p
		}
	} else {
		shared := &MemoryStore{}
		for i := range stores {
			stores[i] = shared
		}
	}
	c := &cluster{t: t}
	for i := range n {
		addr := freeAddr(t)
		s := &Server{Auth: tokenAuth{}, Devices: stores[i], LocalMCP: true, SiblingAccess: true, ProveTimeout: 2 * time.Second,
			Features: Features{}, MeshListen: addr, MeshAdvertise: addr, Logf: func(f string, a ...any) { t.Logf("pod %d: "+f, append([]any{i}, a...)...) }}
		if err := s.Start(); err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(s.Handler())
		t.Cleanup(func() {
			srv.CloseClientConnections()
			srv.Close()
			s.Close()
		})
		c.s = append(c.s, s)
		c.h = append(c.h, &harness{t, srv})
	}
	return c
}

func (c *cluster) enrol(owner string, ids ...string) {
	c.t.Helper()
	for _, id := range ids {
		if code, _ := c.h[0].do("POST", "/api/v1/devices/enrol", "host:"+owner, `{"deviceId":"`+id+`","name":"`+id+`"}`); code != 200 {
			c.t.Fatalf("enrol %s: %d", id, code)
		}
	}
}

func (c *cluster) conn(pod int, id string) *hostConn {
	c.s[pod].mu.Lock()
	defer c.s[pod].mu.Unlock()
	return c.s[pod].hosts[id]
}

// tune sets a timing for one test. Call it before the processes start: it is put back only
// after they have stopped.
func tune(t *testing.T, v *time.Duration, d time.Duration) {
	old := *v
	*v = d
	t.Cleanup(func() { *v = old })
}

// waitFor polls until ok, or fails the test with what.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// machine is a fake agent on one process: it proves its key, and collects snapshots, binary
// frames and the notifications it does not know.
type machine struct {
	*fakeHost
	frames chan []byte
	others chan string
}

func (c *cluster) machine(pod int, owner, id string, key noise.DHKey) *machine {
	c.t.Helper()
	m := c.connect(pod, owner, id, key)
	m.snapshot(c.t)
	waitFor(c.t, id+" to be ready on pod "+fmt.Sprint(pod), func() bool {
		h := c.conn(pod, id)
		return h != nil && h.siblingReady()
	})
	return m
}

// connect opens the machine's socket without waiting for it to be admitted.
func (c *cluster) connect(pod int, owner, id string, key noise.DHKey) *machine {
	c.t.Helper()
	ws, _, err := dialHost(c.t, c.h[pod].srv.URL, "host:"+owner, id)
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { ws.CloseNow() })
	ws.SetReadLimit(frameLimit)
	f := &fakeHost{ws: ws, snapshots: make(chan wire.DirectorySnapshotParams, 64), closed: make(chan error, 1)}
	m := &machine{fakeHost: f, frames: make(chan []byte, 1024), others: make(chan string, 64)}
	announce, _ := wire.NewNotification(wire.MethodHostKey, wire.HostKeyParams{PublicKey: hex.EncodeToString(key.Public)})
	f.send(announce)
	go func() {
		for {
			typ, data, err := ws.Read(context.Background())
			if err != nil {
				f.closed <- err
				return
			}
			if typ == websocket.MessageBinary {
				m.frames <- data
				continue
			}
			var msg wire.Message
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Method {
			case wire.MethodDirectorySnapshot:
				var p wire.DirectorySnapshotParams
				json.Unmarshal(msg.Params, &p)
				f.snapshots <- p
			case wire.MethodHostProve:
				go f.prove(&msg, owner, id, key, answerGood)
			default:
				if msg.Method != "" {
					m.others <- msg.Method
				}
			}
		}
	}()
	return m
}

func (m *machine) frame(t *testing.T) (uint32, byte, []byte) {
	t.Helper()
	select {
	case b := <-m.frames:
		ch, kind, payload, _ := sc.SplitFrame(b)
		return ch, kind, payload
	case <-time.After(5 * time.Second):
		t.Fatal("the machine got no frame")
	}
	return 0, 0, nil
}

func (m *machine) sendFrame(ch uint32, kind byte, payload []byte) {
	_ = m.ws.Write(context.Background(), websocket.MessageBinary, sc.Frame(ch, kind, payload))
}

// browserChannel is the channel a oneChannel client reaches its machine on.
const browserChannel = 1

// oneChannel is a client with a socket of its own and one machine on it, on channel 1: what
// the Go client (internal/client) and so the MCP service open for each connection.
type oneChannel struct{ *muxClient }

// browser opens a client socket at a process, with a ticket from another, and dials device on
// it. The int is the answer to the upgrade: 101, or the status it was refused with (nil).
func (c *cluster) browser(ticketPod, pod int, owner, device string) (*oneChannel, int) {
	c.t.Helper()
	return dialOne(c.t, c.h[pod].srv.URL, c.h[ticketPod].ticket("web:"+owner), device, http.Header{"X-Outpost-Client": {"browser"}})
}

// dialOne opens a socket at base with ticket and dials device on channel 1.
func dialOne(t *testing.T, base, ticket, device string, header http.Header) (*oneChannel, int) {
	t.Helper()
	m, code := openMux(t, base, ticket, header)
	if m == nil {
		return nil, code
	}
	m.dial(browserChannel, device)
	return &oneChannel{m}, code
}

// refusal is the reason a dial of device from a client at pod is refused with; it fails the
// test if the dial is not answered at all.
func (c *cluster) refusal(ticketPod, pod int, owner, device string) string {
	c.t.Helper()
	cli, code := c.browser(ticketPod, pod, owner, device)
	if cli == nil {
		c.t.Fatalf("opening the socket: %d", code)
	}
	k, p := clientFrame(c.t, cli)
	if k != sc.KindClose {
		c.t.Fatalf("dialling %s was answered with kind %d %q", device, k, p)
	}
	return string(p)
}

// Close closes the client's socket.
func (o *oneChannel) Close(code websocket.StatusCode, reason string) error {
	return o.ws.Close(code, reason)
}

// ended waits for the channel to end: a close frame on it, or the socket closing. It returns
// the reason, or "socket closed".
func (o *oneChannel) ended(t *testing.T) string {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case b := <-o.frames:
			if ch, kind, reason, _ := sc.SplitFrame(b); ch == browserChannel && kind == sc.KindClose {
				return string(reason)
			}
		case <-o.closed:
			return "socket closed"
		case <-deadline:
			t.Fatal("the channel stayed open")
			return ""
		}
	}
}

// clientFrame is the next frame on the client's channel.
func clientFrame(t *testing.T, cli *oneChannel) (byte, []byte) {
	t.Helper()
	ch, kind, payload := cli.frame()
	if ch != browserChannel {
		t.Fatalf("a frame on channel %d", ch)
	}
	return kind, []byte(payload)
}

func clientSend(t *testing.T, cli *oneChannel, kind byte, payload string) {
	t.Helper()
	cli.send(browserChannel, kind, payload)
}

func (c *cluster) hosts(pod int, owner string) map[string]map[string]any {
	c.t.Helper()
	code, body := c.h[pod].do("GET", "/api/v1/hosts", "web:"+owner, "")
	if code != 200 {
		c.t.Fatalf("hosts: %d %s", code, body)
	}
	var out struct{ Hosts []map[string]any }
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		c.t.Fatal(err)
	}
	byID := map[string]map[string]any{}
	for _, h := range out.Hosts {
		byID[h["hostId"].(string)] = h
	}
	return byID
}

// A client that arrives at one process reaches a machine whose socket is at another, both
// ways, in order, with the machine's close reason and the client's leaving carried across.
func TestAClientReachesAMachineHeldByAnotherProcess(t *testing.T) {
	c := newCluster(t, 3)
	c.enrol("alice", "box1")
	m := c.machine(0, "alice", "box1", newKey(t))
	// The ticket is issued by a third process: any process redeems it.
	cli, code := c.browser(2, 1, "alice", "box1")
	if code != 101 {
		t.Fatalf("connect: %d", code)
	}
	clientSend(t, cli, sc.KindOpen, `{"v":1}`)
	ch, kind, payload := m.frame(t)
	if kind != sc.KindOpen || string(payload) != `{"v":1}` {
		t.Fatalf("the machine got %d %q", kind, payload)
	}
	for i := range 50 {
		clientSend(t, cli, sc.KindTransport, fmt.Sprintf("up %d", i))
		m.sendFrame(ch, sc.KindTransport, fmt.Appendf(nil, "down %d", i))
	}
	for i := range 50 {
		if _, k, p := m.frame(t); k != sc.KindTransport || string(p) != fmt.Sprintf("up %d", i) {
			t.Fatalf("up %d: %d %q", i, k, p)
		}
		if k, p := clientFrame(t, cli); k != sc.KindTransport || string(p) != fmt.Sprintf("down %d", i) {
			t.Fatalf("down %d: %d %q", i, k, p)
		}
	}
	// The machine refuses and closes: what it sent first still arrives, then its reason.
	m.sendFrame(ch, sc.KindTransport, []byte("last"))
	m.sendFrame(ch, sc.KindClose, []byte("refused"))
	if k, p := clientFrame(t, cli); k != sc.KindTransport || string(p) != "last" {
		t.Fatalf("before the close: %d %q", k, p)
	}
	if k, p := clientFrame(t, cli); k != sc.KindClose || string(p) != "refused" {
		t.Fatalf("the close: %d %q", k, p)
	}
	if _, k, p := m.frame(t); k != sc.KindClose || string(p) != "client_gone" {
		t.Fatalf("the machine was told %d %q", k, p)
	}

	// A client that leaves: the machine is told, across the mesh.
	cli, _ = c.browser(1, 1, "alice", "box1")
	clientSend(t, cli, sc.KindOpen, `{}`)
	ch2, _, _ := m.frame(t)
	cli.Close(websocket.StatusNormalClosure, "")
	if got, k, p := m.frame(t); got != ch2 || k != sc.KindClose || string(p) != "client_gone" {
		t.Fatalf("after the client left: %d %d %q", got, k, p)
	}

	// Another account's machine, and one that is not connected, look the same from any process.
	c.enrol("bob", "bobbox")
	c.machine(0, "bob", "bobbox", newKey(t))
	c.enrol("alice", "off")
	for _, id := range []string{"bobbox", "off", "nobody"} {
		if reason := c.refusal(1, 2, "alice", id); reason != sc.ReasonHostOffline {
			t.Fatalf("%s: %q", id, reason)
		}
	}
	// A ticket works once, wherever it is tried.
	ticket := c.h[0].ticket("web:alice")
	if got := c.h[1].client(ticket, "box1"); got != "open" {
		t.Fatalf("first use: %s", got)
	}
	for pod := range c.h {
		if got := c.h[pod].client(ticket, "box1"); got != "http_401" {
			t.Fatalf("second use at pod %d: %s", pod, got)
		}
	}
}

// Two machines of one account at two processes reach each other, the first frame the caller
// sends without waiting stays in order behind the open, and either hanging up tells the other.
func TestMachinesAtTwoProcessesReachEachOther(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1", "box2")
	a := c.machine(0, "alice", "box1", newKey(t))
	b := c.machine(1, "alice", "box2", newKey(t))
	a.dial(dialCh, "box2")
	a.sendFrame(dialCh, sc.KindHandshake, []byte("hello"))
	bch, kind, payload := b.frame(t)
	var open struct{ Sibling, Pattern string }
	json.Unmarshal(payload, &open)
	if kind != sc.KindOpen || open.Sibling != "box1" || open.Pattern != "IK" {
		t.Fatalf("the target's open: %d %q", kind, payload)
	}
	if got, k, p := b.frame(t); got != bch || k != sc.KindHandshake || string(p) != "hello" {
		t.Fatalf("the first frame: %d %q", k, p)
	}
	for i := range 30 {
		a.sendFrame(dialCh, sc.KindTransport, fmt.Appendf(nil, "to b %d", i))
		b.sendFrame(bch, sc.KindTransport, fmt.Appendf(nil, "to a %d", i))
	}
	for i := range 30 {
		if _, k, p := b.frame(t); k != sc.KindTransport || string(p) != fmt.Sprintf("to b %d", i) {
			t.Fatalf("to b %d: %q", i, p)
		}
		if got, k, p := a.frame(t); got != dialCh || k != sc.KindTransport || string(p) != fmt.Sprintf("to a %d", i) {
			t.Fatalf("to a %d: %q", i, p)
		}
	}
	// The caller hangs up: the target is told why.
	a.sendFrame(dialCh, sc.KindClose, []byte("done"))
	if got, k, p := b.frame(t); got != bch || k != sc.KindClose || string(p) != "done" {
		t.Fatalf("the target after the caller hung up: %d %q", k, p)
	}
	// The target hangs up: the caller is told why.
	a.dial(dialCh+1, "box2")
	bch, _, _ = b.frame(t)
	b.sendFrame(bch, sc.KindClose, []byte(sc.ReasonUnknownSibling))
	if got, k, p := a.frame(t); got != dialCh+1 || k != sc.KindClose || string(p) != sc.ReasonUnknownSibling {
		t.Fatalf("the caller after the target hung up: %d %q", k, p)
	}
	// The target's socket goes: the caller is told it has gone.
	a.dial(dialCh+2, "box2")
	b.frame(t)
	b.ws.CloseNow()
	if got, k, p := a.frame(t); got != dialCh+2 || k != sc.KindClose || string(p) != sc.ReasonHostGone {
		t.Fatalf("the caller after the target went: %d %q", k, p)
	}
	// And once it is offline, or belongs to someone else, the answer is one and the same.
	c.enrol("bob", "bobbox")
	c.machine(1, "bob", "bobbox", newKey(t))
	waitFor(t, "box2 to be released", func() bool { return !c.hosts(0, "alice")["box2"]["online"].(bool) })
	for i, target := range []string{"box2", "bobbox", "nobody"} {
		ch := dialCh + 10 + uint32(i)
		a.dial(ch, target)
		if got, k, p := a.frame(t); got != ch || k != sc.KindClose || string(p) != sc.ReasonTargetOffline {
			t.Fatalf("to %s: %d %q", target, k, p)
		}
	}
}

func (m *machine) dial(ch uint32, target string) {
	p, _ := json.Marshal(map[string]string{"target": target})
	m.sendFrame(ch, sc.KindDial, p)
}

// A reason crosses from one process to the other while the caller's own frames are still on
// their way. The target may hang up then, since a machine does not wait for its target's
// answer before it sends: that the caller's frames can no longer be sent says nothing about
// how the channel ended. And the caller may hang up with frames still queued behind its reason.
func TestAReasonCrossesProcessesWhileTheCallerSends(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1", "box2")
	a := c.machine(0, "alice", "box1", newKey(t))
	b := c.machine(1, "alice", "box2", newKey(t))
	// Enough for the caller to be sending still when the channel ends, in fewer frames than a
	// link queues: the caller is never closed for falling behind.
	talk := func(ch uint32) {
		for range linkQueue / 2 {
			a.sendFrame(ch, sc.KindTransport, make([]byte, 16<<10))
		}
	}
	// The target's next open: what the caller sent on earlier channels may still be arriving.
	opened := func() uint32 {
		ch, kind, _ := b.frame(t)
		for kind != sc.KindOpen {
			ch, kind, _ = b.frame(t)
		}
		return ch
	}
	for i := range 10 {
		ch := dialCh + uint32(i)
		a.dial(ch, "box2")
		sent := make(chan struct{})
		go func() {
			defer close(sent)
			talk(ch)
		}()
		b.sendFrame(opened(), sc.KindClose, []byte(sc.ReasonUnknownSibling))
		if got, k, p := a.frame(t); got != ch || k != sc.KindClose || string(p) != sc.ReasonUnknownSibling {
			t.Fatalf("dial %d: the caller after the target hung up: %d %q", i, k, p)
		}
		<-sent
	}
	for i := range 10 {
		ch := dialCh + 100 + uint32(i)
		a.dial(ch, "box2")
		a.sendFrame(ch, sc.KindHandshake, []byte("hello"))
		// The caller's first frame reaching the target says the two ends are joined: a caller
		// that hangs up before then has no far end to give its reason to.
		bch := opened()
		if got, k, _ := b.frame(t); got != bch || k != sc.KindHandshake {
			t.Fatalf("dial %d: the first frame: %d on %d", i, k, got)
		}
		talk(ch)
		a.sendFrame(ch, sc.KindClose, []byte("done"))
		got, k, p := b.frame(t)
		for k == sc.KindTransport {
			got, k, p = b.frame(t)
		}
		if got != bch || k != sc.KindClose || string(p) != "done" {
			t.Fatalf("dial %d: the target after the caller hung up: %d %q", i, k, p)
		}
	}
	// The caller's process has read all the caller sent once it answers a later dial.
	a.dial(dialCh+200, "nobody")
	if _, k, p := a.frame(t); k != sc.KindClose || string(p) != sc.ReasonTargetOffline {
		t.Fatalf("to nobody: %d %q", k, p)
	}
}

// lastFrame is the calling end of a mesh stream, counting what is sent on it.
type lastFrame struct {
	grpc.ClientStream
	sent int
}

func (l *lastFrame) SendMsg(any) error { l.sent++; return nil }
func (l *lastFrame) CloseSend() error  { return nil }

// Nothing is sent on a mesh stream after its sending side was closed. gRPC aborts a stream
// that is, and the abort can reach the other process before the reason sent ahead of it.
func TestNothingIsSentOnAMeshStreamAfterItsLastFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cs := &lastFrame{}
		st := &meshStream{cs: cs, stats: &relayStats{}, cancel: func() {}}
		if err := st.send([]byte{sc.KindClose}); err != nil {
			t.Fatal(err)
		}
		st.finish()
		if err := st.send([]byte{sc.KindTransport}); err == nil || cs.sent != 1 {
			t.Fatalf("after the last frame: %d frames sent, %v", cs.sent, err)
		}
	})
}

// heldStream is the answering end of a mesh stream whose sends wait until they are let go.
type heldStream struct {
	grpc.ServerStream
	ctx  context.Context
	hold chan struct{}
	sent chan []byte
}

func (h *heldStream) Context() context.Context { return h.ctx }

func (h *heldStream) RecvMsg(any) error {
	<-h.ctx.Done()
	return h.ctx.Err()
}

func (h *heldStream) SendMsg(m any) error {
	select {
	case <-h.hold:
	case <-h.ctx.Done():
		return h.ctx.Err()
	}
	h.sent <- m.(*wrapperspb.BytesValue).Value
	return nil
}

// A link that ends at this process stays on the mesh until the far end has been sent the
// reason: the link is closed a moment before the reason goes out, and a stream ended in that
// moment reaches the far end with no reason at all. A far end that does not take the reason
// is cut off after a while all the same.
func TestALinkStaysOnTheMeshUntilItsReasonIsSent(t *testing.T) {
	for _, taken := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ss := &heldStream{ctx: ctx, hold: make(chan struct{}), sent: make(chan []byte, 1)}
			st := newServed(ss)
			// Joined to the stream as mesh.serve joins it.
			l := &link{host: &hostConn{}, out: make(chan []byte, linkQueue), done: make(chan struct{})}
			l.wire(func(kind byte, payload []byte) error { return st.send(nil, append([]byte{kind}, payload...)) },
				func(reason []byte) {
					_ = st.send(nil, append([]byte{sc.KindClose}, reason...))
					st.end()
				})
			// The handler returning is what ends the stream.
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				(&Server{}).pumpLink(ctx, l, st.next)
			}()
			isEnded := func() bool {
				synctest.Wait()
				select {
				case <-ended:
					return true
				default:
					return false
				}
			}
			go l.hungUp([]byte(sc.ReasonUnknownSibling))
			if isEnded() {
				t.Fatal("the stream ended before the far end was sent the reason")
			}
			if !taken {
				time.Sleep(meshDial)
				if !isEnded() {
					t.Fatal("a far end that does not take the reason still holds the stream")
				}
				return
			}
			close(ss.hold)
			if !isEnded() {
				t.Fatal("the stream is still open after the reason was sent")
			}
			if b := <-ss.sent; b[0] != sc.KindClose || string(b[1:]) != sc.ReasonUnknownSibling {
				t.Fatalf("the far end was sent %d %q", b[0], b[1:])
			}
		})
	}
}

// A newer connection of a machine at another process takes it over: the older socket is
// closed with the retryable code, its clients are told the machine moved, and every process
// then finds the machine at its new home. A connection with another key is refused.
func TestANewerConnectionAtAnotherProcessTakesOver(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1")
	key := newKey(t)
	old := c.machine(0, "alice", "box1", key)
	cli, _ := c.browser(0, 0, "alice", "box1")
	clientSend(t, cli, sc.KindOpen, `{}`)
	old.frame(t)

	impostor := c.connect(1, "alice", "box1", newKey(t))
	if code := impostor.closeCode(t); code != websocket.StatusTryAgainLater {
		t.Fatalf("another key at another process closed with %d", code)
	}
	if c.conn(0, "box1") == nil {
		t.Fatal("the impostor displaced the proven connection")
	}

	newer := c.machine(1, "alice", "box1", key)
	if code := old.closeCode(t); code != closeFenced {
		t.Fatalf("the older socket closed with %d", code)
	}
	if k, p := clientFrame(t, cli); k != sc.KindClose || string(p) != sc.ReasonRelayMoved {
		t.Fatalf("the client on the older socket was told %d %q", k, p)
	}
	if c.conn(0, "box1") != nil {
		t.Fatal("the older process still holds the machine")
	}
	// A client arriving at the old process now reaches the machine at the new one.
	for pod := range c.h {
		if !c.hosts(pod, "alice")["box1"]["online"].(bool) {
			t.Fatalf("pod %d lists the machine offline", pod)
		}
		cli, code := c.browser(pod, pod, "alice", "box1")
		if code != 101 {
			t.Fatalf("connect at pod %d: %d", pod, code)
		}
		clientSend(t, cli, sc.KindOpen, fmt.Sprintf(`{"pod":%d}`, pod))
		if _, k, p := newer.frame(t); k != sc.KindOpen || string(p) != fmt.Sprintf(`{"pod":%d}`, pod) {
			t.Fatalf("at pod %d the machine got %d %q", pod, k, p)
		}
	}
}

// Removing a machine through one process closes its socket at another, for good.
func TestRemovalReachesTheProcessThatHoldsTheSocket(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1")
	m := c.machine(0, "alice", "box1", newKey(t))
	if code, _ := c.h[1].do("DELETE", "/api/v1/devices/box1", "web:alice", ""); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	if code := m.closeCode(t); code != closeRevoked {
		t.Fatalf("the removed machine's socket closed with %d", code)
	}
	if reason := c.refusal(0, 0, "alice", "box1"); reason != sc.ReasonHostOffline {
		t.Fatalf("the removed machine is still reachable: %q", reason)
	}
}

// A change to the directory made at one process reaches the machines at the others.
func TestDirectoryChangesReachMachinesAtEveryProcess(t *testing.T) {
	c := newCluster(t, 3)
	c.enrol("alice", "box1", "box2")
	a := c.machine(0, "alice", "box1", newKey(t))
	b := c.machine(1, "alice", "box2", newKey(t))
	named := func(m *machine, sibling, want string) {
		t.Helper()
		for {
			snap := m.snapshot(t)
			if len(snap.Siblings) == 1 && snap.Siblings[0].DeviceID == sibling && snap.Siblings[0].Name == want {
				return
			}
		}
	}
	// Renamed at a process that holds neither machine.
	if code, _ := c.h[2].do("PATCH", "/api/v1/devices/box2", "web:alice", `{"displayName":"second"}`); code != 204 {
		t.Fatalf("rename: %d", code)
	}
	named(a, "box2", "second")
	if code, _ := c.h[2].do("PUT", "/api/v1/devices/box1/level", "web:alice", `{"level":"steer"}`); code != 204 {
		t.Fatalf("level: %d", code)
	}
	for {
		if snap := b.snapshot(t); len(snap.Siblings) == 1 && snap.Siblings[0].Level == wire.MachineLevel(LevelSteer) {
			break
		}
	}
	// Removed at another process: the sibling's next snapshot leaves it out.
	if code, _ := c.h[1].do("DELETE", "/api/v1/devices/box2", "web:alice", ""); code != 204 {
		t.Fatal("remove")
	}
	for {
		if snap := a.snapshot(t); len(snap.Siblings) == 0 {
			break
		}
	}
}

// The Machines page is the same at every process: online, the key the machine proved, and
// what its agent said it runs.
func TestEveryProcessListsTheSameMachines(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1", "box2")
	key := newKey(t)
	m := c.machine(0, "alice", "box1", key)
	hello, _ := wire.NewNotification(wire.MethodHostHello, map[string]any{"os": "linux", "arch": "arm64", "agentVersion": "9.9.9", "protocol": 1})
	m.send(hello)
	waitFor(t, "the hello to be recorded", func() bool { return c.hosts(1, "alice")["box1"]["agentVersion"] == "9.9.9" })
	for pod := range c.h {
		got := c.hosts(pod, "alice")
		one := got["box1"]
		if one["online"] != true || one["hostKey"] != hex.EncodeToString(key.Public) || one["connectedAt"] == nil || one["access"] != "applied" || one["os"] != "linux" {
			t.Fatalf("pod %d lists box1 as %v", pod, one)
		}
		if two := got["box2"]; two["online"] != false || two["hostKey"] != nil || two["access"] != "waiting" {
			t.Fatalf("pod %d lists box2 as %v", pod, two)
		}
	}
	m.ws.CloseNow()
	for pod := range c.h {
		waitFor(t, "box1 to be listed offline", func() bool { return c.hosts(pod, "alice")["box1"]["online"] == false })
	}
}

// An alert is held back while the account has an app open, even on another of its machines at
// another process, and goes out once that app has closed.
func TestAnAppOpenAtAnotherProcessHoldsBackAnAlert(t *testing.T) {
	tune(t, &presenceEvery, 50*time.Millisecond)
	c := newCluster(t, 2)
	c.enrol("alice", "box1", "box2")
	c.machine(0, "alice", "box1", newKey(t))
	b := c.machine(1, "alice", "box2", newKey(t))
	alert := pushAlert{attention: wire.AttentionApproval}
	if c.s[0].routePush(c.conn(0, "box1"), alert) != pushNow {
		t.Fatal("with no app open the alert was held back")
	}
	cli, _ := c.browser(1, 1, "alice", "box2")
	clientSend(t, cli, sc.KindOpen, `{}`)
	b.frame(t)
	waitFor(t, "the alert to be held back", func() bool { return c.s[0].routePush(c.conn(0, "box1"), alert) == pushNo })
	// An operator's own alert always goes out.
	if c.s[0].routePush(c.conn(0, "box1"), pushAlert{}) != pushNow {
		t.Fatal("an explicit alert was held back")
	}
	cli.Close(websocket.StatusNormalClosure, "")
	waitFor(t, "the alert to go out again", func() bool { return c.s[0].routePush(c.conn(0, "box1"), alert) == pushNow })
}

// Changes to one account's preferences arriving at two processes at once each get their own
// revision, and none is lost.
func TestPreferenceChangesAtTwoProcessesDoNotCollide(t *testing.T) {
	c := newCluster(t, 2)
	const each = 25
	var mu sync.Mutex
	revs := map[float64]bool{}
	var wg sync.WaitGroup
	for pod := range c.h {
		for i := range each {
			wg.Go(func() {
				code, body := c.h[pod].do("PUT", "/api/v1/preferences", "web:alice", fmt.Sprintf(`{"mcp":%t}`, i%2 == 0))
				if code != 200 {
					t.Errorf("put: %d %s", code, body)
					return
				}
				var out map[string]any
				json.Unmarshal([]byte(body), &out)
				rev, _ := out["mcpRevision"].(float64)
				mu.Lock()
				defer mu.Unlock()
				if rev == 0 || revs[rev] {
					t.Errorf("revision %v was handed out twice", rev)
				}
				revs[rev] = true
			})
		}
	}
	wg.Wait()
	if len(revs) != 2*each {
		t.Fatalf("%d revisions for %d changes", len(revs), 2*each)
	}
}

// quiet is a store whose events never arrive, as when a process's LISTEN connection is down.
type quiet struct{ DeviceStore }

func (quiet) Subscribe(ctx context.Context, _ func(Event)) { <-ctx.Done() }

// A process that hears nothing still finds out on its own: a takeover, a removal and a
// directory change all reach the sockets it holds at its next check.
func TestAProcessThatMissesEveryEventStillCatchesUp(t *testing.T) {
	tune(t, &recheckEvery, 100*time.Millisecond)
	store := &MemoryStore{}
	c := &cluster{t: t}
	for i := range 2 {
		var devices DeviceStore = store
		if i == 0 {
			devices = quiet{store}
		}
		s := &Server{Auth: tokenAuth{}, Devices: devices, SiblingAccess: true, ProveTimeout: 2 * time.Second}
		srv := httptest.NewServer(s.Handler())
		t.Cleanup(func() { srv.CloseClientConnections(); srv.Close(); s.Close() })
		c.s, c.h = append(c.s, s), append(c.h, &harness{t, srv})
	}
	c.enrol("alice", "box1", "box2", "box3")
	key := newKey(t)
	one := c.machine(0, "alice", "box1", key)
	two := c.machine(0, "alice", "box2", newKey(t))
	three := c.machine(0, "alice", "box3", newKey(t))
	// A directory change made elsewhere.
	if code, _ := c.h[1].do("PATCH", "/api/v1/devices/box3", "web:alice", `{"displayName":"third"}`); code != 204 {
		t.Fatal("rename")
	}
	for {
		snap := two.snapshot(t)
		renamed := false
		for _, s := range snap.Siblings {
			renamed = renamed || s.Name == "third"
		}
		if renamed {
			break
		}
	}
	// A takeover elsewhere.
	c.connect(1, "alice", "box1", key)
	if code := one.closeCode(t); code != closeFenced {
		t.Fatalf("the replaced socket closed with %d", code)
	}
	// A removal elsewhere.
	if code, _ := c.h[1].do("DELETE", "/api/v1/devices/box3", "web:alice", ""); code != 204 {
		t.Fatal("remove")
	}
	if code := three.closeCode(t); code != closeRevoked {
		t.Fatalf("the removed machine's socket closed with %d", code)
	}
	st := &c.s[0].stats
	if st.corrections[correctedFenced].Load() != 1 || st.corrections[correctedRevoked].Load() != 1 || st.corrections[correctedDirectory].Load() < 1 {
		t.Fatalf("corrections counted: %d fenced, %d revoked, %d directory", st.corrections[correctedFenced].Load(), st.corrections[correctedRevoked].Load(), st.corrections[correctedDirectory].Load())
	}
}

// A machine whose socket says nothing is taken for dead, and stops being listed as connected.
func TestASilentMachineIsDropped(t *testing.T) {
	tune(t, &hostSilence, 300*time.Millisecond)
	c := newCluster(t, 2)
	c.enrol("alice", "box1")
	m := c.machine(0, "alice", "box1", newKey(t))
	if code := m.closeCode(t); code == closeRevoked || code == closeFenced {
		t.Fatalf("closed with %d", code)
	}
	waitFor(t, "the machine to be listed offline", func() bool { return c.hosts(1, "alice")["box1"]["online"] == false })
	if n := c.s[0].stats.closes[closedSilent].Load(); n != 1 {
		t.Fatalf("%d silent machines counted", n)
	}
}

// A process that stops is forgotten by the others' meshes, and a process started in its place
// is reached as a new one.
func TestTheMeshForgetsAProcessThatStopped(t *testing.T) {
	tune(t, &podHeartbeat, 50*time.Millisecond)
	tune(t, &podStale, 400*time.Millisecond)
	c := newCluster(t, 2)
	c.enrol("alice", "box1")
	m := c.machine(1, "alice", "box1", newKey(t))
	// reach dials the machine from a client at pod 0 and waits for it to be carried there.
	reach := func() {
		t.Helper()
		cli, code := c.browser(0, 0, "alice", "box1")
		if code != 101 {
			t.Fatalf("connect: %d", code)
		}
		clientSend(t, cli, sc.KindOpen, `{}`)
		if _, k, _ := m.frame(t); k != sc.KindOpen {
			t.Fatalf("the machine got kind %d", k)
		}
	}
	reach()
	peers := func() int {
		c.s[0].mesh.mu.Lock()
		defer c.s[0].mesh.mu.Unlock()
		return len(c.s[0].mesh.peers)
	}
	if peers() != 1 {
		t.Fatalf("%d mesh connections after one channel", peers())
	}
	// Many channels share the one connection.
	for range 20 {
		reach()
	}
	if peers() != 1 {
		t.Fatalf("%d mesh connections after 21 channels", peers())
	}
	c.h[1].srv.CloseClientConnections()
	c.s[1].Close()
	waitFor(t, "the connection to the stopped process to be dropped", func() bool { return peers() == 0 })
	if reason := c.refusal(0, 0, "alice", "box1"); reason != sc.ReasonHostOffline {
		t.Fatalf("a machine on a stopped process: %q", reason)
	}
}

// ---- draining ----

type staticToken string

func (s staticToken) Token(context.Context) (string, time.Time, error) {
	return string(s), time.Now().Add(time.Hour), nil
}
func (staticToken) Invalidate() {}

// echoPeers is the agent's side of its clients' channels: it answers every frame with the
// same payload, and counts how often its socket was swapped or lost.
type echoPeers struct {
	mu       sync.Mutex
	send     func([]byte) error
	attached atomic.Int64
	detached atomic.Int64
}

func (p *echoPeers) Attach(send func([]byte) error) {
	p.mu.Lock()
	p.send = send
	p.mu.Unlock()
	p.attached.Add(1)
}

func (p *echoPeers) HandleFrame(frame []byte) {
	if _, kind, _, ok := sc.SplitFrame(frame); !ok || kind != sc.KindTransport {
		return
	}
	p.mu.Lock()
	send := p.send
	p.mu.Unlock()
	if send != nil {
		go func() { _ = send(frame) }()
	}
}

func (p *echoPeers) Detach() {
	p.mu.Lock()
	p.send = nil
	p.mu.Unlock()
	p.detached.Add(1)
}

// balancer sends each new connection to the first process that says it is ready, as the
// service in front of the processes does.
func (c *cluster) balancer() *httptest.Server {
	proxies := make([]*httputil.ReverseProxy, len(c.h))
	for i, h := range c.h {
		u, _ := url.Parse(h.srv.URL)
		proxies[i] = httputil.NewSingleHostReverseProxy(u)
	}
	lb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i, s := range c.s {
			if s.Ready() {
				proxies[i].ServeHTTP(w, r)
				return
			}
		}
		http.Error(w, "no process is ready", http.StatusServiceUnavailable)
	}))
	c.t.Cleanup(func() { lb.CloseClientConnections(); lb.Close() })
	return lb
}

// Restarting a process is not an outage for what is on it. The real agent moves to another
// process when asked, without ever being offline or dropping to its reconnect backoff; a
// client on the old socket is told the machine moved and is served again at once; and the
// process is empty long before its time is up.
func TestDrainingMovesAMachineWithoutTakingItOffline(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1")
	lb := c.balancer()
	key := newKey(t)
	peers := &echoPeers{}
	var states sync.Map
	agent := conn.New(conn.Config{
		URL: "ws" + strings.TrimPrefix(lb.URL, "http") + "/api/v1/hosts/connect", DeviceID: "box1", Tokens: staticToken("host:alice"), Peers: peers,
		Hello: func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: "box1", Protocol: wire.Protocol} },
		Announce: func(notify func(string, any) error) {
			_ = notify(wire.MethodHostKey, map[string]string{"publicKey": hex.EncodeToString(key.Public)})
		},
		Prove: func(p wire.HostProveParams) (*wire.HostProveResult, error) {
			nonce, _ := hex.DecodeString(p.Nonce)
			eph, _ := hex.DecodeString(p.Ephemeral)
			mac, err := sc.ProveMAC(key.Private, key.Public, eph, nonce, "box1", "alice")
			if err != nil {
				return nil, err
			}
			return &wire.HostProveResult{PublicKey: hex.EncodeToString(key.Public), MAC: hex.EncodeToString(mac)}, nil
		},
		OnState: func(state string, _ error) { states.Store(state, true) },
		Logf:    func(f string, a ...any) { t.Logf("agent: "+f, a...) },
	})
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go agent.Run(ctx)
	waitFor(t, "the agent to connect to pod 0", func() bool { h := c.conn(0, "box1"); return h != nil && h.proof.Load() == proofOK })

	// One client through the process that will stay, one at the process that will go.
	echo := func(cli *oneChannel, text string) {
		t.Helper()
		clientSend(t, cli, sc.KindTransport, text)
		if k, p := clientFrame(t, cli); k != sc.KindTransport || string(p) != text {
			t.Fatalf("echo of %q: %d %q", text, k, p)
		}
	}
	far, _ := c.browser(1, 1, "alice", "box1")
	near, _ := c.browser(0, 0, "alice", "box1")
	echo(far, "before, by the mesh")
	echo(near, "before, directly")

	// Watch the Machines page throughout: the machine must never be listed offline.
	watching, offline := make(chan struct{}), atomic.Int64{}
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		for {
			select {
			case <-watching:
				return
			default:
			}
			if c.hosts(1, "alice")["box1"]["online"] != true {
				offline.Add(1)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()

	const grace = 20 * time.Second
	began := time.Now()
	drained := make(chan time.Duration, 1)
	go func() { c.s[0].Drain(0, grace); drained <- time.Since(began) }()
	// The client whose socket is at the process that goes is asked to move it.
	if msg := near.text(); msg.Method != MethodRelayRelocate {
		t.Fatalf("the client at the process that goes was sent %s", msg.Method)
	}
	// Both clients are told the machine moved, not that it had gone.
	for name, cli := range map[string]*oneChannel{"by the mesh": far, "directly": near} {
		if k, p := clientFrame(t, cli); k != sc.KindClose || string(p) != sc.ReasonRelayMoved {
			t.Fatalf("the client connected %s was told %d %q", name, k, p)
		}
	}
	// It moves: its old socket closes, and the process is left empty.
	near.Close(websocket.StatusNormalClosure, "")
	var took time.Duration
	select {
	case took = <-drained:
	case <-time.After(grace):
		t.Fatal("the drain did not finish")
	}
	if took > grace/2 {
		t.Fatalf("the drain took %s of its %s", took, grace)
	}
	waitFor(t, "the machine to be ready at pod 1", func() bool { h := c.conn(1, "box1"); return h != nil && h.proof.Load() == proofOK })
	close(watching)
	<-watched
	if n := offline.Load(); n != 0 {
		t.Fatalf("the machine was listed offline %d times during the drain", n)
	}
	if st := &c.s[0].stats; st.drainMoved.Load() != 1 || st.drainClosed.Load() != 0 || st.drainClientsClosed.Load() != 0 {
		t.Fatalf("the drain counted %d machines moved, %d closed, %d clients closed", st.drainMoved.Load(), st.drainClosed.Load(), st.drainClientsClosed.Load())
	}
	if _, was := states.Load(conn.StateDisconnected); was {
		t.Fatal("the agent reported a disconnect: it fell back to reconnecting")
	}
	if peers.detached.Load() != 0 || peers.attached.Load() != 2 {
		t.Fatalf("the agent's channels: attached %d times, lost %d times", peers.attached.Load(), peers.detached.Load())
	}
	// And a client that connects again at once, through the balancer's remaining process, works.
	again, code := c.browser(1, 1, "alice", "box1")
	if code != 101 {
		t.Fatalf("connecting again: %d", code)
	}
	echo(again, "after")
	t.Logf("drained in %s", took)
}

// An agent from before host.relocate ignores it: its socket is closed when the time is up,
// with the code that says connect again, and a new connection is refused meanwhile. Clients
// that did not move are told, channel by channel, that the path has gone (relay_moved), whether
// their machine is at this process or another, and their sockets are closed with the same code.
func TestDrainingClosesWhatDidNotMove(t *testing.T) {
	c := newCluster(t, 2)
	c.enrol("alice", "box1", "box2")
	m := c.machine(0, "alice", "box1", newKey(t))
	other := c.machine(1, "alice", "box2", newKey(t))
	edge, _ := c.browser(0, 0, "alice", "box2")
	clientSend(t, edge, sc.KindOpen, `{}`)
	other.frame(t)
	local, _ := c.browser(0, 0, "alice", "box1")
	clientSend(t, local, sc.KindOpen, `{}`)
	m.frame(t)
	done := make(chan struct{})
	go func() { c.s[0].Drain(0, 500*time.Millisecond); close(done) }()
	select {
	case method := <-m.others:
		if method != wire.MethodHostRelocate {
			t.Fatalf("the machine was sent %s", method)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the machine was not asked to move")
	}
	if _, _, err := dialHost(t, c.h[0].srv.URL, "host:alice", "box1"); err == nil {
		t.Fatal("a draining process took a new machine connection")
	}
	for name, cli := range map[string]*oneChannel{"of a machine elsewhere": edge, "of the machine that did not move": local} {
		if msg := cli.text(); msg.Method != MethodRelayRelocate {
			t.Fatalf("the client %s was sent %s", name, msg.Method)
		}
		if k, p := clientFrame(t, cli); k != sc.KindClose || string(p) != sc.ReasonRelayMoved {
			t.Fatalf("the client %s was told %d %q", name, k, p)
		}
		if code := cli.closeCode(); code != closeGoingAway {
			t.Fatalf("the socket of the client %s closed with %d", name, code)
		}
	}
	if code := m.closeCode(t); code != closeGoingAway {
		t.Fatalf("the machine's socket closed with %d", code)
	}
	<-done
	if st := &c.s[0].stats; st.drainMoved.Load() != 0 || st.drainClosed.Load() != 1 || st.closes[closedRestarting].Load() != 1 || st.drainClientsClosed.Load() != 2 {
		t.Fatalf("the drain counted %d machines moved, %d closed, %d clients closed", st.drainMoved.Load(), st.drainClosed.Load(), st.drainClientsClosed.Load())
	}
	if c.s[0].Ready() {
		t.Fatal("a drained process says it is ready")
	}
}

// What crosses between processes is counted where the channel was opened, and a frame a client
// sends or gets is counted as a WebSocket message once, at the process its socket is at.
func TestTelemetryCountsWhatCrossesProcesses(t *testing.T) {
	c := newCluster(t, 2)
	collect := captureOTLP(t, c.s[0])
	c.enrol("alice", "box1")
	key := newKey(t)
	m := c.machine(1, "alice", "box1", key)
	if reason := c.refusal(0, 0, "alice", "nobody"); reason != sc.ReasonHostOffline {
		t.Fatalf("no such machine: %q", reason)
	}
	cli, _ := c.browser(0, 0, "alice", "box1")
	clientSend(t, cli, sc.KindOpen, `{}`)
	ch, _, _ := m.frame(t)
	m.sendFrame(ch, sc.KindTransport, []byte("hello"))
	if k, p := clientFrame(t, cli); k != sc.KindTransport || string(p) != "hello" {
		t.Fatalf("the client got %d %q", k, p)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	values := collect(ctx)
	for key, want := range map[series]int64{
		{name: "outpost.relay.mesh.channels", label: "kind=client "}:            1,
		{name: "outpost.relay.mesh.channels", label: "kind=link "}:              0,
		{name: "outpost.relay.mesh.opens", label: "kind=client result=ok "}:     1,
		{name: "outpost.relay.mesh.opens", label: "kind=client result=failed "}: 0,
		{name: "outpost.relay.mesh.peers"}:                                      1,
		{name: "outpost.relay.mesh.messages", direction: "out"}:                 1,
		{name: "outpost.relay.mesh.messages", direction: "in"}:                  1,
		{name: "outpost.relay.mesh.bytes", direction: "in"}:                     6,
		{name: "outpost.relay.mesh.open.duration"}:                              1,
		// In: the two dials and the open. Out: the machine's frame. A refusal is not counted.
		{name: "outpost.relay.websocket.messages", channel: "relay", direction: "in"}:  3,
		{name: "outpost.relay.websocket.messages", channel: "relay", direction: "out"}: 1,
		{name: "outpost.relay.mux.dials", label: "result=ok "}:                         1,
		{name: "outpost.relay.mux.dials", label: "result=failed "}:                     1,
		{name: "outpost.relay.mux.sockets"}:                                            2,
		{name: "outpost.relay.draining"}:                                               0,
		{name: "outpost.relay.alerts.held", label: "outcome=seen "}:                    0,
		{name: "outpost.relay.alerts.held", label: "outcome=unseen "}:                  0,
		{name: "outpost.relay.host.closes", label: "reason=fenced "}:                   0,
		{name: "outpost.relay.drain.machines", label: "outcome=moved "}:                0,
	} {
		if got, ok := values[key]; !ok || got != want {
			t.Errorf("%+v: got %d (present=%t), want %d", key, got, ok, want)
		}
	}
	// The machine connects at the other process: this one's channel to it ends, and the
	// process that held it counts a takeover.
	c.machine(0, "alice", "box1", key)
	if n := c.s[1].stats.closes[closedFenced].Load(); n != 1 {
		t.Fatalf("%d takeovers counted", n)
	}
	clientFrame(t, cli)
	waitFor(t, "the channel to be counted closed", func() bool { return c.s[0].stats.meshChannels[0].Load() == 0 })
	// A connection with another key is refused, and counted.
	if code := c.connect(1, "alice", "box1", newKey(t)).closeCode(t); code != websocket.StatusTryAgainLater {
		t.Fatalf("another key closed with %d", code)
	}
	if n := c.s[1].stats.closes[closedKeyHeld].Load(); n != 1 {
		t.Fatalf("%d refusals counted", n)
	}
}

// A Labs change is an account change. Local MCP learns it on an already-connected host.
func TestOpenCodeLabsFollowsTheOwner(t *testing.T) {
	checkLabsFollowsTheOwner(t, FeatureOpenCode, func(p wire.DirectorySnapshotParams) *bool { return p.OpenCode })
}

func TestAgentMigrationLabsFollowsTheOwner(t *testing.T) {
	checkLabsFollowsTheOwner(t, FeatureAgentMigration, func(p wire.DirectorySnapshotParams) *bool { return p.AgentMigration })
}

func TestSessionReplyLabsFollowsTheOwner(t *testing.T) {
	checkLabsFollowsTheOwner(t, FeatureSessionReply, func(p wire.DirectorySnapshotParams) *bool { return p.SessionReply })
}

// The Inbox switch reaches machines, which offer named agents the question tools by it, and
// the MCP service, whose question tools answer by it.
func TestInboxLabsFollowsTheOwner(t *testing.T) {
	checkLabsFollowsTheOwner(t, FeatureInbox, func(p wire.DirectorySnapshotParams) *bool { return p.Inbox })
}

func TestPiLabsFollowsTheOwner(t *testing.T) {
	checkLabsFollowsTheOwner(t, FeaturePi, func(p wire.DirectorySnapshotParams) *bool { return p.Pi })
}

func checkLabsFollowsTheOwner(t *testing.T, feature string, field func(wire.DirectorySnapshotParams) *bool) {
	t.Helper()
	r := newCluster(t, 2)
	r.enrol("alice", "box1")
	f := startHost(t, r.h[0].srv.URL, "alice", "box1", newKey(t), answerGood)
	first := f.snapshot(t)
	if v := field(first); v == nil || *v {
		t.Fatalf("default snapshot: %+v", first)
	}
	for _, step := range []struct {
		body string
		on   bool
	}{{`{"on":true}`, true}, {`{"on":null}`, false}} {
		if code, body := r.h[1].do("PUT", "/api/v1/features/options/"+feature, "web:alice", step.body); code != 200 {
			t.Fatalf("Labs change: %d %s", code, body)
		}
		next := f.snapshot(t)
		if v := field(next); next.Revision <= first.Revision || v == nil || *v != step.on {
			t.Fatalf("snapshot: %+v", next)
		}
		first = next
		for _, user := range []string{"alice", "bob"} {
			want := user == "alice" && step.on
			for _, path := range []string{"/api/v1/features", "/api/v1/mcp-access"} {
				if (feature == FeatureAgentMigration || feature == FeatureSessionReply) && path == "/api/v1/mcp-access" {
					continue // Handoff and replies are only available to the local bridge.
				}
				code, body := r.h[1].do("GET", path, "web:"+user, "")
				var values map[string]bool
				if code != 200 || json.Unmarshal([]byte(body), &values) != nil || values[feature] != want {
					t.Fatalf("%s %s: %d %s", user, path, code, body)
				}
			}
		}
		if feature == FeatureAgentMigration || feature == FeatureSessionReply || feature == FeatureInbox {
			continue // not harnesses
		}
		// Switch back to a normal default so this is a fresh selection each time.
		r.h[1].do("PUT", "/api/v1/preferences", "web:alice", `{"defaultHarness":"codex"}`)
		code, body := r.h[1].do("PUT", "/api/v1/preferences", "web:alice", `{"defaultHarness":"`+feature+`"}`)
		if step.on && code != 200 || !step.on && code != 422 {
			t.Fatalf("default harness: %d %s", code, body)
		}
	}
}
