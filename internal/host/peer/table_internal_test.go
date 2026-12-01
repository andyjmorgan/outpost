package peer

import (
	"context"
	"encoding/json"
	"errors"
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
func testPeer(t *testing.T, rec *Record, info func() any) (*Peer, *answers) {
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

func grantRecord(scopes []string, expires time.Time) *Record {
	return &Record{ClientID: "grant-1", Scopes: scopes, Grant: &Grant{ID: "g", ExpiresAt: expires,
		IdleSeconds: int64(time.Hour.Seconds()), LastUsed: time.Now()}}
}

// A grant stops at its deadline: a call made after it is refused and the channel closes, even
// though the channel still holds the record it opened with and no sweep has run.
func TestGrantRefusedPastItsDeadline(t *testing.T) {
	p, out := testPeer(t, grantRecord([]string{ScopeView, ScopeSteer}, time.Now().Add(time.Hour)), nil)
	if err := p.allow("sessions.watch"); err != nil {
		t.Fatalf("a live grant was refused: %v", err)
	}
	p.rec.Load().Grant.ExpiresAt = time.Now().Add(-time.Millisecond)
	var we *wire.Error
	if err := p.allow("sessions.watch"); !errors.As(err, &we) || we.Code != CodeForbidden {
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
	if !p.local(request(t, MethodHostInfo)) {
		t.Fatal("host.info fell through")
	}
	if got := out.last(t); got.Error == nil || got.Error.Code != CodeForbidden {
		t.Fatalf("host.info after the deadline: %+v", got)
	}
	// A browser's key has no deadline.
	b, _ := testPeer(t, &Record{ClientID: "browser", Scopes: AllScopes}, nil)
	if err := b.allow("sessions.watch"); err != nil {
		t.Fatalf("browser: %v", err)
	}
}

// host.info describes the machine only to a key that may read it. A steer-only grant still
// learns its own scopes, which is what it needs to go on.
func TestHostInfoNeedsView(t *testing.T) {
	info := func() any { return map[string]string{"hostname": "box", "user": "me", "home": "/home/me"} }
	for _, c := range []struct {
		scopes   []string
		wantHost bool
	}{
		{[]string{ScopeSteer}, false},
		{[]string{ScopeView}, true},
		{[]string{ScopeView, ScopeSteer}, true},
	} {
		p, out := testPeer(t, grantRecord(c.scopes, time.Now().Add(time.Hour)), info)
		if !p.local(request(t, MethodHostInfo)) {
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
	g, _ := testPeer(t, grantRecord([]string{ScopeView, ScopeSteer}, time.Now().Add(time.Hour)), nil)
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
