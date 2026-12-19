package peer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// answers collects what an endpoint sends.
type answers struct {
	mu   sync.Mutex
	msgs []*wire.Message
}

func (a *answers) write(m *wire.Message) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.msgs = append(a.msgs, m)
	return nil
}

func (a *answers) last(t *testing.T) *wire.Message {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.msgs) == 0 {
		t.Fatal("nothing was answered")
	}
	return a.msgs[len(a.msgs)-1]
}

// testPeer is a channel whose key is rec, served by a table that describes the host with info.
func testPeer(t *testing.T, rec *Record, info func() wire.HostHelloParams) (*Peer, *answers) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	out := &answers{}
	p := &Peer{t: &Table{HostID: "host-1", Info: info}, kill: make(chan string, 1), ctx: ctx, cancel: cancel, clientID: rec.ClientID}
	p.rec.Store(rec)
	p.ep = rpc.NewEndpoint(ctx, nil, out.write)
	return p, out
}

func request(t *testing.T, method string) *wire.Message {
	t.Helper()
	msg, _, err := wire.NewRequest(method, nil)
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

func grantRecord(scopes []string) *Record {
	return &Record{ClientID: "grant-1", Scopes: scopes, Grant: &Grant{ID: MCPGrantID, LastUsed: time.Now()}}
}

// A grant from before the one MCP key (one per sign-in, time-boxed) is refused even on a
// channel that opened with it, and the channel closes.
func TestLegacyGrantRefused(t *testing.T) {
	p, out := testPeer(t, grantRecord([]string{ScopeView, ScopeSteer}), nil)
	if err := p.allow(wire.MethodSessionsWatch); err != nil {
		t.Fatalf("the MCP grant was refused: %v", err)
	}
	p.rec.Load().Grant.ID = "sid-from-an-old-sign-in"
	var we *wire.Error
	if err := p.allow(wire.MethodSessionsWatch); !errors.As(err, &we) || we.Code != CodeForbidden {
		t.Fatalf("an expired grant was allowed: %v", err)
	}
	select {
	case why := <-p.kill:
		if why != sc.ReasonGrantExpired {
			t.Fatalf("closed with %q", why)
		}
	default:
		t.Fatal("the channel was not closed")
	}
	// The methods the channel answers itself are refused too.
	if !p.local(request(t, wire.MethodHostInfo)) {
		t.Fatal("host.info fell through")
	}
	if got := out.last(t); got.Error == nil || got.Error.Code != CodeForbidden {
		t.Fatalf("host.info with a legacy grant: %+v", got)
	}
	// A browser's key has no deadline.
	b, _ := testPeer(t, &Record{ClientID: "browser", Scopes: AllScopes}, nil)
	if err := b.allow(wire.MethodSessionsWatch); err != nil {
		t.Fatalf("browser: %v", err)
	}
}

// host.info describes the machine only to a key that may read it. A steer-only grant still
// learns its own scopes, which is what it needs to go on.
func TestHostInfoNeedsView(t *testing.T) {
	info := func() wire.HostHelloParams {
		return wire.HostHelloParams{Hostname: "box", User: "me", Home: "/home/me"}
	}
	for _, c := range []struct {
		scopes   []string
		wantHost bool
	}{
		{[]string{ScopeSteer}, false},
		{[]string{ScopeView}, true},
		{[]string{ScopeView, ScopeSteer}, true},
	} {
		p, out := testPeer(t, grantRecord(c.scopes), info)
		if !p.local(request(t, wire.MethodHostInfo)) {
			t.Fatal("host.info fell through")
		}
		got := out.last(t)
		if got.Error != nil {
			t.Fatalf("%v: %v", c.scopes, got.Error)
		}
		var res struct {
			HostID string          `json:"hostId"`
			Scopes []string        `json:"scopes"`
			Host   json.RawMessage `json:"host"`
		}
		if err := json.Unmarshal(got.Result, &res); err != nil {
			t.Fatal(err)
		}
		if res.HostID != "host-1" || len(res.Scopes) != len(c.scopes) {
			t.Fatalf("%v: %s", c.scopes, got.Result)
		}
		if hasHost := len(res.Host) > 0 && string(res.Host) != "null"; hasHost != c.wantHost {
			t.Fatalf("%v: host described = %v; want %v (%s)", c.scopes, hasHost, c.wantHost, got.Result)
		}
	}
}

// A handler is told the channel's key as it is: a grant's scopes and that it is delegated (one
// that may steer may also put a session in full access), a browser's scopes, and nothing for a
// key not trusted yet.
func TestWhoNamesTheKey(t *testing.T) {
	g, _ := testPeer(t, grantRecord([]string{ScopeView, ScopeSteer}), nil)
	if c := g.who(); !c.Delegated || !c.Has(ScopeSteer) || !c.Has(ScopeTerminal) || c.Has(ScopeFiles) || c.Has(ScopeAdmin) {
		t.Fatalf("grant: %+v", c)
	}
	b, _ := testPeer(t, &Record{ClientID: "browser", Scopes: AllScopes}, nil)
	if c := b.who(); c.Delegated || !c.Has(ScopeTerminal) || !c.Has(ScopeFiles) {
		t.Fatalf("browser: %+v", c)
	}
	b.rec.Store(nil)
	if c := b.who(); c.Delegated || len(c.Scopes) != 0 {
		t.Fatalf("untrusted: %+v", c)
	}
}

// An older server leaves relay out of its snapshot: machine-to-machine access is then off here,
// so named agents keep the public Outpost entry and nothing dials a relay that cannot bridge.
// A wake another machine set waits for this connection's snapshot before it is judged.
func TestAnOlderServerAndAWakeBeforeTheSnapshot(t *testing.T) {
	d := &Directory{Owner: "alice", DeviceID: "box1"}
	sib := wire.DirectorySibling{DeviceID: "box2", Name: "box2", NoisePub: fmt.Sprintf("%064x", 1), Level: wire.MachineLevelSteer}
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 1, LocalMCP: true, SiblingAccess: true, Siblings: []wire.DirectorySibling{sib}}); err != nil {
		t.Fatal(err)
	}
	if _, on := d.Switches(); on {
		t.Fatal("siblingAccess on from a server that cannot relay")
	}
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 2, LocalMCP: true, SiblingAccess: true, Relay: wire.Ptr(true), Siblings: []wire.DirectorySibling{sib}}); err != nil {
		t.Fatal(err)
	}
	if _, on := d.Switches(); !on {
		t.Fatal("siblingAccess off from a server that relays")
	}
	d.SetTrusted([]Machine{{DeviceID: "box2", NoisePub: sib.NoisePub, Level: "steer"}})
	can := CanWake(&Store{Dir: t.TempDir()}, d)
	if !can("sibling:box2") {
		t.Fatal("a steer sibling's wake with a fresh snapshot")
	}
	old := wakeReadyWait
	wakeReadyWait = 100 * time.Millisecond
	defer func() { wakeReadyWait = old }()
	d.Disconnected()
	if can("sibling:box2") {
		t.Fatal("judged by the cache after a reconnect")
	}
	go func() {
		time.Sleep(30 * time.Millisecond)
		sib.Level = wire.MachineLevelView
		_ = d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 3, LocalMCP: true, SiblingAccess: true, Relay: wire.Ptr(true), Siblings: []wire.DirectorySibling{sib}})
	}()
	if can("sibling:box2") {
		t.Fatal("a sibling lowered while this machine was offline still wakes")
	}
}

// One relay socket holds a bounded number of channels: an open past it is refused with a
// reason, and is held nowhere.
func TestARelaySocketHoldsABoundedNumberOfChannels(t *testing.T) {
	var mu sync.Mutex
	refused := map[uint32]string{}
	tb := &Table{HostID: "host-1", Store: &Store{}}
	tb.Attach(func(b []byte) error {
		if id, kind, reason, _ := sc.SplitFrame(b); kind == sc.KindClose && string(reason) == sc.ReasonTooManyChannels {
			mu.Lock()
			refused[id] = string(reason)
			mu.Unlock()
		}
		return nil
	})
	defer tb.Detach()

	open := func(id uint32) {
		tb.HandleFrame(sc.Frame(id, sc.KindOpen, []byte(`{"v":1,"clientId":"`+strings.Repeat("a", 32)+`","pattern":"IK"}`)))
	}
	for id := uint32(1); id <= maxPeers+3; id++ {
		open(id)
	}
	tb.mu.Lock()
	held := len(tb.peers)
	tb.mu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	if held != maxPeers || len(refused) != 3 || refused[maxPeers+1] == "" {
		t.Fatalf("held %d channels and refused %d, want %d and 3", held, len(refused), maxPeers)
	}
}

// A channel told to close does not read on: with a frame and the close both waiting, recv
// returns the close every time, rather than whichever select happens to pick.
func TestRecvPrefersCloseOverWaitingFrames(t *testing.T) {
	for i := 0; i < 200; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		p := &Peer{in: make(chan frame, 1), kill: make(chan string, 1), ctx: ctx, cancel: cancel}
		p.in <- frame{kind: sc.KindTransport}
		p.close(sc.ReasonLevelChanged)
		if _, why := p.recv(0); why != sc.ReasonLevelChanged {
			t.Fatalf("recv with a close waiting: got %q", why)
		}
		cancel()
	}
}
