package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

const (
	leaseClient = "0b0e1f0c-5d0f-4d0a-9d5b-3f1f3c0a7a11"
	otherClient = "7c1d2e3f-4a5b-4c6d-8e7f-9a0b1c2d3e4f"
)

// lease is what a client from before "seen" sends; leaseSeen what one sends that says which
// requests it shows.
func lease(client, kind, state string) string {
	return `{"client":"` + client + `","kind":"` + kind + `","state":"` + state + `"}`
}

func leaseSeen(client, kind, state string) string {
	return `{"client":"` + client + `","kind":"` + kind + `","state":"` + state + `","seen":true}`
}

func TestLeaseStore(t *testing.T) {
	t.Run("memory", func(t *testing.T) { checkLeaseStore(t, &MemoryStore{}) })
	t.Run("postgres", func(t *testing.T) { checkLeaseStore(t, openTestPostgres(t)) })
}

func checkLeaseStore(t *testing.T, store DeviceStore) {
	ctx := context.Background()
	owner, other := "lease-"+randomHex(5), "lease-"+randomHex(5)
	held := func(o, state string) bool {
		t.Helper()
		l, err := store.LeaseHeld(ctx, o, state)
		if err != nil {
			t.Fatal(err)
		}
		return l.Held
	}
	set := func(client, kind, state string, ttl time.Duration) {
		t.Helper()
		if err := store.SetLease(ctx, Lease{Owner: owner, Client: client, Kind: kind, State: state}, ttl); err != nil {
			t.Fatal(err)
		}
	}
	if held(owner, PresenceActive) {
		t.Fatal("a lease before any was set")
	}
	set(leaseClient, "web", PresenceActive, time.Minute)
	if !held(owner, PresenceActive) || held(owner, PresenceNearby) || held(other, PresenceActive) {
		t.Fatal("an active lease is the owner's alone, and only active")
	}
	// The same client saying something else replaces what it said.
	set(leaseClient, "desktop", PresenceNearby, time.Minute)
	if held(owner, PresenceActive) || !held(owner, PresenceNearby) {
		t.Fatal("a client's new state did not replace its old one")
	}
	// A second client stands beside the first, and giving one up leaves the other.
	set(otherClient, "web", PresenceActive, time.Minute)
	if err := store.DropLease(ctx, owner, leaseClient); err != nil {
		t.Fatal(err)
	}
	if held(owner, PresenceNearby) || !held(owner, PresenceActive) {
		t.Fatal("giving up one client's lease touched the other's")
	}
	if err := store.DropLease(ctx, other, otherClient); err != nil {
		t.Fatal(err)
	}
	// Whether every client in a state says what it shows: one that does not is enough.
	allSeen := func(state string) bool {
		t.Helper()
		l, err := store.LeaseHeld(ctx, owner, state)
		if err != nil {
			t.Fatal(err)
		}
		if l.Notices {
			t.Fatal("no client here shows notices")
		}
		return l.Seen
	}
	if allSeen(PresenceActive) || allSeen(PresenceNearby) {
		t.Fatal("a client that does not say what it shows, or none at all, counted as saying")
	}
	if err := store.SetLease(ctx, Lease{Owner: owner, Client: otherClient, Kind: "web", State: PresenceActive, Seen: true}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if !allSeen(PresenceActive) {
		t.Fatal("the one client in use says what it shows")
	}
	set(leaseClient, "desktop", PresenceActive, time.Minute)
	if allSeen(PresenceActive) {
		t.Fatal("a second client in use does not say what it shows")
	}
	if err := store.DropLease(ctx, owner, leaseClient); err != nil {
		t.Fatal(err)
	}
	if !held(owner, PresenceActive) {
		t.Fatal("another account gave this one's lease up")
	}
	// Not renewed, a lease runs out; renewed in time, it stands.
	set(otherClient, "web", PresenceActive, 300*time.Millisecond)
	time.Sleep(150 * time.Millisecond)
	set(otherClient, "web", PresenceActive, 300*time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	if !held(owner, PresenceActive) {
		t.Fatal("a renewed lease ran out at its first deadline")
	}
	waitFor(t, "the lease to run out", func() bool { return !held(owner, PresenceActive) })
	// Giving up a lease that is not held is not an error.
	if err := store.DropLease(ctx, owner, leaseClient); err != nil {
		t.Fatal(err)
	}
}

func TestPresenceEndpoint(t *testing.T) {
	tune(t, &leaseTTL, 400*time.Millisecond)
	store := &MemoryStore{}
	s := &Server{Auth: tokenAuth{}, Devices: store}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(func() { srv.Close(); s.Close() })
	h := &harness{t, srv}
	const path = "/api/v1/presence"
	if code, body := h.do("GET", "/api/v1/features", "", ""); code != 200 || !strings.Contains(body, `"presence":true`) || strings.Contains(body, "presence_only") {
		t.Fatalf("features: %d %s", code, body)
	}
	held := func(owner, state string) bool {
		t.Helper()
		l, err := store.LeaseHeld(t.Context(), owner, state)
		if err != nil {
			t.Fatal(err)
		}
		return l.Held
	}
	// A machine's token, or none, cannot say a person is here.
	for _, token := range []string{"", "host:alice"} {
		if code, _ := h.do("PUT", path, token, lease(leaseClient, "web", "active")); code != 401 {
			t.Fatalf("token %q: %d", token, code)
		}
	}
	for _, bad := range []string{
		`{`, lease("tab-1", "web", "active"), lease(leaseClient, "host", "active"), lease(leaseClient, "web", "busy"),
		lease(leaseClient, "web", "nearby"), lease(leaseClient, "ios", "nearby"), `{"kind":"web","state":"active"}`,
		strings.Repeat(" ", 2048) + lease(leaseClient, "web", "active"),
	} {
		if code, _ := h.do("PUT", path, "web:alice", bad); code != 400 {
			t.Fatalf("%s: %d", bad, code)
		}
	}
	if held("alice", PresenceActive) {
		t.Fatal("a refused report left a lease")
	}
	if code, _ := h.do("PUT", path, "web:alice", lease(strings.ToUpper(leaseClient), "web", "active")); code != 204 {
		t.Fatal(code)
	}
	if !held("alice", PresenceActive) || held("bob", PresenceActive) {
		t.Fatal("an active report did not make the account's own lease")
	}
	// A newer client's extra fields do not cost it the lease.
	if code, _ := h.do("PUT", path, "web:alice", `{"client":"`+otherClient+`","kind":"desktop","state":"nearby","window":"hidden"}`); code != 204 {
		t.Fatal(code)
	}
	if !held("alice", PresenceNearby) {
		t.Fatal("the desktop app's nearby was not kept")
	}
	// Another account cannot give this one's lease up.
	if code, _ := h.do("PUT", path, "web:bob", lease(leaseClient, "web", "away")); code != 204 {
		t.Fatal(code)
	}
	if !held("alice", PresenceActive) {
		t.Fatal("another account ended this one's lease")
	}
	if code, _ := h.do("PUT", path, "web:alice", lease(leaseClient, "web", "away")); code != 204 {
		t.Fatal(code)
	}
	if held("alice", PresenceActive) {
		t.Fatal("away did not give the lease up")
	}
	// A client that stops renewing stops counting.
	if code, _ := h.do("PUT", path, "web:alice", lease(leaseClient, "web", "active")); code != 204 {
		t.Fatal(code)
	}
	waitFor(t, "the lease to run out", func() bool { return !held("alice", PresenceActive) })
	// A deleted account's client, still signed in, makes no lease.
	if err := store.DeleteAccount(t.Context(), "alice", time.Now().Add(time.Hour), func(*GitHubAccount) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if code, _ := h.do("PUT", path, "web:alice", lease(leaseClient, "web", "active")); code != 401 {
		t.Fatalf("after deletion: %d", code)
	}
}

// machineAt puts a machine of owner's at the process, as its socket arriving would.
func machineAt(s *Server, owner string, clients ...string) *hostConn {
	h := &hostConn{id: "machine", owner: owner, clients: map[uint32]*clientConn{}}
	for i, typ := range clients {
		h.clients[uint32(i)] = &clientConn{clientType: typ}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hosts == nil {
		s.hosts = map[string]*hostConn{}
	}
	s.hosts[h.id] = h
	return h
}

// pushing reports whether a question from the account's machine would be sent to its phone at
// once.
func pushing(s *Server, h *hostConn) bool {
	return s.routePush(h, pushAlert{attention: wire.AttentionQuestion}) == pushNow
}

// waiting reports whether a question would wait for an app to say it was seen, and a session
// that only finished would be left to the app.
func waiting(s *Server, h *hostConn) bool {
	return s.routePush(h, pushAlert{attention: wire.AttentionQuestion}) == pushHold &&
		s.routePush(h, pushAlert{attention: wire.AttentionCompleted}) == pushNo
}

func TestPresenceDecidesThePush(t *testing.T) {
	ctx := t.Context()
	for _, only := range []bool{false, true} {
		name := "sockets and leases"
		if only {
			name = "presence_only"
		}
		t.Run(name, func(t *testing.T) {
			store := &MemoryStore{}
			s := &Server{Auth: tokenAuth{}, Devices: store, Features: Features{FeaturePresenceOnly: only}}
			_ = s.Handler()
			t.Cleanup(s.Close)
			h := machineAt(s, "alice")
			sockets := func(types ...string) {
				h.mu.Lock()
				defer h.mu.Unlock()
				h.clients = map[uint32]*clientConn{}
				for i, typ := range types {
					h.clients[uint32(i)] = &clientConn{clientType: typ}
				}
			}
			set := func(owner, client, kind, state string) {
				t.Helper()
				if err := store.SetLease(ctx, Lease{Owner: owner, Client: client, Kind: kind, State: state, Seen: true}, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			if !pushing(s, h) {
				t.Fatal("nobody there, and no push")
			}
			// A client from before leases, with only its socket: the tab in the background, the
			// desktop app in the tray, the iOS app the system has not closed yet. It holds the
			// push back until the flag, and never after.
			for _, app := range []string{"browser", "ios"} {
				sockets(app)
				if got := pushing(s, h); got != only {
					t.Fatalf("an open %s socket: push %v", app, got)
				}
			}
			// The MCP service's socket never counted.
			sockets("other")
			if !pushing(s, h) {
				t.Fatal("a socket that is no app held the push back")
			}
			// The iOS app in use says so itself, as any client does. It does not say what it
			// shows, so it is taken at its word that the person sees everything there.
			sockets("ios")
			if err := store.SetLease(ctx, Lease{Owner: "alice", Client: otherClient, Kind: "ios", State: PresenceActive}, time.Minute); err != nil {
				t.Fatal(err)
			}
			for _, kind := range []wire.Attention{wire.AttentionQuestion, wire.AttentionCompleted} {
				if route := s.routePush(h, pushAlert{attention: kind}); route != pushNo {
					t.Fatalf("the iOS app on screen: %s routed %d", kind, route)
				}
			}
			if err := store.DropLease(ctx, "alice", otherClient); err != nil {
				t.Fatal(err)
			}
			// Someone using an app, whatever sockets it has (the desktop app reaching only the
			// agent beside it has none here): a question waits to be seen, and a session that
			// finished is theirs to find.
			sockets()
			set("alice", leaseClient, "desktop", PresenceActive)
			if !waiting(s, h) {
				t.Fatal("someone is using an app, and a question did not wait for them")
			}
			// At the computer but not in Outpost is not in Outpost: nothing is kept from the
			// phone. A question only waits a while for the desktop app's notification to be
			// opened (alerts.go), and a session that finished shows none.
			set("alice", leaseClient, "desktop", PresenceNearby)
			if got := s.routePush(h, pushAlert{attention: wire.AttentionQuestion}); got != pushHoldNearby {
				t.Fatalf("a question with someone at the computer: %v", got)
			}
			if got := s.routePush(h, pushAlert{attention: wire.AttentionCompleted}); got != pushNow {
				t.Fatalf("a finished session with someone at the computer: %v", got)
			}
			// Another account's lease is not this one's.
			if err := store.DropLease(ctx, "alice", leaseClient); err != nil {
				t.Fatal(err)
			}
			set("bob", otherClient, "web", PresenceActive)
			if !pushing(s, h) {
				t.Fatal("another account's lease held the push back")
			}
			// One client away and another in use: in use.
			set("alice", otherClient, "web", PresenceActive)
			if !waiting(s, h) {
				t.Fatal("a second client is in use, and a question did not wait for it")
			}
			// A client from before it could say what it shows (a desktop build not yet updated)
			// is taken at its word that the person sees everything there: nothing waits, and
			// nothing is pushed, as before. One such client in use is enough.
			if err := store.SetLease(ctx, Lease{Owner: "alice", Client: leaseClient, Kind: "desktop", State: PresenceActive}, time.Minute); err != nil {
				t.Fatal(err)
			}
			for _, kind := range []wire.Attention{wire.AttentionQuestion, wire.AttentionApproval, wire.AttentionCompleted} {
				if route := s.routePush(h, pushAlert{attention: kind}); route != pushNo {
					t.Fatalf("an older client in use: %s routed %d", kind, route)
				}
			}
			for _, client := range []string{leaseClient, otherClient} {
				if err := store.DropLease(ctx, "alice", client); err != nil {
					t.Fatal(err)
				}
			}
			if !pushing(s, h) {
				t.Fatal("no push after the clients said away")
			}
			// An operator's alert has no kind and always goes to the phone.
			set("alice", leaseClient, "web", PresenceActive)
			if s.routePush(h, pushAlert{}) != pushNow {
				t.Fatal("an operator alert was held back")
			}
		})
	}
}

func TestExpiredLeasePushes(t *testing.T) {
	store := &MemoryStore{}
	s := &Server{Auth: tokenAuth{}, Devices: store, Features: Features{FeaturePresenceOnly: true}}
	_ = s.Handler()
	t.Cleanup(s.Close)
	h := machineAt(s, "alice", "browser")
	// The app crashed, the laptop slept, the network went: its socket may linger, its lease
	// does not.
	if err := store.SetLease(t.Context(), Lease{Owner: "alice", Client: leaseClient, Kind: "web", State: PresenceActive, Seen: true}, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !waiting(s, h) {
		t.Fatal("the lease stood, and a question did not wait")
	}
	waitFor(t, "the push once the lease ran out", func() bool { return pushing(s, h) })
}

// flakyLeases is a store that stops answering about leases once broken is set.
type flakyLeases struct {
	*MemoryStore
	broken atomic.Bool
}

func (f *flakyLeases) LeaseHeld(ctx context.Context, owner, state string) (Leased, error) {
	if f.broken.Load() {
		return Leased{}, errors.New("the store is unreachable")
	}
	return f.MemoryStore.LeaseHeld(ctx, owner, state)
}

// brokenLeases is a store that cannot answer about leases.
type brokenLeases struct{ *MemoryStore }

func (brokenLeases) LeaseHeld(context.Context, string, string) (Leased, error) {
	return Leased{}, errors.New("the store is unreachable")
}

func TestPushWhenTheStoreCannotSay(t *testing.T) {
	s := &Server{Auth: tokenAuth{}, Devices: brokenLeases{&MemoryStore{}}, Features: Features{FeaturePresenceOnly: true}}
	_ = s.Handler()
	t.Cleanup(s.Close)
	h := machineAt(s, "alice")
	if !pushing(s, h) {
		t.Fatal("a store error held the push back")
	}
}

// The lease arrives at one process and the machine's alert at another.
func TestLeaseHoldsThePushAtAnotherProcess(t *testing.T) {
	c := newCluster(t, 2)
	for _, s := range c.s {
		s.Features[FeaturePresenceOnly] = true
	}
	c.enrol("alice", "box")
	ws, _ := c.h[0].host("host:alice", "box")
	defer ws.CloseNow()
	waitFor(t, "the machine's socket", func() bool { return c.conn(0, "box") != nil })
	h := c.conn(0, "box")
	if !pushing(c.s[0], h) {
		t.Fatal("nobody there, and no push")
	}
	if code, _ := c.h[1].do("PUT", "/api/v1/presence", "web:alice", lease(leaseClient, "web", "active")); code != 204 {
		t.Fatal(code)
	}
	if pushing(c.s[0], h) {
		t.Fatal("a lease taken by the other process did not hold the push back")
	}
	if code, _ := c.h[1].do("PUT", "/api/v1/presence", "web:alice", lease(leaseClient, "web", "away")); code != 204 {
		t.Fatal(code)
	}
	if !pushing(c.s[0], h) {
		t.Fatal("no push after the client said away at the other process")
	}
}

// The live fault this fixes, end to end: the desktop app in the tray keeps its socket open and
// every alert stayed off the phone. With presence_only, the alert goes to the phone unless a
// client says someone is using it.
func TestAnIdleSocketNoLongerHoldsAlertsBack(t *testing.T) {
	a, _ := testAPNS(t)
	sent := make(chan string, 8)
	a.client.Transport = appleTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		sent <- string(b)
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	})
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, APNS: a, Features: Features{FeatureAPNS: true, FeaturePresenceOnly: true}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close(); s.Close() })
	h := &harness{t, srv}
	if code, _ := h.do("PUT", "/api/v1/push/installations/"+installID, "web:alice", `{"token":"aa","environment":"sandbox"}`); code != 204 {
		t.Fatal(code)
	}
	if code, _ := h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"machine"}`); code != 200 {
		t.Fatal(code)
	}
	ws, _ := h.host("host:alice", "machine")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	write := func(msg string) {
		t.Helper()
		if err := ws.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	// The answer to a ping shows the read loop has dealt with everything before it.
	ping := func() {
		t.Helper()
		write(`{"jsonrpc":"2.0","id":"p","method":"host.ping","params":{}}`)
		if _, b, err := readHost(ctx, ws); err != nil || !strings.Contains(string(b), `"pushEnabled":true`) {
			t.Fatalf("pong: %s %v", b, err)
		}
	}
	ping()
	seq := 0
	question := func() {
		t.Helper()
		seq++
		write(fmt.Sprintf(`{"jsonrpc":"2.0","method":"host.lifecycle","params":{"v":1,"seq":%d,"at":%q,"attention":"question","sessionId":"ses_9da6c920-0d50-4fc6-8d01-dee465e4f184"}}`, seq, wire.Time(time.Now())))
		ping()
	}
	pushed := func(want bool, when string) {
		t.Helper()
		select {
		case got := <-sent:
			if !want {
				t.Fatalf("%s: pushed %s", when, got)
			}
		case <-time.After(300 * time.Millisecond):
			if want {
				t.Fatalf("%s: no push", when)
			}
		}
	}
	// The app in the tray: a browser socket to the account's machine, and nobody at it.
	waitFor(t, "the machine's socket", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.hosts["machine"] != nil
	})
	s.mu.Lock()
	machine := s.hosts["machine"]
	s.mu.Unlock()
	machine.mu.Lock()
	machine.clients[9] = &clientConn{clientType: "browser"}
	machine.mu.Unlock()
	// It has no socket behind it to close when the machine's goes.
	defer func() {
		machine.mu.Lock()
		delete(machine.clients, 9)
		machine.mu.Unlock()
	}()
	question()
	pushed(true, "app in the tray")
	const path = "/api/v1/presence"
	if code, _ := h.do("PUT", path, "web:alice", lease(leaseClient, "desktop", "active")); code != 204 {
		t.Fatal(code)
	}
	// A build of the app from before it said what it shows: taken at its word, as before.
	question()
	pushed(false, "someone using the app")
	if code, _ := h.do("PUT", path, "web:alice", lease(leaseClient, "desktop", "away")); code != 204 {
		t.Fatal(code)
	}
	question()
	pushed(true, "window closed to the tray again")
}
