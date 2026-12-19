package enrol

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
)

// fakeIssuer is a Keycloak stand-in: discovery, the device endpoint, the token endpoint (device
// code with pending and slow_down first, then refresh with rotation), and revocation.
type fakeIssuer struct {
	mu       sync.Mutex
	polls    int
	refresh  string
	revoked  []string
	forms    []map[string]string
	register int
}

func (f *fakeIssuer) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	var base string
	mux.HandleFunc("/realm/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		base = "http://" + r.Host + "/realm"
		_ = json.NewEncoder(w).Encode(map[string]string{
			"device_authorization_endpoint": base + "/device", "token_endpoint": base + "/token", "revocation_endpoint": base + "/revoke",
		})
	})
	record := func(r *http.Request) map[string]string {
		_ = r.ParseForm()
		m := map[string]string{}
		for k := range r.PostForm {
			m[k] = r.PostForm.Get(k)
		}
		f.mu.Lock()
		f.forms = append(f.forms, m)
		f.mu.Unlock()
		return m
	}
	mux.HandleFunc("/realm/device", func(w http.ResponseWriter, r *http.Request) {
		form := record(r)
		if form["client_id"] != "outpost-host" || !strings.Contains(form["scope"], "offline_access") {
			t.Errorf("device form: %v", form)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"device_code": "dc", "user_code": "ABCD-EFGH",
			"verification_uri": "https://auth/device", "expires_in": 600, "interval": 1})
	})
	mux.HandleFunc("/realm/token", func(w http.ResponseWriter, r *http.Request) {
		form := record(r)
		f.mu.Lock()
		defer f.mu.Unlock()
		switch form["grant_type"] {
		case "urn:ietf:params:oauth:grant-type:device_code":
			f.polls++
			switch f.polls {
			case 1:
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
			case 2:
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"error":"slow_down"}`))
			default:
				f.refresh = "rt-1"
				_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","expires_in":300}`))
			}
		case "refresh_token":
			if form["refresh_token"] != f.refresh {
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			f.refresh = f.refresh + "x"
			_, _ = w.Write([]byte(`{"access_token":"at-2","refresh_token":"` + f.refresh + `","expires_in":300}`))
		}
	})
	mux.HandleFunc("/realm/revoke", func(w http.ResponseWriter, r *http.Request) {
		form := record(r)
		f.mu.Lock()
		f.revoked = append(f.revoked, form["token"])
		f.mu.Unlock()
	})
	mux.HandleFunc("/api/v1/devices/enrol", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.register++
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer at-1" {
			w.WriteHeader(401)
			return
		}
		var body Registration
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(Registered{DeviceID: body.DeviceID, Name: "box-" + body.DeviceID})
	})
	return mux
}

type memStore struct{ v string }

func (m *memStore) Get() (string, error) {
	if m.v == "" {
		return "", errors.New("empty")
	}
	return m.v, nil
}
func (m *memStore) Set(v string) error { m.v = v; return nil }

func TestDeviceFlowRefreshRevokeRegister(t *testing.T) {
	fi := &fakeIssuer{}
	srv := httptest.NewServer(fi.handler(t))
	defer srv.Close()
	ctx := context.Background()
	ep := Discover(ctx, srv.Client(), srv.URL+"/realm")
	if !strings.HasSuffix(ep.Device, "/realm/device") || !strings.HasSuffix(ep.Revoke, "/realm/revoke") {
		t.Fatalf("discovery: %+v", ep)
	}
	var waits []time.Duration
	flow := &Flow{Client: srv.Client(), Endpoint: ep, ClientID: "outpost-host", Scope: "openid profile email offline_access",
		Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }}
	da, err := flow.Start(ctx)
	if err != nil || da.UserCode != "ABCD-EFGH" {
		t.Fatalf("start: %+v %v", da, err)
	}
	tok, err := flow.Poll(ctx, da)
	if err != nil || tok.AccessToken != "at-1" || tok.RefreshToken != "rt-1" {
		t.Fatalf("poll: %v", err)
	}
	// pending at 1 s, slow_down at 1 s, then 6 s (slow_down adds 5 s).
	if len(waits) != 3 || waits[0] != time.Second || waits[2] != 6*time.Second {
		t.Fatalf("poll waits: %v", waits)
	}

	reg, err := Register(ctx, srv.Client(), srv.URL, tok.AccessToken, Registration{DeviceID: "d1"})
	if err != nil || reg.Name != "box-d1" || reg.DeviceID != "d1" {
		t.Fatalf("register: %+v %v", reg, err)
	}
	if _, err := Register(ctx, srv.Client(), srv.URL+"/missing", tok.AccessToken, Registration{}); !errors.Is(err, ErrNotSupported) {
		t.Fatalf("register on a plane without the endpoint: %v", err)
	}

	store := &memStore{v: "rt-1"}
	ts := &TokenSource{Client: srv.Client(), Endpoint: ep, ClientID: "outpost-host", Store: store}
	access, exp, err := ts.Token(ctx)
	if err != nil || access != "at-2" || time.Until(exp) < 4*time.Minute || store.v != "rt-1x" {
		t.Fatalf("token source: %q %v %v (stored %q)", access, exp, err, store.v)
	}
	// Cached until invalidated; then a refresh with the rotated token.
	if again, _, _ := ts.Token(ctx); again != "at-2" {
		t.Fatal("not cached")
	}
	ts.Invalidate()
	if _, _, err := ts.Token(ctx); err != nil || store.v != "rt-1xx" {
		t.Fatalf("rotation: %v %q", err, store.v)
	}
	// A stale refresh token is ErrRevoked.
	store.v = "stale"
	ts.Invalidate()
	if _, _, err := ts.Token(ctx); !errors.Is(err, ErrRevoked) {
		t.Fatalf("stale refresh: %v", err)
	}
	if err := Revoke(ctx, srv.Client(), ep, "outpost-host", "rt-1xx"); err != nil || len(fi.revoked) != 1 {
		t.Fatalf("revoke: %v %v", err, fi.revoked)
	}
}

func TestPollDenied(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":"access_denied"}`))
	}))
	defer srv.Close()
	flow := &Flow{Client: srv.Client(), Endpoint: Endpoints{Token: srv.URL}, ClientID: "c",
		Sleep: func(context.Context, time.Duration) error { return nil }}
	if _, err := flow.Poll(context.Background(), &DeviceAuth{DeviceCode: "x", Interval: 1, ExpiresIn: 60}); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("denied: %v", err)
	}
}

// A 403 from enrolment is the control plane refusing this sign-in, with its reason.
func TestRegisterRefusedCarriesTheReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "this sign-in belonged to a machine that was removed", http.StatusForbidden)
	}))
	defer srv.Close()
	_, err := Register(context.Background(), srv.Client(), srv.URL, "at", Registration{DeviceID: "d1"})
	var refused *RefusedError
	if !errors.As(err, &refused) || refused.Message != "this sign-in belonged to a machine that was removed" {
		t.Fatalf("register: %v", err)
	}
}
