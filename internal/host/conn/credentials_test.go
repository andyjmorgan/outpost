package conn_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// stubRelay is a relay that decides each connection's fate: refuse the upgrade with a status,
// or accept it and answer host.auth as told.
type stubRelay struct {
	t *testing.T
	// refuse returns the status to refuse the nth connection (from 1) with, or 0 to accept it.
	refuse func(n int, auth string) int
	// authErr, when set, refuses every host.auth.
	authErr atomic.Bool

	mu      sync.Mutex
	auths   []string // the Authorization header of every connection attempt
	closes  []websocket.StatusCode
	refused []string // the tokens host.auth refused
	n       int
	conns   chan int // the attempt number of each accepted connection
}

func newStubRelay(t *testing.T, refuse func(n int, auth string) int) (*stubRelay, string) {
	r := &stubRelay{t: t, refuse: refuse, conns: make(chan int, 16)}
	srv := httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(srv.Close)
	return r, "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/hosts/connect"
}

func (r *stubRelay) attempts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.auths...)
}

func (r *stubRelay) serve(w http.ResponseWriter, req *http.Request) {
	auth := req.Header.Get("Authorization")
	r.mu.Lock()
	r.n++
	n := r.n
	r.auths = append(r.auths, auth)
	r.mu.Unlock()
	if code := r.refuse(n, auth); code != 0 {
		http.Error(w, http.StatusText(code), code)
		return
	}
	ws, err := websocket.Accept(w, req, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	r.conns <- n
	ctx := req.Context()
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			r.mu.Lock()
			r.closes = append(r.closes, websocket.CloseStatus(err))
			r.mu.Unlock()
			return
		}
		var msg wire.Message
		if json.Unmarshal(data, &msg) != nil || !msg.IsRequest() {
			continue
		}
		var reply *wire.Message
		switch msg.Method {
		case wire.MethodHostAuth:
			if r.authErr.Load() {
				var p wire.HostAuthParams
				_ = json.Unmarshal(msg.Params, &p)
				r.mu.Lock()
				r.refused = append(r.refused, p.Token)
				r.mu.Unlock()
				reply = wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "token refused"))
			} else {
				reply, _ = wire.NewResult(msg.ID, wire.HostAuthResult{Ok: true})
			}
		case wire.MethodHostPing:
			reply, _ = wire.NewResult(msg.ID, wire.HostPingResult{At: time.Now().UTC().Format(time.RFC3339Nano)})
		default:
			reply = wire.NewError(msg.ID, wire.Errorf(wire.CodeMethodNotFound, "stub: %s", msg.Method))
		}
		b, _ := json.Marshal(reply)
		_ = ws.Write(ctx, websocket.MessageText, b)
	}
}

func (r *stubRelay) next(ctx context.Context) int {
	r.t.Helper()
	select {
	case n := <-r.conns:
		return n
	case <-ctx.Done():
		r.t.Fatalf("no connection was accepted; attempts: %q", r.attempts())
		return 0
	}
}

func testClient(url string, tokens conn.TokenSource, fatal func(error) bool) *conn.Client {
	return conn.New(conn.Config{
		URL: url, DeviceID: "d", Tokens: tokens, Router: rpc.NewRouter(), Fatal: fatal,
		Hello:   func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: "d", Protocol: wire.Protocol} },
		Backoff: []time.Duration{20 * time.Millisecond}, RefreshBefore: 100 * time.Millisecond, AuthRetry: 50 * time.Millisecond,
	})
}

// A relay that answers the upgrade 401 does not take the token: the agent drops it, fetches a
// fresh one and connects with that, rather than retrying the refused one forever.
func TestA401AtConnectFetchesAFreshToken(t *testing.T) {
	relay, url := newStubRelay(t, func(n int, _ string) int {
		if n == 1 {
			return http.StatusUnauthorized
		}
		return 0
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tokens := &fakeTokens{life: time.Hour}
	client := testClient(url, tokens, nil)
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	if n := relay.next(ctx); n != 2 {
		t.Fatalf("connection %d accepted, want the second", n)
	}
	got := relay.attempts()
	if len(got) < 2 || got[0] != "Bearer tok-1" || got[1] != "Bearer tok-2" {
		t.Fatalf("attempts: %q, want tok-1 refused and then tok-2", got)
	}
	if tokens.invalidated.Load() < 1 {
		t.Fatal("the refused token was not invalidated")
	}
	cancel()
	<-done
}

// The relay refusing a refreshed token mid-connection (host.auth fails) closes the socket with
// 4401, and the agent reconnects with a token it fetched afresh, not the one refused.
func TestARefusedTokenRefreshReconnectsWithANewToken(t *testing.T) {
	relay, url := newStubRelay(t, func(int, string) int { return 0 })
	relay.authErr.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tokens := &fakeTokens{life: 300 * time.Millisecond}
	client := testClient(url, tokens, nil)
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	relay.next(ctx)
	if n := relay.next(ctx); n != 2 {
		t.Fatalf("connection %d, want a second one", n)
	}
	relay.mu.Lock()
	closes, refused := append([]websocket.StatusCode(nil), relay.closes...), append([]string(nil), relay.refused...)
	relay.mu.Unlock()
	if len(closes) == 0 || closes[0] != conn.CloseUnauthorized {
		t.Fatalf("the first socket closed with %v, want %d", closes, conn.CloseUnauthorized)
	}
	got := relay.attempts()
	if len(refused) == 0 || len(got) < 2 {
		t.Fatalf("refused %q, attempts %q", refused, got)
	}
	if got[1] == "Bearer "+refused[0] || got[1] == got[0] {
		t.Fatalf("reconnected with %q after %q was refused (first connection %q)", got[1], refused[0], got[0])
	}
	cancel()
	<-done
}

// revokingTokens hands out one token, then fails every refresh with err.
type revokingTokens struct {
	err   error
	calls atomic.Int64
}

func (r *revokingTokens) Token(context.Context) (string, time.Time, error) {
	if r.calls.Add(1) == 1 {
		return "tok-1", time.Now().Add(200 * time.Millisecond), nil
	}
	return "", time.Time{}, r.err
}

func (r *revokingTokens) Invalidate() {}

// A refresh token revoked while connected (the machine was removed, or its sign-in ended) is
// fatal: the agent closes the socket and stops instead of reconnecting with nothing to show.
func TestARevokedSignInStopsTheAgentMidConnection(t *testing.T) {
	relay, url := newStubRelay(t, func(int, string) int { return 0 })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	revoked := errors.New("the device's sign-in was revoked")
	client := testClient(url, &revokingTokens{err: revoked}, func(err error) bool { return errors.Is(err, revoked) })
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	relay.next(ctx)
	select {
	case err := <-done:
		if !errors.Is(err, revoked) {
			t.Fatalf("Run = %v, want the revocation", err)
		}
	case <-ctx.Done():
		t.Fatal("the agent did not stop after its sign-in was revoked")
	}
	time.Sleep(100 * time.Millisecond)
	if got := relay.attempts(); len(got) != 1 {
		t.Fatalf("connected %d times, want once: %q", len(got), got)
	}
	relay.mu.Lock()
	closes := append([]websocket.StatusCode(nil), relay.closes...)
	relay.mu.Unlock()
	if len(closes) != 1 || closes[0] != websocket.StatusNormalClosure {
		t.Fatalf("the socket closed with %v, want a normal closure", closes)
	}
}

// A refresh that fails for a reason retrying can fix (the issuer is down) is not fatal: the
// connection stays up and the agent tries again.
func TestATransientRefreshFailureKeepsTheConnection(t *testing.T) {
	relay, url := newStubRelay(t, func(int, string) int { return 0 })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tokens := &revokingTokens{err: errors.New("token refresh: 503 Service Unavailable")}
	client := testClient(url, tokens, func(error) bool { return false })
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	relay.next(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for tokens.calls.Load() < 4 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if tokens.calls.Load() < 4 {
		t.Fatalf("refreshes tried %d times, want retries", tokens.calls.Load())
	}
	select {
	case err := <-done:
		t.Fatalf("the agent stopped on a transient failure: %v", err)
	default:
	}
	relay.mu.Lock()
	closes := len(relay.closes)
	relay.mu.Unlock()
	if closes != 0 {
		t.Fatal("the socket was closed on a transient refresh failure")
	}
	cancel()
	<-done
}
