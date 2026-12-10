package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/update"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

type updateSource func(context.Context) (*update.Release, error)

func (s updateSource) Name() string { return "test" }
func (s updateSource) Latest(ctx context.Context, _, _ string) (*update.Release, error) {
	return s(ctx)
}

// Every update here uses a private binary and a release signed with a throwaway key.
func hostUpdateFixture(t *testing.T) (*hostUpdates, *update.Updater, *atomic.Int32) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("new agent v0.1.2")
	sums := fmt.Appendf(nil, "%x  outpost-host-linux-amd64\n", sha256.Sum256(body))
	sig := update.Sign(key, "v0.1.2", sums)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sums":
			w.Write(sums)
		case "/sig":
			w.Write(sig)
		case "/binary":
			w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	bin := filepath.Join(dir, "outpost-host")
	if err := os.WriteFile(bin, []byte("old agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	u := &update.Updater{Current: "v0.1.1", Binary: bin, StateDir: dir, Retry: true,
		Keys: []update.ReleaseKey{{Name: "test", Key: pub}},
		Source: updateSource(func(context.Context) (*update.Release, error) {
			return &update.Release{Version: "v0.1.2", Asset: "outpost-host-linux-amd64", URL: srv.URL + "/binary",
				SumsURL: srv.URL + "/sums", SigURL: srv.URL + "/sig"}, nil
		}),
		Probe: func(_ context.Context, path string) (string, error) {
			b, err := os.ReadFile(path)
			return strings.TrimPrefix(string(b), "new agent "), err
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	restarts := &atomic.Int32{}
	s := &hostUpdates{ctx: ctx, newManual: func() (*update.Updater, error) { return u, nil },
		restart: func() { restarts.Add(1) }}
	t.Cleanup(func() {
		cancel()
		if s.done != nil {
			<-s.done // the automatic loop saves its final state before TempDir is removed
		}
	})
	return s, u, restarts
}

func TestHostUpdateRestartsOnlyAfterAnswer(t *testing.T) {
	s, u, restarts := hostUpdateFixture(t)
	s.loop.Busy = func() update.Hold { return update.Hold{NeedYou: 1, Turns: 1, Background: 1} }
	c := &rpc.Call{Ctx: s.ctx}
	res, err := s.apply(c, &wire.HostUpdateParams{Force: wire.Ptr(true)})
	if err != nil || !res.Restarting || res.Version != "v0.1.2" || restarts.Load() != 0 {
		t.Fatalf("before answer: %+v, %v, restarts %d", res, err, restarts.Load())
	}
	if b, _ := os.ReadFile(u.Binary); string(b) != "new agent v0.1.2" {
		t.Fatalf("binary = %q", b)
	}
	if b, _ := os.ReadFile(update.PrevPath(u.Binary)); string(b) != "old agent" {
		t.Fatalf("rollback binary = %q", b)
	}
	if _, err := s.apply(&rpc.Call{Ctx: s.ctx}, &wire.HostUpdateParams{Force: wire.Ptr(true)}); err == nil {
		t.Fatal("accepted another update before restarting")
	}
	c.RunAfter()
	if restarts.Load() != 1 {
		t.Fatal("did not restart after answering")
	}
}

func TestHostUpdateRefusesBusyWithoutForce(t *testing.T) {
	for _, h := range []update.Hold{{NeedYou: 1}, {Turns: 1}, {Background: 1}} {
		t.Run(h.String(), func(t *testing.T) {
			s, u, restarts := hostUpdateFixture(t)
			s.loop.Busy = func() update.Hold { return h }
			c := &rpc.Call{Ctx: s.ctx}
			_, err := s.apply(c, &wire.HostUpdateParams{})
			var we *wire.Error
			if !errors.As(err, &we) || we.Code != wire.CodeConflict {
				t.Fatalf("want conflict, got %v", err)
			}
			c.RunAfter()
			if b, _ := os.ReadFile(u.Binary); string(b) != "old agent" || restarts.Load() != 0 {
				t.Fatal("changed or restarted a busy machine")
			}
		})
	}
}

func TestHostUpdateDoesNotRestartCurrentOrOlderTarget(t *testing.T) {
	for _, version := range []string{"v0.1.2", "v0.1.3"} {
		t.Run(version, func(t *testing.T) {
			s, u, restarts := hostUpdateFixture(t)
			u.Current = version
			c := &rpc.Call{Ctx: s.ctx}
			res, err := s.apply(c, &wire.HostUpdateParams{Force: wire.Ptr(true)})
			if err != nil || res.Restarting || res.Version != version {
				t.Fatalf("%+v, %v", res, err)
			}
			c.RunAfter()
			if restarts.Load() != 0 {
				t.Fatal("restarted with no newer release")
			}
		})
	}
}

func TestHostUpdateRefusesUntrustedSignatureAndDevelopmentBuild(t *testing.T) {
	for _, kind := range []string{"signature", "development"} {
		t.Run(kind, func(t *testing.T) {
			s, u, restarts := hostUpdateFixture(t)
			if kind == "signature" {
				u.Keys = nil // the throwaway signing key is not a built-in trusted key
			} else {
				u.Current = "dev"
			}
			c := &rpc.Call{Ctx: s.ctx}
			if _, err := s.apply(c, &wire.HostUpdateParams{Force: wire.Ptr(true)}); err == nil {
				t.Fatal("accepted the update")
			}
			c.RunAfter()
			if b, _ := os.ReadFile(u.Binary); string(b) != "old agent" || restarts.Load() != 0 {
				t.Fatal("changed or restarted the machine")
			}
		})
	}
}

func TestHostUpdateJoinsAutomaticCheckAndResumesAfterFailure(t *testing.T) {
	s, u, restarts := hostUpdateFixture(t)
	checked := make(chan struct{}, 2)
	auto := *u
	auto.Source = updateSource(func(ctx context.Context) (*update.Release, error) {
		checked <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	s.automatic = &auto
	s.start()
	awaitCheck := func() {
		t.Helper()
		select {
		case <-checked:
		case <-time.After(5 * time.Second):
			t.Fatal("automatic check did not start")
		}
	}
	awaitCheck()
	u.Source = updateSource(func(context.Context) (*update.Release, error) { return nil, errors.New("offline") })
	_, err := s.apply(&rpc.Call{Ctx: s.ctx}, &wire.HostUpdateParams{Force: wire.Ptr(true)})
	if err == nil || !strings.Contains(err.Error(), "offline") || restarts.Load() != 0 {
		t.Fatalf("failed check: %v, restarts %d", err, restarts.Load())
	}
	awaitCheck()
}

func TestHostUpdateRejectsConcurrentCalls(t *testing.T) {
	s, u, _ := hostUpdateFixture(t)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	u.Source = updateSource(func(ctx context.Context) (*update.Release, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, errors.New("offline")
	})
	go func() {
		defer close(done)
		_, _ = s.apply(&rpc.Call{Ctx: s.ctx}, &wire.HostUpdateParams{})
	}()
	<-started
	_, err := s.apply(&rpc.Call{Ctx: s.ctx}, &wire.HostUpdateParams{})
	close(release)
	<-done
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeConflict {
		t.Fatalf("concurrent update = %v", err)
	}
}
