package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

func testKeycloak(t *testing.T, deleteUser http.HandlerFunc) *KeycloakAdmin {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/realms/outpost/protocol/openid-connect/token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("grant_type") != "client_credentials" || r.FormValue("client_id") != "eraser" || r.FormValue("client_secret") != "test-secret" {
			t.Error("incorrect service account exchange")
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Write([]byte(`{"access_token":"admin-token"}`))
	})
	mux.HandleFunc("DELETE /auth/admin/realms/outpost/users/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer admin-token" {
			t.Error("incorrect admin bearer")
		}
		deleteUser(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	k, err := NewKeycloakAdmin(srv.URL+"/auth/realms/outpost", "", "eraser", "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestDeleteAccountAcrossRelayProcesses(t *testing.T) {
	c := newCluster(t, 2)
	owner := "delete-across-relays-" + randomHex(4)
	c.s[0].Auth = appAuth{}
	var deletes atomic.Int32
	c.s[0].Keycloak = testKeycloak(t, func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != owner {
			t.Errorf("wrong Keycloak subject: %s", r.PathValue("id"))
		}
		if deletes.Add(1) > 1 {
			http.Error(w, `{"error":"User not found"}`, 404)
			return
		}
		w.WriteHeader(204)
	})
	c.enrol(owner, "first", "second")
	c.enrol("neighbor", "other")
	a := c.machine(0, owner, "first", newKey(t))
	b := c.machine(1, owner, "second", newKey(t))
	browser, code := c.browser(1, 0, owner, "second")
	if code != 101 {
		t.Fatalf("opening client: %d", code)
	}
	clientSend(t, browser, sc.KindOpen, `{}`)
	b.frame(t)
	mux := c.mux(0, 1, owner)
	staleTicket := c.h[1].ticket("web:" + owner)
	for _, token := range []string{"", "host:" + owner, "app:" + owner} {
		if code, _ := c.h[0].do("DELETE", "/api/v1/account", token, ""); code != 401 {
			t.Fatalf("unauthorized delete: %d", code)
		}
	}
	if deletes.Load() != 0 {
		t.Fatal("unauthorized Keycloak deletion")
	}
	for range 2 {
		code, body := c.h[0].do("DELETE", "/api/v1/account?owner=neighbor", "web:"+owner, "")
		if code != 204 || body != "" {
			t.Fatalf("delete: %d %q", code, body)
		}
	}
	for _, m := range []*machine{a, b} {
		select {
		case err := <-m.closed:
			if websocket.CloseStatus(err) != closeRevoked {
				t.Fatalf("host close: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("host stayed connected")
		}
	}
	// A client with a channel open to the account's machine at another process: the socket is
	// closed with the account, or the channel is told the machine has gone, whichever is first.
	if why := browser.ended(t); why != sc.ReasonHostGone && why != "socket closed" {
		t.Fatalf("a client with a machine open: %s", why)
	}
	// A socket with no machine open is closed all the same.
	select {
	case <-mux.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("a socket with no machine stayed connected")
	}
	if got := c.h[1].client(staleTicket, "first"); got != "http_401" {
		t.Fatalf("old ticket: %s", got)
	}
	if code, _ := c.h[1].do("POST", "/api/v1/devices/enrol", "host:"+owner, `{"deviceId":"again"}`); code != 401 {
		t.Fatalf("stale host: %d", code)
	}
	if code, _ := c.h[0].do("PUT", "/api/v1/preferences", "web:"+owner, `{"quiet":true}`); code != 401 {
		t.Fatalf("stale browser: %d", code)
	}
	if len(c.hosts(1, "neighbor")) != 1 {
		t.Fatal("another owner's machine was removed")
	}
}

func TestDeleteAccountFailuresAndRetry(t *testing.T) {
	store := &MemoryStore{}
	s := &Server{Auth: tokenAuth{}, Devices: store}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(func() { srv.Close(); s.Close() })
	h := &harness{t, srv}
	ctx := context.Background()
	if err := store.Enrol(ctx, Device{ID: "first", Owner: "alice"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetGitHubAccount(ctx, "alice", &GitHubAccount{Token: "alice-token"}); err != nil {
		t.Fatal(err)
	}
	call := func(want int) string {
		t.Helper()
		code, body := h.do("DELETE", "/api/v1/account", "web:alice", "")
		if code != want {
			t.Fatalf("delete: %d %s, want %d", code, body, want)
		}
		return body
	}
	if body := call(503); !strings.Contains(body, "OUTPOST_KEYCLOAK_ADMIN_CLIENT_SECRET") {
		t.Fatalf("missing setup guidance: %s", body)
	}
	var kcStatus atomic.Int32
	var kcCalls atomic.Int32
	s.Keycloak = testKeycloak(t, func(w http.ResponseWriter, r *http.Request) {
		kcCalls.Add(1)
		w.WriteHeader(int(kcStatus.Load()))
	})
	call(503) // saved GitHub grant, missing app credentials
	var ghStatus, ghCalls atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, _ := r.BasicAuth()
		var body struct {
			Token string `json:"access_token"`
		}
		if r.Method != "DELETE" || r.URL.Path != "/applications/app/grant" || u != "app" || p != "test" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Token != "alice-token" {
			t.Error("wrong GitHub revocation")
		}
		ghCalls.Add(1)
		w.WriteHeader(int(ghStatus.Load()))
	}))
	t.Cleanup(gh.Close)
	s.GitHub = &GitHub{ClientID: "app", ClientSecret: "test", API: gh.URL}
	ghStatus.Store(503)
	call(502)
	if a, _ := store.GitHubAccount(ctx, "alice"); a == nil || a.Token != "alice-token" {
		t.Fatal("lost credentials needed for retry")
	}
	if d, _ := store.Get(ctx, "first"); d == nil || kcCalls.Load() != 0 {
		t.Fatal("erased data before grant revocation")
	}
	ghStatus.Store(204)
	kcStatus.Store(403)
	call(502)
	if a, _ := store.GitHubAccount(ctx, "alice"); a != nil {
		t.Fatal("saved grant after successful revocation")
	}
	kcStatus.Store(404)
	call(502) // a missing route does not confirm that the user is gone
	kcStatus.Store(204)
	call(204)
	if ghCalls.Load() != 2 || kcCalls.Load() != 3 {
		t.Fatalf("unexpected retries GitHub=%d Keycloak=%d", ghCalls.Load(), kcCalls.Load())
	}
}

func TestDeleteAccountStore(t *testing.T) {
	t.Run("memory", func(t *testing.T) { testDeleteAccountStore(t, &MemoryStore{}) })
	t.Run("postgres", func(t *testing.T) { testDeleteAccountStore(t, openTestPostgres(t)) })
}

type accountTestStore interface {
	DeviceStore
	GitHubStore
	PreferenceStore
	ShapeStore
	AgentVersions
}

func testDeleteAccountStore(t *testing.T, store accountTestStore) {
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner := "erase-" + randomHex(5)
	other := "keep-" + randomHex(5)
	check(store.Heartbeat(ctx, Pod{ID: "account-test"}))
	for _, o := range []string{owner, other} {
		check(store.Enrol(ctx, Device{ID: o, Owner: o}))
		check(store.SetAgentPin(ctx, o, "v0.1.1"))
		check(store.putWake(ctx, o, o, wake{ID: "wake", At: time.Now()}))
		check(store.SetGitHubAccount(ctx, o, &GitHubAccount{Token: o}))
		check(store.registerPush(ctx, pushRegistration{Owner: o, Installation: "phone", Topic: "topic", Token: o, Kinds: []string{"test"}, RegisteredAt: time.Now()}))
		check(store.SetPreferences(ctx, o, json.RawMessage(`{"quiet":true}`)))
		check(store.ReportShape(ctx, o, ReportedShape{ID: "shape", Shape: json.RawMessage(`{}`), Sighting: "event"}))
		check(store.NewTicket(ctx, []byte(o), o, "web", time.Minute))
		check(store.SetLease(ctx, Lease{Owner: o, Client: "client", Kind: "web", State: PresenceActive}, time.Minute))
	}
	check(store.SetPresence(ctx, "account-test", []string{owner, other}, time.Minute))
	// A browser can have a preference write in flight when deletion takes the
	// grant lock. It must either finish before erasure or be refused afterwards.
	startWrite := make(chan struct{})
	written := make(chan error, 1)
	go func() {
		<-startWrite
		written <- store.SetPreferences(ctx, owner, json.RawMessage(`{"quiet":false}`))
	}()
	var calls int
	revoke := func(a *GitHubAccount) error {
		calls++
		if a.Token != owner {
			return errors.New("wrong GitHub grant")
		}
		close(startWrite)
		return nil
	}
	check(store.DeleteAccount(ctx, owner, time.Now().Add(time.Hour), revoke))
	if err := <-written; err != nil && !errors.Is(err, errAccountDeleted) {
		t.Fatal(err)
	}
	check(store.DeleteAccount(ctx, owner, time.Now().Add(time.Hour), revoke))
	if calls != 1 {
		t.Fatalf("%d grant revocations", calls)
	}
	for _, o := range []string{owner, other} {
		exists := o == other
		d, err := store.Get(ctx, o)
		check(err)
		pin, err := store.AgentPin(ctx, o)
		check(err)
		wakes, err := store.dueWakes(ctx, o, o, time.Now())
		check(err)
		prefs, err := store.Preferences(ctx, o)
		check(err)
		shapes, err := store.Shapes(ctx, o)
		check(err)
		a, err := store.GitHubAccount(ctx, o)
		check(err)
		push, err := store.hasPush(ctx, o, "topic")
		check(err)
		present, err := store.Present(ctx, o)
		check(err)
		_, _, ticket, err := store.SpendTicket(ctx, []byte(o))
		check(err)
		leased, err := store.LeaseHeld(ctx, o, PresenceActive)
		check(err)
		for name, got := range map[string]bool{
			"device": d != nil, "pin": pin != "", "wakes": len(wakes) > 0,
			"preferences": len(prefs) > 0, "shapes": len(shapes) > 0, "github": a != nil,
			"push": push, "presence": present, "ticket": ticket, "lease": leased.Held,
		} {
			if got != exists {
				t.Errorf("%s for %s: got %t, want %t", name, o, got, exists)
			}
		}
		if p, ok := store.(*PostgresStore); ok {
			var seen bool
			check(p.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM shape_sightings WHERE owner=$1)`, o).Scan(&seen))
			if seen != exists {
				t.Errorf("sightings for %s: %t", o, seen)
			}
		}
	}
	if err := store.SetPreferences(ctx, owner, json.RawMessage(`{}`)); !errors.Is(err, errAccountDeleted) {
		t.Fatalf("late preference write: %v", err)
	}
	check(store.SetPresence(ctx, "account-test", []string{owner, other}, time.Minute))
	if active, err := store.Present(ctx, owner); err != nil || active {
		t.Fatalf("stale presence: %t %v", active, err)
	}
	if err := store.SetLease(ctx, Lease{Owner: owner, Client: "client", Kind: "web", State: PresenceActive}, time.Minute); !errors.Is(err, errAccountDeleted) {
		t.Fatalf("late lease: %v", err)
	}
	err := store.ConnectGitHubAccount(ctx, owner, func() (*GitHubAccount, error) {
		t.Fatal("redeemed a stale OAuth callback")
		return nil, nil
	})
	if !errors.Is(err, errAccountDeleted) {
		t.Fatalf("late GitHub callback: %v", err)
	}
}

func TestKeycloakAdminAtAPrivateAddress(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodPost {
			w.Write([]byte(`{"access_token":"admin-token"}`))
			return
		}
		w.WriteHeader(204)
	}))
	t.Cleanup(srv.Close)
	// The issuer's own address is never called: it answers nothing here.
	k, err := NewKeycloakAdmin("https://auth.invalid/realms/outpost", srv.URL+"/kc/", "eraser", "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	token, err := k.accessToken(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := k.deleteUser(context.Background(), token, "someone"); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /kc/realms/outpost/protocol/openid-connect/token", "DELETE /kc/admin/realms/outpost/users/someone"}
	if !slices.Equal(paths, want) {
		t.Fatalf("called %q, want %q", paths, want)
	}
	for _, direct := range []string{"keycloak:8080", "ftp://keycloak", "http://user@keycloak", "http://keycloak?x=1"} {
		if _, err := NewKeycloakAdmin("https://auth.invalid/realms/outpost", direct, "eraser", "test-secret"); err == nil {
			t.Errorf("%q was taken as a Keycloak address", direct)
		}
	}
}
