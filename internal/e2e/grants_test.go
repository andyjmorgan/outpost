package e2e

import (
	"encoding/hex"
	"slices"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

func grantParams(key noiseKey, scopes []string, lifetime, idle time.Duration) peer.GrantParams {
	return peer.GrantParams{PublicKey: hex.EncodeToString(key.Public), ID: "sid-1", Name: "Claude (MCP)", Scopes: scopes,
		LifetimeSeconds: int64(lifetime / time.Second), IdleSeconds: int64(idle / time.Second)}
}

// A browser hands a service a time-boxed key. The service can use it within its scopes, cannot
// extend or mint grants, and loses it when the box closes or the browser revokes it.
func TestABrowserGrantsAServiceATimeBoxedKey(t *testing.T) {
	r := start(t)
	browser := r.signIn()
	b, err := r.dial(browser, "KK")
	must(t, err)
	defer b.Close()

	svc, _ := sc.GenerateKeypair()
	// Unknown until granted.
	if _, err := r.dial(svc, "KK"); reason(err) != sc.ReasonUnknownClient {
		t.Fatalf("before the grant: %v", err)
	}
	// Limits are the machine's, not the browser's.
	for name, p := range map[string]peer.GrantParams{
		"admin scope":   grantParams(svc, []string{peer.ScopeAdmin}, time.Hour, time.Hour),
		"files scope":   grantParams(svc, []string{peer.ScopeView, peer.ScopeFiles}, time.Hour, time.Hour),
		"past expiry":   grantParams(svc, []string{peer.ScopeView}, -time.Minute, time.Hour),
		"too long":      grantParams(svc, []string{peer.ScopeView}, 100*24*time.Hour, time.Hour),
		"idle too long": grantParams(svc, []string{peer.ScopeView}, time.Hour, 31*24*time.Hour),
	} {
		if err := b.Call(r.ctx, peer.MethodGrantsAdd, p, nil); err == nil {
			t.Fatalf("%s: granted", name)
		}
	}
	// A browser's key cannot be turned into a grant.
	if err := b.Call(r.ctx, peer.MethodGrantsAdd, grantParams(browser, []string{peer.ScopeView}, time.Hour, time.Hour), nil); err == nil {
		t.Fatal("a browser key was turned into a grant")
	}

	// The longest option is counted on the machine's clock, so skew cannot push it over.
	must(t, b.Call(r.ctx, peer.MethodGrantsAdd, grantParams(svc, []string{peer.ScopeView}, peer.MaxGrantLifetime, time.Hour), nil))
	must(t, b.Call(r.ctx, peer.MethodGrantsAdd, grantParams(svc, []string{peer.ScopeView}, time.Hour, time.Hour), nil))
	s, err := r.dial(svc, "KK")
	must(t, err)
	var info struct{ Scopes []string }
	must(t, s.Call(r.ctx, peer.MethodHostInfo, nil, &info))
	if !slices.Equal(info.Scopes, []string{peer.ScopeView}) {
		t.Fatalf("grant scopes: %v", info.Scopes)
	}
	must(t, s.Call(r.ctx, "sessions.watch", nil, nil))
	// View reaches sessions, not the machine's files or git.
	for _, m := range []string{wire.MethodFilesRead, wire.MethodFilesPull, wire.MethodFilesList, wire.MethodGitDiff, wire.MethodProcessList, "session.subscribe", "session.page"} {
		if err := s.Call(r.ctx, m, map[string]any{"path": "work"}, nil); code(err) != peer.CodeForbidden {
			t.Fatalf("a grant reached %s: %v", m, err)
		}
	}
	if err := s.Call(r.ctx, wire.MethodClaudeSpawn, wire.ClaudeSpawnParams{Cwd: "work"}, nil); code(err) != peer.CodeForbidden {
		t.Fatalf("a view grant could steer: %v", err)
	}
	// A grant cannot manage grants, so it cannot extend itself.
	if err := s.Call(r.ctx, peer.MethodGrantsAdd, grantParams(svc, []string{peer.ScopeView}, 80*24*time.Hour, time.Hour), nil); code(err) != peer.CodeForbidden {
		t.Fatalf("a grant extended itself: %v", err)
	}
	var list struct{ Grants []peer.Record }
	must(t, b.Call(r.ctx, peer.MethodGrantsList, nil, &list))
	if len(list.Grants) != 1 || list.Grants[0].Grant.ID != "sid-1" {
		t.Fatalf("grants.list: %+v", list)
	}

	// Replacing a grant with less ends the channels opened under the old one.
	must(t, b.Call(r.ctx, peer.MethodGrantsAdd, grantParams(svc, []string{peer.ScopeView, peer.ScopeSteer}, time.Hour, time.Hour), nil))
	wide, err := r.dial(svc, "KK")
	must(t, err)
	must(t, b.Call(r.ctx, peer.MethodGrantsAdd, grantParams(svc, []string{peer.ScopeView}, time.Hour, time.Hour), nil))
	select {
	case <-wide.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a channel kept the steer scope after its grant was narrowed")
	}
	s, err = r.dial(svc, "KK")
	must(t, err)
	if err := s.Call(r.ctx, wire.MethodClaudeSpawn, wire.ClaudeSpawnParams{Cwd: "work"}, nil); code(err) != peer.CodeForbidden {
		t.Fatalf("the narrowed grant could steer: %v", err)
	}

	// Revoking ends the open channel and refuses the next.
	must(t, b.Call(r.ctx, peer.MethodGrantsRevoke, map[string]string{"clientId": sc.ClientID(svc.Public)}, nil))
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the revoked grant's channel stayed open")
	}
	if _, err := r.dial(svc, "KK"); reason(err) != sc.ReasonUnknownClient {
		t.Fatalf("after revoking: %v", err)
	}

	// The hard limit: the channel closes when it passes, and the key is forgotten.
	must(t, b.Call(r.ctx, peer.MethodGrantsAdd, grantParams(svc, []string{peer.ScopeView}, 2*time.Second, time.Hour), nil))
	s, err = r.dial(svc, "KK")
	must(t, err)
	select {
	case <-s.Done():
		if reason(s.Err()) != sc.ReasonGrantExpired {
			t.Fatalf("expired channel closed with %v", s.Err())
		}
	case <-time.After(6 * time.Second):
		t.Fatal("the expired grant's channel stayed open")
	}
	if _, err := r.dial(svc, "KK"); reason(err) != sc.ReasonUnknownClient {
		t.Fatalf("after expiry: %v", err)
	}
}

// The idle timer: each connection restarts it, and a key unused for longer is refused.
func TestAnIdleGrantRunsOut(t *testing.T) {
	r := start(t)
	svc, _ := sc.GenerateKeypair()
	g := peer.Grant{ID: "sid-2", ExpiresAt: time.Now().Add(time.Hour), IdleSeconds: 60}
	_, err := r.store.AddGrant(sc.ClientID(svc.Public), svc.Public, "svc", []string{peer.ScopeView}, g)
	must(t, err)
	before := r.store.Lookup(sc.ClientID(svc.Public)).Grant.LastUsed
	time.Sleep(20 * time.Millisecond)
	// A handshake alone does not count as use: a relay could replay one.
	c, err := r.dial(svc, "KK")
	must(t, err)
	time.Sleep(100 * time.Millisecond)
	if !r.store.Lookup(sc.ClientID(svc.Public)).Grant.LastUsed.Equal(before) {
		t.Fatal("the handshake alone restarted the idle timer")
	}
	must(t, c.Call(r.ctx, peer.MethodHostInfo, nil, nil))
	c.Close()
	rec := r.store.Lookup(sc.ClientID(svc.Public))
	if !rec.Grant.LastUsed.After(before) {
		t.Fatal("a sealed record did not restart the idle timer")
	}
	if rec == nil || time.Since(rec.Grant.LastUsed) > 5*time.Second {
		t.Fatalf("use did not restart the idle timer: %+v", rec)
	}
	if rec.Active(time.Now().Add(61*time.Second)) || !rec.Active(time.Now().Add(59*time.Second)) {
		t.Fatal("idle limit is not enforced at 60s")
	}
}
