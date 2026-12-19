package server

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/flynn/noise"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// sessionAuth is tokenAuth with sessions: "host:alice:S1" is a host token of alice's from the
// identity provider's session S1, issued now, and "host:alice:S1:<unix seconds>" one issued then.
type sessionAuth struct{ tokenAuth }

func (sessionAuth) HostSignIn(_ context.Context, token string) (HostSignIn, error) {
	parts := strings.Split(token, ":")
	if len(parts) < 2 || parts[0] != "host" || parts[1] == "" {
		return HostSignIn{}, errors.New("bad token")
	}
	in := HostSignIn{Owner: parts[1], IssuedAt: time.Now()}
	if len(parts) > 2 {
		in.Session = parts[2]
	}
	if len(parts) > 3 {
		at, err := strconv.ParseInt(parts[3], 10, 64)
		if err != nil {
			return HostSignIn{}, err
		}
		in.IssuedAt = time.Unix(at, 0)
	}
	return in, nil
}

func (a sessionAuth) HostToken(ctx context.Context, token string) (string, error) {
	in, err := a.HostSignIn(ctx, token)
	return in.Owner, err
}

type signInRig struct {
	*dirRig
}

// newSignInRig is a server whose removals end sign-ins, unless off.
func newSignInRig(t *testing.T, off bool) *signInRig {
	store := &MemoryStore{}
	s := &Server{Auth: sessionAuth{}, Devices: store, LocalMCP: true, ProveTimeout: 500 * time.Millisecond,
		Features: Features{FeatureRemoveEndsSignin: !off}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &signInRig{&dirRig{t, s, store, &harness{t, srv}}}
}

func (r *signInRig) enrolAs(token, id string) (int, http.Header) {
	r.t.Helper()
	req, _ := http.NewRequest("POST", r.h.srv.URL+"/api/v1/devices/enrol", strings.NewReader(`{"deviceId":"`+id+`","name":"`+id+`"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode, resp.Header
}

// connect brings a machine online under token with key, and waits for its key to be proved.
func (r *signInRig) connect(token, owner, id string, key noise.DHKey) *fakeHost {
	r.t.Helper()
	f := startHostAs(r.t, r.h.srv.URL, token, owner, id, key, "")
	f.snapshot(r.t)
	return f
}

func (r *signInRig) remove(owner, id string) {
	r.t.Helper()
	if code, body := r.h.do("DELETE", "/api/v1/devices/"+id, "web:"+owner, ""); code != http.StatusNoContent {
		r.t.Fatalf("remove %s: %d %s", id, code, body)
	}
}

// closeReason waits for the socket to close and returns the code and reason it closed with.
func (f *fakeHost) closeReason(t *testing.T) (websocket.StatusCode, string) {
	t.Helper()
	select {
	case err := <-f.closed:
		var ce websocket.CloseError
		if errors.As(err, &ce) {
			return ce.Code, ce.Reason
		}
		return websocket.CloseStatus(err), ""
	case <-time.After(5 * time.Second):
		t.Fatal("the socket stayed open")
	}
	return -1, ""
}

// Issue #106: whoever holds a removed machine's token must not be able to add a machine with it.
func TestRemovedMachinesTokenEnrolsNothing(t *testing.T) {
	r := newSignInRig(t, false)
	if code, _ := r.enrolAs("host:alice:S1", "laptop"); code != 200 {
		t.Fatalf("enrol: %d", code)
	}
	host := r.connect("host:alice:S1", "alice", "laptop", newKey(t))
	r.remove("alice", "laptop")

	// The agent is told its sign-in ended, so it deletes the copy it saved.
	if code, reason := host.closeReason(t); code != closeRevoked || reason != sc.CloseSignInEnded {
		t.Fatalf("the removed machine's socket closed with %d %q", code, reason)
	}
	// Everything the machine held is still in someone's hands. None of it adds a machine.
	for _, id := range []string{"laptop", "another"} {
		code, hdr := r.enrolAs("host:alice:S1", id)
		if code != http.StatusForbidden || hdr.Get(sc.SignInHeader) != sc.SignInHeaderEnded {
			t.Fatalf("enrolling %s again with the removed machine's token: %d %q", id, code, hdr.Get(sc.SignInHeader))
		}
	}
	if _, resp, err := dialHost(t, r.h.srv.URL, "host:alice:S1", "laptop"); err == nil || resp == nil ||
		resp.StatusCode != http.StatusForbidden || resp.Header.Get(sc.SignInHeader) != sc.SignInHeaderEnded {
		t.Fatalf("connecting again with the removed machine's token: %v %v", err, resp)
	}
	if devices, _ := r.store.List(context.Background(), "alice"); len(devices) != 0 {
		t.Fatalf("the account has machines again: %+v", devices)
	}
	// A new sign-in is another session, and enrols as ever.
	if code, _ := r.enrolAs("host:alice:S2", "laptop"); code != 200 {
		t.Fatalf("enrolling with a new sign-in: %d", code)
	}
	// Somebody else's session of the same name is not alice's.
	if code, _ := r.enrolAs("host:bob:S1", "bobs"); code != 200 {
		t.Fatalf("another account's session of the same id: %d", code)
	}
}

func TestRemovalLeavesTheSignInWhenTheSwitchIsOff(t *testing.T) {
	r := newSignInRig(t, true)
	r.enrolAs("host:alice:S1", "laptop")
	host := r.connect("host:alice:S1", "alice", "laptop", newKey(t))
	// The session is recorded all the same, for the day the switch goes on.
	if d, _ := r.store.Get(context.Background(), "laptop"); d == nil || d.SessionID != "S1" {
		t.Fatalf("the machine's session was not recorded: %+v", d)
	}
	r.remove("alice", "laptop")
	if code, reason := host.closeReason(t); code != closeRevoked || reason == sc.CloseSignInEnded {
		t.Fatalf("closed with %d %q", code, reason)
	}
	if e, _ := r.store.EndedSession(context.Background(), "alice", "S1"); e != nil {
		t.Fatalf("the session was listed with the switch off: %+v", e)
	}
	if code, hdr := r.enrolAs("host:alice:S1", "laptop"); code != 200 || hdr.Get(sc.SignInHeader) != "" {
		t.Fatalf("enrolling again as before the switch: %d", code)
	}
}

// Two machines approved in one browser sitting share a session. Removing one must not cut off
// the other, and must still stop the session from adding a machine or taking the other's id.
func TestSharedSessionKeepsTheOtherMachine(t *testing.T) {
	r := newSignInRig(t, false)
	var calls atomic.Int32
	r.s.Keycloak = signInKeycloak(t, &calls, func(string) (map[string]string, int) { return nil, 500 })
	r.enrolAs("host:alice:S1", "removed")
	r.enrolAs("host:alice:S1", "kept")
	keptKey := newKey(t)
	gone := r.connect("host:alice:S1", "alice", "removed", newKey(t))
	kept := r.connect("host:alice:S1", "alice", "kept", keptKey)
	r.remove("alice", "removed")
	if code, _ := gone.closeReason(t); code != closeRevoked {
		t.Fatalf("the removed machine closed with %d", code)
	}
	// The kept machine is told of the removal and stays.
	if snap := kept.snapshot(t); len(snap.Siblings) != 0 {
		t.Fatalf("the kept machine's directory after the removal: %+v", snap)
	}
	// It reconnects with its own key, under the session that is now listed.
	kept.ws.CloseNow()
	again := r.connect("host:alice:S1", "alice", "kept", keptKey)
	if d, _ := r.store.Get(context.Background(), "kept"); d == nil || !d.Live || d.Level != LevelView {
		t.Fatalf("the kept machine after reconnecting: %+v", d)
	}
	// The session adds no machine.
	if code, _ := r.enrolAs("host:alice:S1", "another"); code != http.StatusForbidden {
		t.Fatalf("enrolling from the shared session: %d", code)
	}
	// Nor does it take the kept machine's id with a key of its own.
	again.ws.CloseNow()
	eventually(t, "the kept machine going offline", func() bool {
		d, _ := r.store.Get(context.Background(), "kept")
		return d != nil && !d.Live
	})
	thief := startHostAs(t, r.h.srv.URL, "host:alice:S1", "alice", "kept", newKey(t), "")
	if code, reason := thief.closeReason(t); code != closeRevoked || reason != sc.CloseSignInEnded {
		t.Fatalf("another key at the kept machine's id closed with %d %q", code, reason)
	}
	if d, _ := r.store.Get(context.Background(), "kept"); d == nil || hex.EncodeToString(d.NoisePub) != hex.EncodeToString(keptKey.Public) || d.KeyChangedAt != nil {
		t.Fatalf("the kept machine's key was changed: %+v", d)
	}
	// And the identity provider is not asked to end a session a machine still uses.
	r.s.endSessions(context.Background())
	if calls.Load() != 0 {
		t.Fatalf("Keycloak was called %d times for a shared session", calls.Load())
	}
	if e, _ := r.store.EndedSession(context.Background(), "alice", "S1"); e == nil || e.EndedAt != nil {
		t.Fatalf("the shared session's listing: %+v", e)
	}
}

func TestEndedSessionCannotConnectAsAnotherMachine(t *testing.T) {
	r := newSignInRig(t, false)
	r.enrolAs("host:alice:S1", "removed")
	r.enrolAs("host:alice:S2", "kept")
	r.connect("host:alice:S1", "alice", "removed", newKey(t))
	kept := r.connect("host:alice:S2", "alice", "kept", newKey(t))
	kept.ws.CloseNow()
	eventually(t, "the kept machine going offline", func() bool {
		d, _ := r.store.Get(context.Background(), "kept")
		return d != nil && !d.Live
	})
	r.remove("alice", "removed")
	if _, resp, err := dialHost(t, r.h.srv.URL, "host:alice:S1", "kept"); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the removed machine's token at another machine's id: %v %v", err, resp)
	}
	if d, _ := r.store.Get(context.Background(), "kept"); d == nil || d.SessionID != "S2" {
		t.Fatalf("the kept machine's record: %+v", d)
	}
}

// A machine's session only changes when a connection proves the machine's key: enrolling an id
// again with another token must not move the session removal will end.
func TestEnrollingAgainDoesNotMoveTheSession(t *testing.T) {
	r := newSignInRig(t, false)
	r.enrolAs("host:alice:S1", "laptop")
	if code, _ := r.enrolAs("host:alice:S2", "laptop"); code != 200 {
		t.Fatalf("enrolling again: %d", code)
	}
	if d, _ := r.store.Get(context.Background(), "laptop"); d == nil || d.SessionID != "S1" {
		t.Fatalf("after enrolling again: %+v", d)
	}
	r.connect("host:alice:S2", "alice", "laptop", newKey(t))
	if d, _ := r.store.Get(context.Background(), "laptop"); d == nil || d.SessionID != "S2" {
		t.Fatalf("after proving its key from the new sign-in: %+v", d)
	}
}

// signInKeycloak is a Keycloak that answers the two calls ending a session makes. sessions
// gives the clients in a user's session (nil and a status for an error), and ended collects the
// sessions deleted.
func signInKeycloak(t *testing.T, calls *atomic.Int32, sessions func(session string) (clients map[string]string, status int), ended ...*[]string) *KeycloakAdmin {
	t.Helper()
	var mu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/realms/outpost/protocol/openid-connect/token", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"access_token":"admin-token"}`))
	})
	mux.HandleFunc("GET /auth/admin/realms/outpost/users/{id}/offline-sessions/{client}", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer admin-token" || r.PathValue("client") != "host-uuid" {
			t.Errorf("wrong session listing: %s", r.URL.Path)
		}
		// One session per listing is enough: the test asks for the one it is ending.
		var out []map[string]any
		for _, id := range []string{"S1", "S2", "S3"} {
			clients, status := sessions(id)
			if status != 0 && status != 200 {
				http.Error(w, "no", status)
				return
			}
			if clients != nil {
				out = append(out, map[string]any{"id": id, "clients": clients})
			}
		}
		json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("DELETE /auth/admin/realms/outpost/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Query().Get("isOffline") != "true" {
			t.Error("the offline session was not the one asked for")
		}
		mu.Lock()
		for _, e := range ended {
			*e = append(*e, r.PathValue("id"))
		}
		mu.Unlock()
		w.WriteHeader(204)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	k, err := NewKeycloakAdmin(srv.URL+"/auth/realms/outpost", "", "eraser", "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	k.HostClientID, k.HostClientUUID = "outpost-host", "host-uuid"
	return k
}

func TestRemovalEndsTheSessionAtTheIdentityProvider(t *testing.T) {
	r := newSignInRig(t, false)
	var calls atomic.Int32
	var ended []string
	r.s.Keycloak = signInKeycloak(t, &calls, func(id string) (map[string]string, int) {
		if id == "S1" {
			return map[string]string{"host-uuid": "outpost-host"}, 200
		}
		return nil, 200
	}, &ended)
	r.enrolAs("host:alice:S1", "laptop")
	r.connect("host:alice:S1", "alice", "laptop", newKey(t))
	before := time.Now()
	r.remove("alice", "laptop")
	eventually(t, "the session being ended", func() bool {
		e, _ := r.store.EndedSession(context.Background(), "alice", "S1")
		return e != nil && e.EndedAt != nil
	})
	if len(ended) != 1 || ended[0] != "S1" {
		t.Fatalf("sessions ended at Keycloak: %v", ended)
	}
	// A token issued before the session ended is the removed machine's, and stays refused.
	old := "host:alice:S1:" + strconv.FormatInt(before.Add(-time.Minute).Unix(), 10)
	if code, _ := r.enrolAs(old, "laptop"); code != http.StatusForbidden {
		t.Fatalf("a token from before the session ended: %d", code)
	}
	// One issued well after is a new sign-in that Keycloak put in a session of the same id,
	// because it was approved in the same browser sitting. It enrols.
	fresh := "host:alice:S1:" + strconv.FormatInt(time.Now().Add(2*endedSkew).Unix(), 10)
	if code, _ := r.enrolAs(fresh, "laptop"); code != 200 {
		t.Fatalf("a new sign-in in a session of the same id: %d", code)
	}
	// Removing that machine lists the session afresh.
	r.remove("alice", "laptop")
	if e, _ := r.store.EndedSession(context.Background(), "alice", "S1"); e == nil || e.EndedAt != nil {
		t.Fatalf("the session after the second removal: %+v", e)
	}
}

// A machine that has not connected since the relay began recording sessions may be on the one
// being ended. The identity provider is left alone until the relay knows better: ending the
// session would sign a kept machine out.
func TestSessionIsLeftWhileAKeptMachinesSessionIsUnknown(t *testing.T) {
	r := newSignInRig(t, false)
	var calls atomic.Int32
	var ended []string
	r.s.Keycloak = signInKeycloak(t, &calls, func(id string) (map[string]string, int) {
		if id == "S1" {
			return map[string]string{"host-uuid": "outpost-host"}, 200
		}
		return nil, 200
	}, &ended)
	// Enrolled before sessions were recorded: its token then named none.
	r.enrolAs("host:alice", "old")
	r.enrolAs("host:alice:S1", "laptop")
	r.connect("host:alice:S1", "alice", "laptop", newKey(t))
	r.remove("alice", "laptop")
	eventually(t, "the session being left", func() bool { return r.s.stats.signIns[signInShared].Load() == 1 })
	if calls.Load() != 0 {
		t.Fatalf("Keycloak was called %d times while a kept machine's session was unknown", calls.Load())
	}
	// The relay still refuses the removed machine's token.
	if code, _ := r.enrolAs("host:alice:S1", "laptop"); code != http.StatusForbidden {
		t.Fatalf("enrolling on the removed machine's sign-in: %d", code)
	}
	// The kept machine connects and turns out to be on another session.
	r.connect("host:alice:S2", "alice", "old", newKey(t))
	r.s.endSessions(context.Background())
	if e, _ := r.store.EndedSession(context.Background(), "alice", "S1"); e == nil || e.EndedAt == nil {
		t.Fatalf("the session once every kept machine's is known: %+v", e)
	}
	if len(ended) != 1 || ended[0] != "S1" {
		t.Fatalf("sessions ended at Keycloak: %v", ended)
	}
}

func TestSessionWithAnotherClientIsLeftAndAFailureIsRetried(t *testing.T) {
	r := newSignInRig(t, false)
	var calls atomic.Int32
	var ended []string
	var mu sync.Mutex
	state := "other-client"
	r.s.Keycloak = signInKeycloak(t, &calls, func(id string) (map[string]string, int) {
		mu.Lock()
		defer mu.Unlock()
		if id != "S1" {
			return nil, 200
		}
		switch state {
		case "other-client":
			return map[string]string{"host-uuid": "outpost-host", "other-uuid": "some-connector"}, 200
		case "down":
			return nil, 503
		case "gone":
			return nil, 200
		}
		return map[string]string{"host-uuid": "outpost-host"}, 200
	}, &ended)
	set := func(to string) {
		mu.Lock()
		state = to
		mu.Unlock()
	}
	ctx := context.Background()
	r.enrolAs("host:alice:S1", "laptop")
	r.connect("host:alice:S1", "alice", "laptop", newKey(t))
	r.remove("alice", "laptop")
	eventually(t, "Keycloak being asked", func() bool { return calls.Load() >= 1 })
	// Another client is in the session: it is left, and the relay keeps refusing it.
	time.Sleep(50 * time.Millisecond)
	if e, _ := r.store.EndedSession(ctx, "alice", "S1"); e == nil || e.EndedAt != nil || len(ended) != 0 {
		t.Fatalf("a session with another client in it: %+v, ended %v", e, ended)
	}
	if code, _ := r.enrolAs("host:alice:S1", "laptop"); code != http.StatusForbidden {
		t.Fatalf("enrolling from it: %d", code)
	}
	// Keycloak failing leaves it for the next sweep.
	set("down")
	r.s.endSessions(ctx)
	if e, _ := r.store.EndedSession(ctx, "alice", "S1"); e == nil || e.EndedAt != nil {
		t.Fatalf("after a failed call: %+v", e)
	}
	// Each try puts the next one off, so a sweep straight after asks nothing.
	n := calls.Load()
	r.s.endSessions(ctx)
	if calls.Load() != n {
		t.Fatal("the session was tried again at once")
	}
	// Due again, and by now the other client has gone: the session is ended.
	set("alone")
	r.store.mu.Lock()
	e := r.store.ended[endedKey{"alice", "S1"}]
	e.nextTry = time.Now().Add(-time.Second)
	r.store.ended[endedKey{"alice", "S1"}] = e
	r.store.mu.Unlock()
	r.s.endSessions(ctx)
	if e, _ := r.store.EndedSession(ctx, "alice", "S1"); e == nil || e.EndedAt == nil || len(ended) != 1 {
		t.Fatalf("after the other client left: %+v, ended %v", e, ended)
	}
}

func TestSessionAlreadyGoneCountsAsEnded(t *testing.T) {
	r := newSignInRig(t, false)
	var calls atomic.Int32
	var ended []string
	r.s.Keycloak = signInKeycloak(t, &calls, func(string) (map[string]string, int) { return nil, 200 }, &ended)
	r.enrolAs("host:alice:S1", "laptop")
	r.remove("alice", "laptop")
	eventually(t, "the listing being marked ended", func() bool {
		e, _ := r.store.EndedSession(context.Background(), "alice", "S1")
		return e != nil && e.EndedAt != nil
	})
	if len(ended) != 0 {
		t.Fatalf("a session Keycloak no longer had was deleted: %v", ended)
	}
}

func TestEndedListingsAreForgottenAndGoWithTheAccount(t *testing.T) {
	store := &MemoryStore{}
	ctx := context.Background()
	for _, owner := range []string{"alice", "bob"} {
		if err := store.Enrol(ctx, Device{ID: owner + "-box", Owner: owner, SessionID: "S1"}); err != nil {
			t.Fatal(err)
		}
		if found, session, err := store.RemoveEnding(ctx, owner, owner+"-box"); err != nil || !found || session != "S1" {
			t.Fatalf("RemoveEnding: %v %q %v", found, session, err)
		}
	}
	if err := store.MarkSessionEnded(ctx, "alice", "S1", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.ForgetEndedSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if e, _ := store.EndedSession(ctx, "alice", "S1"); e != nil {
		t.Fatalf("a listing past its time: %+v", e)
	}
	if e, _ := store.EndedSession(ctx, "bob", "S1"); e == nil {
		t.Fatal("a listing Keycloak has not ended was forgotten")
	}
	if err := store.DeleteAccount(ctx, "bob", time.Now().Add(time.Hour), func(*GitHubAccount) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if e, _ := store.EndedSession(ctx, "bob", "S1"); e != nil {
		t.Fatalf("a deleted account's listing: %+v", e)
	}
}

// host.auth renews the machine's own sign-in. A token from another session is not that.
func TestHostAuthFromAnotherSessionIsRefused(t *testing.T) {
	r := newSignInRig(t, false)
	r.enrolAs("host:alice:S1", "laptop")
	host := r.connect("host:alice:S1", "alice", "laptop", newKey(t))
	same, _, _ := wire.NewRequest(wire.MethodHostAuth, wire.HostAuthParams{Token: "host:alice:S1"})
	host.send(same)
	other, _, _ := wire.NewRequest(wire.MethodHostAuth, wire.HostAuthParams{Token: "host:alice:S2"})
	host.send(other)
	if code := host.closeCode(t); code != closeUnauthorized {
		t.Fatalf("closed with %d", code)
	}
}

func TestPostgresListsEndsAndForgetsSessions(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	if _, err := p.pool.Exec(ctx, `TRUNCATE ended_sessions`); err != nil {
		t.Fatal(err)
	}
	// Its own account: this test deletes it, and a deleted account stays refused for a while.
	owner := "signin-" + randomHex(4)
	for _, id := range []string{"removed", "kept", "alone"} {
		session := "S1"
		if id == "alone" {
			session = "S2"
		}
		if err := p.Enrol(ctx, Device{ID: id, Owner: owner, Name: id, SessionID: session}); err != nil {
			t.Fatal(err)
		}
	}
	// Enrolling again does not move a machine's session; a proven connection's note does.
	if err := p.Enrol(ctx, Device{ID: "alone", Owner: owner, Name: "alone", SessionID: "S9"}); err != nil {
		t.Fatal(err)
	}
	if d, _ := p.Get(ctx, "alone"); d == nil || d.SessionID != "S2" {
		t.Fatalf("after enrolling again: %+v", d)
	}
	if err := p.NoteSession(ctx, owner, "alone", "S3"); err != nil {
		t.Fatal(err)
	}
	if err := p.NoteSession(ctx, "mallory", "alone", "S4"); err != nil {
		t.Fatal(err)
	}
	if d, _ := p.Get(ctx, "alone"); d == nil || d.SessionID != "S3" {
		t.Fatalf("after noting its session: %+v", d)
	}
	if found, _, err := p.RemoveEnding(ctx, "mallory", "removed"); err != nil || found {
		t.Fatalf("another account removing it: %v %v", found, err)
	}
	if found, session, err := p.RemoveEnding(ctx, owner, "removed"); err != nil || !found || session != "S1" {
		t.Fatalf("RemoveEnding: %v %q %v", found, session, err)
	}
	if d, _ := p.Get(ctx, "removed"); d != nil {
		t.Fatalf("the removed machine is still there: %+v", d)
	}
	if e, err := p.EndedSession(ctx, owner, "S1"); err != nil || e == nil || e.EndedAt != nil || e.RemovedAt.IsZero() {
		t.Fatalf("the listing: %+v %v", e, err)
	}
	if e, _ := p.EndedSession(ctx, "bob", "S1"); e != nil {
		t.Fatalf("another account's session of the same id is listed: %+v", e)
	}
	if n, err := p.SessionMachines(ctx, owner, "S1"); err != nil || n != 1 {
		t.Fatalf("machines still on the session: %d %v", n, err)
	}
	// One process is given a due session; another asking at once is not.
	if due, err := p.DueSessionEnds(ctx, 10, time.Minute); err != nil || len(due) != 1 || due[0].Session != "S1" || due[0].Owner != owner {
		t.Fatalf("due: %+v %v", due, err)
	}
	if due, err := p.DueSessionEnds(ctx, 10, time.Minute); err != nil || len(due) != 0 {
		t.Fatalf("due again at once: %+v %v", due, err)
	}
	if err := p.MarkSessionEnded(ctx, owner, "S1", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if e, _ := p.EndedSession(ctx, owner, "S1"); e == nil || e.EndedAt == nil {
		t.Fatalf("after it ended: %+v", e)
	}
	if err := p.ForgetEndedSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if e, _ := p.EndedSession(ctx, owner, "S1"); e == nil {
		t.Fatal("forgotten before its time")
	}
	// Removing the other machine on it lists the session afresh, as not ended.
	if found, _, err := p.RemoveEnding(ctx, owner, "kept"); err != nil || !found {
		t.Fatalf("removing the second: %v %v", found, err)
	}
	if e, _ := p.EndedSession(ctx, owner, "S1"); e == nil || e.EndedAt != nil {
		t.Fatalf("listed afresh: %+v", e)
	}
	if err := p.MarkSessionEnded(ctx, owner, "S1", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := p.ForgetEndedSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if e, _ := p.EndedSession(ctx, owner, "S1"); e != nil {
		t.Fatalf("a listing past its time: %+v", e)
	}
	// A deleted account's listings go with it.
	if _, _, err := p.RemoveEnding(ctx, owner, "alone"); err != nil {
		t.Fatal(err)
	}
	if err := p.DeleteAccount(ctx, owner, time.Now().Add(time.Hour), func(*GitHubAccount) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if e, _ := p.EndedSession(ctx, owner, "S3"); e != nil {
		t.Fatalf("a deleted account's listing: %+v", e)
	}
}
