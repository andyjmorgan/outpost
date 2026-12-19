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

	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/hubtest"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// fakeTokens hands out "tok-N", each valid for life.
type fakeTokens struct {
	n, invalidated atomic.Int64
	life           time.Duration
	cur            atomic.Pointer[string]
	exp            atomic.Int64
}

func (f *fakeTokens) Token(context.Context) (string, time.Time, error) {
	if p := f.cur.Load(); p != nil {
		return *p, time.Unix(0, f.exp.Load()), nil
	}
	tok := "tok-" + string(rune('0'+f.n.Add(1)))
	f.cur.Store(&tok)
	exp := time.Now().Add(f.life)
	f.exp.Store(exp.UnixNano())
	return tok, exp, nil
}

func (f *fakeTokens) Invalidate() {
	f.invalidated.Add(1)
	f.cur.Store(nil)
}

func TestAuthRefreshAndRevoke(t *testing.T) {
	hub := hubtest.New()
	defer hub.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tokens := &fakeTokens{life: 300 * time.Millisecond}
	client := conn.New(conn.Config{
		URL: hub.URL, DeviceID: "d", Tokens: tokens, Router: rpc.NewRouter(),
		Hello:   func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: "d", Protocol: wire.Protocol} },
		Backoff: []time.Duration{20 * time.Millisecond}, RefreshBefore: 100 * time.Millisecond, AuthRetry: 50 * time.Millisecond,
	})
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	host, err := hub.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := host.Header.Get("Authorization"); got != "Bearer tok-1" {
		t.Fatalf("authorization header: %q", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for host.Auths.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if host.Auths.Load() < 2 {
		t.Fatalf("host.auth sent %d times", host.Auths.Load())
	}
	// 4403: revoked, the client stops.
	if err := host.Close(4403, "revoked"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, conn.ErrRevoked) {
			t.Fatalf("after 4403: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("client did not stop after 4403")
	}
}

// A relay from before alert kinds refuses the field. The agent sends the alert again without
// it: such a relay alerts the phone every time, which is the most a kind could ask for.
func TestNotifyOperatorOnARelayFromBeforeKinds(t *testing.T) {
	hub := hubtest.New()
	t.Cleanup(hub.Close)
	var mu sync.Mutex
	var got []string
	hub.Answer = func(msg *wire.Message) *wire.Message {
		if msg.Method != wire.MethodHostNotifyOperator {
			return nil
		}
		mu.Lock()
		got = append(got, string(msg.Params))
		mu.Unlock()
		var p map[string]any
		_ = json.Unmarshal(msg.Params, &p)
		if _, ok := p["kind"]; ok {
			return wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "invalid operator notification"))
		}
		resp, _ := wire.NewResult(msg.ID, wire.EmptyResult{})
		return resp
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client := conn.New(conn.Config{URL: hub.URL, DeviceID: "d",
		Hello: func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: "d", Protocol: wire.Protocol} }, Logf: t.Logf})
	done := make(chan struct{})
	go func() { _ = client.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	h, err := hub.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitHello(ctx); err != nil {
		t.Fatal(err)
	}
	const id = "ses_9da6c920-0d50-4fc6-8d01-dee465e4f184"
	msg := "Nightly job finished."
	if err := client.NotifyOperator(ctx, wire.HostNotifyOperatorParams{SessionID: wire.Ptr(id), Message: &msg, Kind: wire.Ptr(wire.NoticeKindInfo)}); err != nil {
		t.Fatalf("the alert was lost on an older relay: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || !strings.Contains(got[0], `"kind":"info"`) || strings.Contains(got[1], "kind") || !strings.Contains(got[1], msg) {
		t.Fatalf("sent %q", got)
	}
}

// Each connection sets every timer the device holds again before it says it is ready for wakes:
// a machine removed and enrolled again had them deleted at the control plane.
func TestEachConnectionSetsTheDevicesTimersAgainBeforeWakeReady(t *testing.T) {
	hub := hubtest.New()
	t.Cleanup(hub.Close)
	var mu sync.Mutex
	set := map[string]string{}
	hub.Answer = func(msg *wire.Message) *wire.Message {
		if msg.Method != wire.MethodHostWakeSet {
			return nil
		}
		var p wire.HostWakeSetParams
		_ = json.Unmarshal(msg.Params, &p)
		mu.Lock()
		set[p.ID] = p.At
		mu.Unlock()
		resp, _ := wire.NewResult(msg.ID, wire.EmptyResult{})
		return resp
	}
	at := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	held := map[string]time.Time{"00000000-0000-4000-8000-000000000001": at, "00000000-0000-4000-8000-000000000002": at.Add(time.Hour)}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client := conn.New(conn.Config{URL: hub.URL, DeviceID: "d", Router: rpc.NewRouter(),
		Hello:   func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: "d", Protocol: wire.Protocol} },
		Wake:    func(context.Context, string) error { return nil },
		Timers:  func(context.Context) (map[string]time.Time, error) { return held, nil },
		Backoff: []time.Duration{20 * time.Millisecond}, Logf: t.Logf})
	go func() { _ = client.Run(ctx) }()
	for round := range 2 {
		host, err := hub.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := host.Notification(ctx, wire.MethodHostWakeReady); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		if len(set) != len(held) {
			t.Fatalf("connection %d: ready after setting %v", round, set)
		}
		for id, when := range held {
			if set[id] != wire.Time(when) {
				t.Fatalf("connection %d: %s set to %q", round, id, set[id])
			}
		}
		clear(set)
		mu.Unlock()
		// The next connection, as after a removal and enrolment again, sets them all again.
		_ = host.Close(1001, "going away")
	}
}

// A removal that ended the machine's sign-in is told apart from one that did not, and only by
// what the relay itself says: the reason of 4403, or its header on the 403. The agent deletes
// its saved sign-in on the first kind alone.
func TestRemovalThatEndedTheSignInIsToldApart(t *testing.T) {
	run := func(t *testing.T, url string, drive func(ctx context.Context)) error {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		client := conn.New(conn.Config{
			URL: url, DeviceID: "d", Tokens: &fakeTokens{life: time.Hour}, Router: rpc.NewRouter(),
			Hello:   func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: "d", Protocol: wire.Protocol} },
			Backoff: []time.Duration{20 * time.Millisecond},
		})
		done := make(chan error, 1)
		go func() { done <- client.Run(ctx) }()
		if drive != nil {
			drive(ctx)
		}
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			t.Fatal("the client did not stop")
		}
		return nil
	}
	closing := func(reason string) error {
		hub := hubtest.New()
		defer hub.Close()
		return run(t, hub.URL, func(ctx context.Context) {
			host, err := hub.Next(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := host.Close(4403, reason); err != nil {
				t.Fatal(err)
			}
		})
	}
	refusing := func(header string) error {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if header != "" {
				w.Header().Set(sc.SignInHeader, header)
			}
			http.Error(w, "no", http.StatusForbidden)
		}))
		defer srv.Close()
		return run(t, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	}
	for name, c := range map[string]struct {
		err   error
		ended bool
	}{
		"4403 saying the sign-in ended": {closing(sc.CloseSignInEnded), true},
		"4403 saying only removed":      {closing("device removed"), false},
		"403 with the relay's header":   {refusing(sc.SignInHeaderEnded), true},
		"403 from anything else":        {refusing(""), false},
		"403 with another header value": {refusing("fine"), false},
	} {
		if !errors.Is(c.err, conn.ErrRevoked) {
			t.Errorf("%s: %v is not a removal", name, c.err)
		}
		if errors.Is(c.err, conn.ErrSignInEnded) != c.ended {
			t.Errorf("%s: sign-in ended = %v, want %v (%v)", name, !c.ended, c.ended, c.err)
		}
	}
}
