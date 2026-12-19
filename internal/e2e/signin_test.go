package e2e

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
	"github.com/andyjmorgan/outpost/internal/server"
)

// signInAuth stands in for the identity provider's tokens: "host:alice:S1" is a host token of
// alice's from the provider's session S1, and "web:alice" her browser's.
type signInAuth struct{}

func (signInAuth) HostSignIn(_ context.Context, token string) (server.HostSignIn, error) {
	parts := strings.Split(token, ":")
	if len(parts) != 3 || parts[0] != "host" {
		return server.HostSignIn{}, errors.New("bad token")
	}
	return server.HostSignIn{Owner: parts[1], Session: parts[2], IssuedAt: time.Now()}, nil
}

func (a signInAuth) HostToken(ctx context.Context, token string) (string, error) {
	in, err := a.HostSignIn(ctx, token)
	return in.Owner, err
}

func (signInAuth) ClientToken(_ context.Context, token string) (string, error) {
	if owner, ok := strings.CutPrefix(token, "web:"); ok && owner != "" {
		return owner, nil
	}
	return "", errors.New("bad token")
}

func (a signInAuth) RelayToken(ctx context.Context, token string) (string, error) {
	return a.ClientToken(ctx, token)
}

func (signInAuth) Public() server.PublicConfig {
	return server.PublicConfig{Issuer: "https://issuer.example", ClientID: "outpost"}
}

// savedSignIn is the token a machine holds, as the agent's token source hands it out.
type savedSignIn string

func (s savedSignIn) Token(context.Context) (string, time.Time, error) {
	return string(s), time.Now().Add(time.Hour), nil
}
func (savedSignIn) Invalidate() {}

// Issue #106, with the agent's own connection code against the relay. A machine that was
// removed must not come back on what it holds: not the machine itself, and not a copy of its
// token and key in someone else's hands.
func TestARemovedMachineDoesNotComeBackOnItsSavedSignIn(t *testing.T) {
	store := &server.MemoryStore{}
	srv := &server.Server{Auth: signInAuth{}, Devices: store, Features: server.Features{server.FeatureRemoveEndsSignin: true}}
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)

	call := func(method, path, token, body string) *http.Response {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, hs.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	enrol := func(token string) *http.Response {
		return call("POST", "/api/v1/devices/enrol", token, `{"deviceId":"laptop","name":"laptop"}`)
	}
	static, err := sc.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	// run starts the agent's connection with the sign-in and key the machine holds.
	run := func(token string) chan error {
		client := conn.New(conn.Config{
			URL: "ws" + strings.TrimPrefix(hs.URL, "http") + "/api/v1/hosts/connect", DeviceID: "laptop",
			Tokens: savedSignIn(token), Router: rpc.NewRouter(), Backoff: []time.Duration{20 * time.Millisecond}, Logf: t.Logf,
			Hello: func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: "laptop", Protocol: wire.Protocol} },
			Prove: func(p wire.HostProveParams) (*wire.HostProveResult, error) {
				return peer.Prove(static, "laptop", "alice", p)
			},
			Announce: func(notify func(string, any) error) {
				_ = notify(wire.MethodHostKey, map[string]string{"publicKey": hex.EncodeToString(static.Public)})
			},
		})
		done := make(chan error, 1)
		go func() { done <- client.Run(ctx) }()
		return done
	}
	stopped := func(done chan error) error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			t.Fatal("the agent's connection did not stop")
		}
		return nil
	}
	proven := func(session string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if d, _ := store.Get(ctx, "laptop"); d != nil && d.Live && d.NoisePub != nil && d.SessionID == session {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the machine never proved its key from session %s", session)
			}
		}
	}

	if resp := enrol("host:alice:S1"); resp.StatusCode != 200 {
		t.Fatalf("enrol: %d", resp.StatusCode)
	}
	agent := run("host:alice:S1")
	proven("S1")

	// The owner removes it in an app. The agent is told its sign-in ended with it, which is
	// what makes it delete the one it saved.
	if resp := call("DELETE", "/api/v1/devices/laptop", "web:alice", ""); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove: %d", resp.StatusCode)
	}
	if err := stopped(agent); !errors.Is(err, conn.ErrSignInEnded) {
		t.Fatalf("the removed machine's agent stopped with: %v", err)
	}

	// A copy of everything the machine held, token and key, started somewhere else.
	if err := stopped(run("host:alice:S1")); !errors.Is(err, conn.ErrSignInEnded) {
		t.Fatalf("a copy of the removed machine stopped with: %v", err)
	}
	if resp := enrol("host:alice:S1"); resp.StatusCode != http.StatusForbidden || resp.Header.Get(sc.SignInHeader) != sc.SignInHeaderEnded {
		t.Fatalf("enrolling again on the saved sign-in: %d", resp.StatusCode)
	}
	if devices, _ := store.List(ctx, "alice"); len(devices) != 0 {
		t.Fatalf("the account has a machine again: %+v", devices)
	}

	// The owner signs in on the machine again: a new session, and it is back as itself.
	if resp := enrol("host:alice:S2"); resp.StatusCode != 200 {
		t.Fatalf("enrolling on a new sign-in: %d", resp.StatusCode)
	}
	run("host:alice:S2")
	proven("S2")
}
