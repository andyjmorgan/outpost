package enrol

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// answer is a token endpoint that always answers status with body.
func answer(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// The agent stops for good on ErrRevoked (cmd/outpost-host's conn.Config.Fatal) and tells the
// person to enrol again. Only the issuer saying the grant or client is no longer valid may
// produce it: an outage, a proxy's error page or a network failure must leave the agent
// retrying, or a Keycloak restart would take every machine offline until someone re-enrols it.
func TestOnlyARefusedGrantCountsAsRevoked(t *testing.T) {
	ctx := context.Background()
	for _, code := range []string{"invalid_grant", "unauthorized_client", "invalid_client"} {
		srv, _ := answer(t, http.StatusBadRequest, `{"error":"`+code+`"}`)
		if _, err := Refresh(ctx, srv.Client(), Endpoints{Token: srv.URL}, "outpost-host", "rt"); !errors.Is(err, ErrRevoked) {
			t.Errorf("%s: %v, want ErrRevoked", code, err)
		}
	}
	transient := map[string]struct {
		status int
		body   string
	}{
		"a 503 page":              {http.StatusServiceUnavailable, "<html>Service Unavailable</html>"},
		"a 502 from a proxy":      {http.StatusBadGateway, "bad gateway"},
		"a 500 with JSON":         {http.StatusInternalServerError, `{"error":"server_error"}`},
		"temporarily_unavailable": {http.StatusServiceUnavailable, `{"error":"temporarily_unavailable"}`},
		"a 429":                   {http.StatusTooManyRequests, `{"error":"slow_down"}`},
	}
	for name, a := range transient {
		srv, _ := answer(t, a.status, a.body)
		_, err := Refresh(ctx, srv.Client(), Endpoints{Token: srv.URL}, "outpost-host", "rt")
		if err == nil || errors.Is(err, ErrRevoked) {
			t.Errorf("%s: %v, want a retryable error", name, err)
		}
	}
	// The issuer unreachable.
	srv, _ := answer(t, http.StatusOK, "")
	url := srv.URL
	srv.Close()
	if _, err := Refresh(ctx, http.DefaultClient, Endpoints{Token: url}, "outpost-host", "rt"); err == nil || errors.Is(err, ErrRevoked) {
		t.Errorf("an unreachable issuer: %v, want a retryable error", err)
	}
	// A 200 that carries no access token is not a token.
	srv, _ = answer(t, http.StatusOK, `{"refresh_token":"rt2"}`)
	if _, err := Refresh(ctx, srv.Client(), Endpoints{Token: srv.URL}, "outpost-host", "rt"); err == nil {
		t.Error("an answer without an access token was taken")
	}
}

type failingStore struct {
	v              string
	getErr, setErr error
	sets           int
}

func (f *failingStore) Get() (string, error) { return f.v, f.getErr }
func (f *failingStore) Set(v string) error {
	f.sets++
	if f.setErr != nil {
		return f.setErr
	}
	f.v = v
	return nil
}

// Keycloak rotates the refresh token on every use and the old one stops working. A rotated
// token that could not be saved must not be used either: the agent would run on it until its
// next restart and then present the old, dead token and be locked out.
func TestARotatedRefreshTokenThatCannotBeSavedIsNotUsed(t *testing.T) {
	srv, calls := answer(t, http.StatusOK, `{"access_token":"at","refresh_token":"rt-new","expires_in":300}`)
	disk := errors.New("disk full")
	store := &failingStore{v: "rt-old", setErr: disk}
	ts := &TokenSource{Client: srv.Client(), Endpoint: Endpoints{Token: srv.URL}, ClientID: "outpost-host", Store: store}
	if tok, _, err := ts.Token(context.Background()); err == nil || !errors.Is(err, disk) {
		t.Fatalf("Token = %q, %v; want the save error", tok, err)
	}
	// Nothing was cached: the next call refreshes again rather than handing out the token.
	if _, _, err := ts.Token(context.Background()); err == nil {
		t.Fatal("the token whose rotation was not saved was handed out")
	}
	if calls.Load() != 2 || store.sets != 2 {
		t.Fatalf("refreshes %d, saves %d; want 2 and 2", calls.Load(), store.sets)
	}

	// The same refresh token back (no rotation) is not written again.
	srv2, _ := answer(t, http.StatusOK, `{"access_token":"at","refresh_token":"rt-same","expires_in":300}`)
	same := &failingStore{v: "rt-same", setErr: disk}
	ts2 := &TokenSource{Client: srv2.Client(), Endpoint: Endpoints{Token: srv2.URL}, ClientID: "outpost-host", Store: same}
	if _, _, err := ts2.Token(context.Background()); err != nil || same.sets != 0 {
		t.Fatalf("an unrotated token: %v, %d saves", err, same.sets)
	}

	// No stored refresh token: the error is the store's, and the issuer is not asked.
	srv3, calls3 := answer(t, http.StatusOK, `{"access_token":"at","expires_in":300}`)
	missing := errors.New("not enrolled")
	ts3 := &TokenSource{Client: srv3.Client(), Endpoint: Endpoints{Token: srv3.URL}, ClientID: "outpost-host", Store: &failingStore{getErr: missing}}
	if _, _, err := ts3.Token(context.Background()); !errors.Is(err, missing) || calls3.Load() != 0 {
		t.Fatalf("no refresh token: %v, %d requests", err, calls3.Load())
	}
}

// A token close to expiry is refreshed before it is handed out: the relay would refuse it
// within the minute.
func TestATokenAboutToExpireIsRefreshed(t *testing.T) {
	srv, calls := answer(t, http.StatusOK, `{"access_token":"at","refresh_token":"rt","expires_in":30}`)
	ts := &TokenSource{Client: srv.Client(), Endpoint: Endpoints{Token: srv.URL}, ClientID: "outpost-host", Store: &failingStore{v: "rt"}}
	for range 3 {
		if _, _, err := ts.Token(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("a 30-second token was reused: %d refreshes for 3 calls", calls.Load())
	}
}

// Enrolment ends with a refresh token or not at all: without offline_access the machine would
// sign in once and be locked out when the access token expires. Other refusals end the poll
// instead of polling until the code expires.
func TestEnrolmentPollingEndsOnEveryFinalAnswer(t *testing.T) {
	ctx := context.Background()
	noSleep := func(context.Context, time.Duration) error { return nil }
	cases := map[string]struct {
		status int
		body   string
		want   string
	}{
		"no refresh token": {http.StatusOK, `{"access_token":"at","expires_in":300}`, "offline_access"},
		"expired_token":    {http.StatusBadRequest, `{"error":"expired_token"}`, "expired"},
		"a server error":   {http.StatusInternalServerError, `oops`, "token endpoint"},
		"invalid_client":   {http.StatusUnauthorized, `{"error":"invalid_client"}`, "invalid_client"},
	}
	for name, c := range cases {
		srv, calls := answer(t, c.status, c.body)
		flow := &Flow{Client: srv.Client(), Endpoint: Endpoints{Token: srv.URL}, ClientID: "outpost-host", Sleep: noSleep}
		tok, err := flow.Poll(ctx, &DeviceAuth{DeviceCode: "dc", Interval: 1, ExpiresIn: 600})
		if err == nil || tok != nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", name, err, c.want)
		}
		if calls.Load() != 1 {
			t.Errorf("%s: polled %d times, want once", name, calls.Load())
		}
	}
	// Stopping (the person pressed Ctrl-C) ends the poll at once.
	srv, calls := answer(t, http.StatusBadRequest, `{"error":"authorization_pending"}`)
	cctx, cancel := context.WithCancel(ctx)
	n := 0
	flow := &Flow{Client: srv.Client(), Endpoint: Endpoints{Token: srv.URL}, ClientID: "outpost-host",
		Sleep: func(ctx context.Context, _ time.Duration) error {
			if n++; n == 3 {
				cancel()
			}
			return ctx.Err()
		}}
	if _, err := flow.Poll(cctx, &DeviceAuth{DeviceCode: "dc", Interval: 1, ExpiresIn: 600}); !errors.Is(err, context.Canceled) {
		t.Errorf("after cancelling: %v", err)
	}
	if calls.Load() != 2 {
		t.Errorf("polled %d times after cancelling on the third wait, want 2", calls.Load())
	}
	// A device answer without a code is refused before anything is shown.
	srv, _ = answer(t, http.StatusOK, `{"verification_uri":"https://auth/device"}`)
	if _, err := (&Flow{Client: srv.Client(), Endpoint: Endpoints{Device: srv.URL}, ClientID: "outpost-host"}).Start(ctx); err == nil {
		t.Error("a device answer without codes was taken")
	}
}

// Registration failures say what the control plane answered, and are not taken for a control
// plane without enrolment. A 403 is the control plane refusing this sign-in: a RefusedError
// carrying its reason, which the CLI prints as it is.
func TestRegistrationFailuresAreReported(t *testing.T) {
	ctx := context.Background()
	srv, _ := answer(t, http.StatusForbidden, `{"error":"no"}`)
	_, err := Register(ctx, srv.Client(), srv.URL, "at", Registration{DeviceID: "d1"})
	var refused *RefusedError
	if !errors.As(err, &refused) || refused.Message != `{"error":"no"}` {
		t.Errorf("403: %v", err)
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusConflict, http.StatusInternalServerError} {
		srv, _ := answer(t, status, `{"error":"no"}`)
		_, err := Register(ctx, srv.Client(), srv.URL, "at", Registration{DeviceID: "d1"})
		if err == nil || errors.Is(err, ErrNotSupported) || !strings.Contains(err.Error(), http.StatusText(status)) {
			t.Errorf("%d: %v", status, err)
		}
	}
	srv, _ = answer(t, http.StatusOK, `not json`)
	if _, err := Register(ctx, srv.Client(), srv.URL, "at", Registration{DeviceID: "d1"}); err == nil {
		t.Error("an unreadable answer was taken as registered")
	}
}
