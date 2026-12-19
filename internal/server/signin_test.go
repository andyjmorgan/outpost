package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// standInKeycloak is the admin API EndHostSession uses: one realm, the host client and the
// offline sessions of each user.
type standInKeycloak struct {
	t   *testing.T
	srv *httptest.Server

	mu sync.Mutex
	// sessions are each user's offline sessions, with the client ids in each.
	sessions map[string]map[string][]string
	deleted  []string
	// failDeletes makes that many deletions fail with 500 first.
	failDeletes int
	lookups     int
}

const hostClientUUID = "0b6c1c33-host"

func newStandInKeycloak(t *testing.T) *standInKeycloak {
	k := &standInKeycloak{t: t, sessions: map[string]map[string][]string{}}
	k.srv = httptest.NewServer(http.HandlerFunc(k.serve))
	t.Cleanup(k.srv.Close)
	return k
}

func (k *standInKeycloak) add(user, sid string, clients ...string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.sessions[user] == nil {
		k.sessions[user] = map[string][]string{}
	}
	k.sessions[user][sid] = append([]string{hostClientUUID}, clients...)
}

func (k *standInKeycloak) deletions() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.deleted...)
}

func (k *standInKeycloak) serve(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case r.URL.Path == "/realms/outpost/protocol/openid-connect/token":
		if r.FormValue("client_id") != "outpost-server-admin" || r.FormValue("client_secret") != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"access_token": "admin-token"})
		return
	case r.Header.Get("Authorization") != "Bearer admin-token":
		w.WriteHeader(http.StatusUnauthorized)
		return
	case r.Method == http.MethodGet && r.URL.Path == "/admin/realms/outpost/clients":
		k.lookups++
		if r.URL.Query().Get("clientId") != "outpost-host" {
			json.NewEncoder(w).Encode([]any{})
			return
		}
		json.NewEncoder(w).Encode([]map[string]string{{"id": hostClientUUID, "clientId": "outpost-host"}})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/admin/realms/outpost/users/"):
		user, client, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/admin/realms/outpost/users/"), "/offline-sessions/")
		if !ok || client != hostClientUUID {
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "Client not found"})
			return
		}
		if user == "deleted" {
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "User not found"})
			return
		}
		out := []map[string]any{}
		for sid, clients := range k.sessions[user] {
			m := map[string]string{}
			for _, c := range clients {
				m[c] = "name-of-" + c
			}
			out = append(out, map[string]any{"id": sid, "clients": m})
		}
		json.NewEncoder(w).Encode(out)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/admin/realms/outpost/sessions/"):
		if r.URL.Query().Get("isOffline") != "true" {
			k.t.Errorf("a session deleted without isOffline=true: %s", r.URL)
		}
		if k.failDeletes > 0 {
			k.failDeletes--
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		sid := strings.TrimPrefix(r.URL.Path, "/admin/realms/outpost/sessions/")
		for _, s := range k.sessions {
			if _, ok := s[sid]; ok {
				delete(s, sid)
				k.deleted = append(k.deleted, sid)
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{"error": "Sesssion not found"})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (k *standInKeycloak) admin(t *testing.T) *KeycloakAdmin {
	a, err := NewKeycloakAdmin(k.srv.URL+"/realms/outpost", "", "outpost-server-admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	a.HostClientID = "outpost-host"
	return a
}

// signinRig is a relay with the switch on (unless off), a memory store and, unless nil, a
// stand-in Keycloak.
type signinRig struct {
	*dirRig
	kc *standInKeycloak
}

func newSigninRig(t *testing.T, on bool, withKeycloak bool) *signinRig {
	r := newDirRig(t, nil)
	if on {
		r.s.Features = Features{FeatureRemoveEndsSignIn: true}
	}
	rig := &signinRig{dirRig: r}
	if withKeycloak {
		rig.kc = newStandInKeycloak(t)
		r.s.Keycloak = rig.kc.admin(t)
	}
	return rig
}

func (r *signinRig) enrolAs(token, id string) int {
	code, _ := r.h.do("POST", "/api/v1/devices/enrol", token, `{"deviceId":"`+id+`","name":"`+id+`"}`)
	return code
}

func (r *signinRig) remove(owner, id string) {
	r.t.Helper()
	if code, _ := r.h.do("DELETE", "/api/v1/devices/"+id, "web:"+owner, ""); code != http.StatusNoContent {
		r.t.Fatalf("remove %s: %d", id, code)
	}
}

func (f *fakeHost) closeReason(t *testing.T) (websocket.StatusCode, string) {
	t.Helper()
	select {
	case err := <-f.closed:
		var ce websocket.CloseError
		if errors.As(err, &ce) {
			return ce.Code, ce.Reason
		}
		return -1, err.Error()
	case <-time.After(5 * time.Second):
		t.Fatal("the socket stayed open")
	}
	return -1, ""
}

// The reasons and header the relay sends are the ones the agent reads.
func TestTheRemovalMarkersMatchTheAgents(t *testing.T) {
	if removedEnded != conn.ReasonRemovedEnded || removedKept != conn.ReasonRemovedKept || RemovedHeader != conn.RemovedHeader {
		t.Fatal("the relay and the agent disagree on how a removal is marked")
	}
}

func TestWithTheSwitchOffRemovalIsAsBefore(t *testing.T) {
	r := newSigninRig(t, false, true)
	r.kc.add("alice", "s1")
	if code := r.enrolAs("host:alice#s1", "box1"); code != 200 {
		t.Fatalf("enrol: %d", code)
	}
	f := startHostWith(t, r.h.srv.URL, "host:alice#s1", "alice", "box1", newKey(t), answerGood)
	f.snapshot(t)
	if d := r.device("box1"); d.SessionID != "" {
		t.Fatalf("a session was recorded with the switch off: %q", d.SessionID)
	}
	r.remove("alice", "box1")
	if code, reason := f.closeReason(t); code != closeRevoked || reason != removedPlain {
		t.Fatalf("closed with %d %q", code, reason)
	}
	if fenced, _ := r.store.Fenced(context.Background(), "alice", "s1"); fenced {
		t.Fatal("a session was listed with the switch off")
	}
	if code := r.enrolAs("host:alice#s1", "box9"); code != 200 {
		t.Fatalf("enrolling with the same sign-in: %d", code)
	}
	if d := r.kc.deletions(); len(d) != 0 {
		t.Fatalf("Keycloak sessions deleted with the switch off: %v", d)
	}
}

func TestRemovalListsAndEndsTheMachinesSignIn(t *testing.T) {
	r := newSigninRig(t, true, true)
	r.kc.add("alice", "s1")
	r.kc.add("alice", "s2")
	if code := r.enrolAs("host:alice#s1", "box1"); code != 200 {
		t.Fatalf("enrol: %d", code)
	}
	if d := r.device("box1"); d.SessionID != "s1" {
		t.Fatalf("enrolment recorded %q", d.SessionID)
	}
	f := startHostWith(t, r.h.srv.URL, "host:alice#s1", "alice", "box1", newKey(t), answerGood)
	f.snapshot(t)
	r.remove("alice", "box1")
	if code, reason := f.closeReason(t); code != closeRevoked || reason != removedEnded {
		t.Fatalf("closed with %d %q", code, reason)
	}
	eventually(t, "the session is ended in Keycloak", func() bool { return len(r.kc.deletions()) == 1 })
	if d := r.kc.deletions(); d[0] != "s1" {
		t.Fatalf("deleted %v", d)
	}
	if fenced, _ := r.store.Fenced(context.Background(), "alice", "s1"); !fenced {
		t.Fatal("the session is not listed")
	}
	eventually(t, "the end is recorded", func() bool {
		p, _ := r.store.PendingSessions(context.Background(), 10)
		return len(p) == 0
	})
	if r.s.stats.signinEnded[signinEnded].Load() != 1 {
		t.Fatal("not counted as ended")
	}

	// A kept copy of the machine's token adds no machine, and is told why.
	code, body := r.h.do("POST", "/api/v1/devices/enrol", "host:alice#s1", `{"deviceId":"box9","name":"box9"}`)
	if code != http.StatusForbidden || !strings.Contains(body, "removed from your Outpost account") {
		t.Fatalf("enrolling with the removed machine's sign-in: %d %s", code, body)
	}
	if code := r.enrolAs("host:alice#s1", "box1"); code != http.StatusForbidden {
		t.Fatalf("enrolling the removed machine again with its old sign-in: %d", code)
	}
	if r.s.stats.signinRefused[refusedEnrol].Load() != 2 {
		t.Fatal("refusals not counted")
	}
	// A new sign-in enrols as ever.
	if code := r.enrolAs("host:alice#s2", "box1"); code != 200 {
		t.Fatalf("enrolling with a new sign-in: %d", code)
	}
	// Another account's session of the same id is its own.
	if code := r.enrolAs("host:bob#s1", "bob1"); code != 200 {
		t.Fatalf("another account: %d", code)
	}
}

func TestARemovedMachineIsToldOnConnect(t *testing.T) {
	r := newSigninRig(t, true, false)
	r.enrolAs("host:alice#s1", "box1")
	r.remove("alice", "box1")
	_, resp, err := dialHost(t, r.h.srv.URL, "host:alice#s1", "box1")
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden || resp.Header.Get(RemovedHeader) != "ended" {
		t.Fatalf("connect after removal: %v %+v", err, resp)
	}
	// One whose sign-in the relay knows nothing of is told only that it is not enrolled.
	_, resp, err = dialHost(t, r.h.srv.URL, "host:alice#other", "box1")
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden || resp.Header.Get(RemovedHeader) != "" {
		t.Fatalf("connect with an unlisted sign-in: %v %+v", err, resp)
	}
	// Without Keycloak only the listing happens.
	if r.s.stats.signinEnded[signinUnconfigured].Load() != 1 {
		t.Fatal("the missing admin account was not counted")
	}
	if code := r.enrolAs("host:alice#s1", "box9"); code != http.StatusForbidden {
		t.Fatalf("enrol with a listed sign-in and no Keycloak: %d", code)
	}
}

func TestASharedSignInIsListedButNotEnded(t *testing.T) {
	r := newSigninRig(t, true, true)
	r.kc.add("alice", "s1")
	r.enrolAs("host:alice#s1", "box1")
	r.enrolAs("host:alice#s1", "box2")
	k1, k2 := newKey(t), newKey(t)
	f1 := startHostWith(t, r.h.srv.URL, "host:alice#s1", "alice", "box1", k1, answerGood)
	f1.snapshot(t)
	f2 := startHostWith(t, r.h.srv.URL, "host:alice#s1", "alice", "box2", k2, answerGood)
	f2.snapshot(t)
	r.remove("alice", "box1")
	if code, reason := f1.closeReason(t); code != closeRevoked || reason != removedKept {
		t.Fatalf("closed with %d %q", code, reason)
	}
	eventually(t, "counted as shared", func() bool { return r.s.stats.signinEnded[signinShared].Load() == 1 })
	if d := r.kc.deletions(); len(d) != 0 {
		t.Fatalf("a shared session was deleted: %v", d)
	}
	// The kept sibling stays, reconnects with its own key and enrols again.
	if r.conn("box2") == nil {
		t.Fatal("the sibling was dropped")
	}
	f2.ws.Close(websocket.StatusNormalClosure, "")
	again := startHostWith(t, r.h.srv.URL, "host:alice#s1", "alice", "box2", k2, answerGood)
	again.snapshot(t)
	if code := r.enrolAs("host:alice#s1", "box2"); code != 200 {
		t.Fatalf("the sibling enrolling again: %d", code)
	}
	// Nothing from the session adds a machine.
	if code := r.enrolAs("host:alice#s1", "box3"); code != http.StatusForbidden {
		t.Fatalf("a new machine from a shared listed session: %d", code)
	}
	// The last machine on it goes: now it is ended.
	r.remove("alice", "box2")
	if code, reason := again.closeReason(t); code != closeRevoked || reason != removedEnded {
		t.Fatalf("the last machine closed with %d %q", code, reason)
	}
	eventually(t, "the session is ended", func() bool { return len(r.kc.deletions()) == 1 })
}

func TestAListedSignInCannotTakeASiblingsKey(t *testing.T) {
	r := newSigninRig(t, true, false)
	r.enrolAs("host:alice#s1", "box1")
	r.enrolAs("host:alice#s2", "box2")
	k2 := newKey(t)
	f2 := startHostWith(t, r.h.srv.URL, "host:alice#s2", "alice", "box2", k2, answerGood)
	f2.snapshot(t)
	f2.ws.Close(websocket.StatusNormalClosure, "")
	r.eventually("alice", func(l map[string]listedHost) bool { return !l["box2"].Online })
	r.remove("alice", "box1")

	// The removed machine's token, with a key of its own, on box2's id while box2 is offline:
	// today that would replace box2's key. For a listed session it is refused.
	thief := startHostWith(t, r.h.srv.URL, "host:alice#s1", "alice", "box2", newKey(t), answerGood)
	if code, _ := thief.closeReason(t); code != closeRevoked {
		t.Fatalf("the thief closed with %d", code)
	}
	if d := r.device("box2"); string(d.NoisePub) != string(k2.Public) || d.SessionID != "s2" {
		t.Fatalf("the thief changed box2: session %q", d.SessionID)
	}
	if r.s.stats.signinRefused[refusedKey].Load() != 1 {
		t.Fatal("not counted")
	}
	// box2 itself still connects.
	back := startHostWith(t, r.h.srv.URL, "host:alice#s2", "alice", "box2", k2, answerGood)
	back.snapshot(t)
	// Neither a thief waiting on the live machine's id, nor enrolling its id again, moves the
	// machine's record onto another session.
	waiting := startHostWith(t, r.h.srv.URL, "host:alice#s3", "alice", "box2", newKey(t), answerGood)
	if code, _ := waiting.closeReason(t); code != websocket.StatusTryAgainLater {
		t.Fatalf("a waiting thief closed with %d", code)
	}
	if code := r.enrolAs("host:alice#s3", "box2"); code != 200 {
		t.Fatalf("enrolling box2 again: %d", code)
	}
	if d := r.device("box2"); d.SessionID != "s2" {
		t.Fatalf("box2 moved to session %q", d.SessionID)
	}
}

func TestTheSweepEndsWhatRemovalCouldNot(t *testing.T) {
	r := newSigninRig(t, true, true)
	r.kc.add("alice", "s1", "bifrost-uuid")
	r.kc.add("alice", "s2")
	r.kc.failDeletes = 1
	r.enrolAs("host:alice#s1", "box1")
	r.enrolAs("host:alice#s2", "box2")
	r.remove("alice", "box1")
	r.remove("alice", "box2")
	ctx := context.Background()
	eventually(t, "both attempts", func() bool {
		return r.s.stats.signinEnded[signinShared].Load() == 1 && r.s.stats.signinEnded[signinFailed].Load() == 1
	})
	if p, _ := r.store.PendingSessions(ctx, 10); len(p) != 2 {
		t.Fatalf("pending: %+v", p)
	}
	// Another client is in s1: never ended while it is. s2's delete failed: tried again.
	r.s.sweepSessions(ctx)
	if d := r.kc.deletions(); len(d) != 1 || d[0] != "s2" {
		t.Fatalf("deleted %v", d)
	}
	// The other client signs out; the next sweep ends s1.
	r.kc.mu.Lock()
	r.kc.sessions["alice"]["s1"] = []string{hostClientUUID}
	r.kc.mu.Unlock()
	r.s.sweepSessions(ctx)
	if d := r.kc.deletions(); len(d) != 2 {
		t.Fatalf("deleted %v", d)
	}
	// A session Keycloak no longer has (it idled out) counts as ended.
	r.enrolAs("host:alice#gone", "box3")
	r.remove("alice", "box3")
	eventually(t, "a missing session counted as ended", func() bool {
		p, _ := r.store.PendingSessions(ctx, 10)
		return len(p) == 0
	})
	// Listings stay until fenceKeep has passed since their end, then go.
	if n, _ := r.store.DropEndedSessions(ctx, time.Now().Add(-fenceKeep)); n != 0 {
		t.Fatalf("dropped %d too soon", n)
	}
	if n, _ := r.store.DropEndedSessions(ctx, time.Now().Add(time.Second)); n != 3 {
		t.Fatalf("dropped %d", n)
	}
	if code := r.enrolAs("host:alice#s1", "box1"); code != 200 {
		t.Fatalf("after the listing went: %d", code)
	}
}

func TestEndHostSession(t *testing.T) {
	kc := newStandInKeycloak(t)
	a := kc.admin(t)
	ctx := context.Background()
	kc.add("alice", "s1")
	kc.add("alice", "s2", "bifrost-uuid")
	if out, err := a.EndHostSession(ctx, "alice", "s1"); err != nil || out != sessionGone {
		t.Fatalf("s1: %v %v", out, err)
	}
	if out, err := a.EndHostSession(ctx, "alice", "s2"); err != nil || out != sessionShared {
		t.Fatalf("s2: %v %v", out, err)
	}
	if out, err := a.EndHostSession(ctx, "alice", "s1"); err != nil || out != sessionGone {
		t.Fatalf("s1 again: %v %v", out, err)
	}
	if out, err := a.EndHostSession(ctx, "deleted", "s9"); err != nil || out != sessionGone {
		t.Fatalf("a deleted user: %v %v", out, err)
	}
	if d := kc.deletions(); len(d) != 1 {
		t.Fatalf("deleted %v", d)
	}
	if kc.lookups != 1 {
		t.Fatalf("the host client was looked up %d times", kc.lookups)
	}
	// A configured id is used as it is; a wrong one is an error, not an ended session.
	b := kc.admin(t)
	b.HostClientUUID = "wrong"
	if _, err := b.EndHostSession(ctx, "alice", "s2"); err == nil {
		t.Fatal("a wrong host client id passed")
	}
	if _, err := a.EndHostSession(ctx, "alice", "../x"); err == nil {
		t.Fatal("a path in the session id passed")
	}
}

// staticTokens is a host's saved sign-in: the same token each time.
type staticTokens string

func (s staticTokens) Token(context.Context) (string, time.Time, error) {
	return string(s), time.Now().Add(time.Hour), nil
}
func (staticTokens) Invalidate() {}

// Issue #106 by name: a machine is enrolled, everything it holds is copied, and it is removed.
// The copy can neither add a machine to the account nor come back as a sibling, and the real
// agent is told to forget its sign-in.
func TestIssue106ACopiedSignInCannotComeBack(t *testing.T) {
	r := newSigninRig(t, true, true)
	r.kc.add("alice", "s1")
	r.kc.add("alice", "s2")
	copied := "host:alice#s1"
	if code := r.enrolAs(copied, "laptop"); code != 200 {
		t.Fatalf("enrol: %d", code)
	}
	r.enrolAs("host:alice#s2", "desktop")
	desktopKey := newKey(t)
	desktop := startHostWith(t, r.h.srv.URL, "host:alice#s2", "alice", "desktop", desktopKey, answerGood)
	desktop.snapshot(t)
	desktop.ws.Close(websocket.StatusNormalClosure, "")
	r.eventually("alice", func(l map[string]listedHost) bool { return !l["desktop"].Online })

	// The real agent's connection, as outpost-host runs it.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	agent := conn.New(conn.Config{
		URL: "ws" + strings.TrimPrefix(r.h.srv.URL, "http") + "/api/v1/hosts/connect", DeviceID: "laptop", Tokens: staticTokens(copied),
		Backoff: []time.Duration{20 * time.Millisecond}, Router: rpc.NewRouter(),
		Hello: func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: "laptop", Protocol: wire.Protocol} },
	})
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx) }()
	r.eventually("alice", func(l map[string]listedHost) bool { return l["laptop"].Online })

	r.remove("alice", "laptop")
	select {
	case err := <-done:
		if !errors.Is(err, conn.ErrRevoked) || conn.RemovedSignIn(err) != conn.SignInEnded {
			t.Fatalf("the agent stopped with %v (sign-in %v)", err, conn.RemovedSignIn(err))
		}
	case <-ctx.Done():
		t.Fatal("the agent was not stopped")
	}
	eventually(t, "the session is ended in Keycloak", func() bool { return len(r.kc.deletions()) == 1 })

	// The copy tries to come back: under a new id, under its old id, and as the desktop.
	for _, id := range []string{"stranger", "laptop"} {
		if code := r.enrolAs(copied, id); code != http.StatusForbidden {
			t.Fatalf("the copy enrolled %s: %d", id, code)
		}
	}
	if _, resp, err := dialHost(t, r.h.srv.URL, copied, "laptop"); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the copy connected as the laptop: %v", err)
	}
	thief := startHostWith(t, r.h.srv.URL, copied, "alice", "desktop", newKey(t), answerGood)
	if code, _ := thief.closeReason(t); code != closeRevoked {
		t.Fatalf("the copy as the desktop closed with %d", code)
	}
	if d := r.device("desktop"); string(d.NoisePub) != string(desktopKey.Public) {
		t.Fatal("the copy took the desktop's key")
	}
	if l := r.list("alice"); len(l) != 1 {
		t.Fatalf("the account's machines: %+v", l)
	}
}
