package conn_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/hubtest"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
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
