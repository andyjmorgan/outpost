package conn_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/hubtest"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func runAgainst(t *testing.T, url string) (chan error, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	client := conn.New(conn.Config{
		URL: url, DeviceID: "d", Tokens: &fakeTokens{life: time.Hour}, Router: rpc.NewRouter(),
		Hello:   func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: "d", Protocol: wire.Protocol} },
		Backoff: []time.Duration{20 * time.Millisecond},
	})
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	return done, ctx
}

func stopped(t *testing.T, done chan error, ctx context.Context) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		t.Fatal("the client did not stop")
	}
	return nil
}

// 4403 stops the agent whatever its reason. Only the relay's own reasons say what to do with
// the sign-in.
func TestA4403SaysWhatToDoWithTheSignIn(t *testing.T) {
	for reason, want := range map[string]conn.SignIn{
		conn.ReasonRemovedEnded: conn.SignInEnded,
		conn.ReasonRemovedKept:  conn.SignInKept,
		"device removed":        conn.SignInUnsaid,
		"revoked":               conn.SignInUnsaid,
	} {
		hub := hubtest.New()
		done, ctx := runAgainst(t, hub.URL)
		host, err := hub.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := host.Close(4403, reason); err != nil {
			t.Fatal(err)
		}
		err = stopped(t, done, ctx)
		if !errors.Is(err, conn.ErrRevoked) || conn.RemovedSignIn(err) != want {
			t.Errorf("4403 %q: %v, sign-in %v", reason, err, conn.RemovedSignIn(err))
		}
		hub.Close()
	}
}

// A 403 on connect stops the agent. Only one carrying the relay's header says what to do with
// the sign-in: a bare one may come from a proxy in front of it.
func TestA403OnConnectSaysWhatToDoWithTheSignInOnlyWhenMarked(t *testing.T) {
	for header, want := range map[string]conn.SignIn{"ended": conn.SignInEnded, "kept": conn.SignInKept, "": conn.SignInUnsaid, "other": conn.SignInUnsaid} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if header != "" {
				w.Header().Set(conn.RemovedHeader, header)
			}
			http.Error(w, "this device is not enrolled to this account", http.StatusForbidden)
		}))
		done, ctx := runAgainst(t, "ws"+strings.TrimPrefix(srv.URL, "http"))
		err := stopped(t, done, ctx)
		if !errors.Is(err, conn.ErrRevoked) || conn.RemovedSignIn(err) != want {
			t.Errorf("403 with %q: %v, sign-in %v", header, err, conn.RemovedSignIn(err))
		}
		srv.Close()
	}
}
