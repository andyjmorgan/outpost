package peer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// A handler is told the channel's key as it is: a grant's scopes and that it is delegated, a
// browser's scopes, and nothing for a key not trusted yet.
func TestWhoNamesTheKey(t *testing.T) {
	g, _ := testPeer(t, grantRecord([]string{ScopeView, ScopeSteer}), nil)
	if c := g.who(); !c.Delegated || !c.Has(ScopeSteer) || c.Has(ScopeTerminal) {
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

// A sibling picks its method names: a huge one is cut before it is kept and reported, so a
// report stays far below the relay's frame limit.
func TestAccessLabelsAreBounded(t *testing.T) {
	var a accessLog
	huge := string(make([]byte, 2<<20))
	for i := range 1100 {
		a.add("box2", "view", fmt.Sprint(i)+huge, "refused:level")
	}
	events := a.take()
	if len(events) != 1000 {
		t.Fatalf("%d entries", len(events))
	}
	b, _ := json.Marshal(wire.HostAccessParams{Events: events})
	if len(b) > 768<<10 {
		t.Fatalf("a report of %d bytes", len(b))
	}
	for _, e := range events {
		if len(e.Method) > 64 {
			t.Fatalf("a method of %d bytes", len(e.Method))
		}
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
