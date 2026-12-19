package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/coder/websocket"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

const installID = "9da6c920-0d50-4fc6-8d01-dee465e4f184"

func TestPushRegistration(t *testing.T) {
	store := &MemoryStore{}
	s := &Server{Auth: tokenAuth{}, Devices: store, APNS: &APNS{topic: "test"}}
	const path = "/api/v1/push/installations/" + installID
	const body = `{"token":"AABB","environment":"sandbox"}`
	check := func(h *harness, method, owner, body string, want int) {
		t.Helper()
		code, got := h.do(method, path, owner, body)
		if code != want || strings.Contains(got, "AABB") {
			t.Fatalf("%s: %d %q", method, code, got)
		}
	}
	off := httptest.NewServer((&Server{Auth: s.Auth, Devices: store}).Handler())
	defer off.Close()
	check(&harness{t, off}, "PUT", "web:alice", body, 404)
	on := httptest.NewServer(s.Handler())
	defer on.Close()
	h := &harness{t, on}
	check(h, "PUT", "host:alice", body, 401)
	check(h, "DELETE", "", "", 401)
	for _, bad := range []string{
		`{"token":"xx","environment":"sandbox"}`, `{"token":"abc","environment":"sandbox"}`,
		`{"token":"abcd","environment":"test"}`, body + "{}",
		`{"token":"ab","environment":"sandbox","kinds":["foo"]}`, strings.Repeat(" ", 4096) + body,
		`{"token":"ab","environment":"sandbox","owner":"bob"}`,
	} {
		check(h, "PUT", "web:alice", bad, 400)
	}
	check(h, "PUT", "web:alice", body, 204)
	check(h, "DELETE", "web:bob", "", 204)
	got, _ := store.pushTargets(t.Context(), "alice", "test", "question")
	if len(got) != 1 || got[0].Token != "aabb" {
		t.Fatalf("default registration: %+v", got)
	}
	completed, _ := store.pushTargets(t.Context(), "alice", "test", "completed")
	if len(completed) != 0 {
		t.Fatal("completion enabled by default")
	}
	check(h, "PUT", "web:alice", `{"token":"aacc","environment":"sandbox","kinds":["completed"]}`, 204)
	check(h, "PUT", "web:bob", `{"token":"aacc","environment":"sandbox"}`, 204)
	check(h, "DELETE", "web:alice", "", 204)
	if ok, _ := store.hasPush(t.Context(), "alice", "test"); ok {
		t.Fatal("token stayed on old account")
	}
	if ok, _ := store.hasPush(t.Context(), "bob", "test"); !ok {
		t.Fatal("old account revoked new registration")
	}
	check(&harness{t, off}, "DELETE", "web:bob", "", 204)
	if ok, _ := store.hasPush(t.Context(), "bob", "test"); ok {
		t.Fatal("registration survived logout while push was paused")
	}
	check(h, "DELETE", "web:bob", "", 204)
}

type appleTransport func(*http.Request) (*http.Response, error)

func (f appleTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testAPNS(t *testing.T) (*APNS, *ecdsa.PublicKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "test.p8")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), 0600); err != nil {
		t.Fatal(err)
	}
	a, err := NewAPNS("TEAM", "KID", "test", path)
	if err != nil {
		t.Fatal(err)
	}
	return a, &key.PublicKey
}

func TestAPNSRequestAndRejection(t *testing.T) {
	a, pub := testAPNS(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	target := pushRegistration{Token: "abcd", Environment: "production", RegisteredAt: now}
	signal := pushAlert{text: alertText[wire.AttentionQuestion], attention: wire.AttentionQuestion}
	status, reason := 200, ""
	var firstJWT string
	a.client.Transport = appleTransport(func(r *http.Request) (*http.Response, error) {
		host := "api.push.apple.com"
		if target.Environment == "sandbox" {
			host = "api.sandbox.push.apple.com"
		}
		if r.Method != "POST" || r.URL.String() != "https://"+host+"/3/device/abcd" ||
			r.Header.Get("apns-topic") != "test" || r.Header.Get("apns-push-type") != "alert" {
			t.Fatalf("APNs request: %v %v", r.URL, r.Header)
		}
		raw := strings.TrimPrefix(r.Header.Get("Authorization"), "bearer ")
		token, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.ES256})
		var claims jwt.Claims
		if err != nil || token.Claims(pub, &claims) != nil || claims.Issuer != "TEAM" || claims.IssuedAt == nil ||
			time.Since(claims.IssuedAt.Time()) > time.Minute || token.Headers[0].KeyID != "KID" {
			t.Fatal("invalid provider JWT")
		}
		if firstJWT != "" && raw != firstJWT {
			t.Fatal("provider token regenerated for every push")
		}
		firstJWT = raw
		payload, err := io.ReadAll(r.Body)
		if err != nil || string(payload) != `{"aps":{"alert":"A session has a question for you","sound":"default"},"attention":"question"}` {
			t.Fatalf("unexpected payload: %s", payload)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(reason))}, nil
	})
	for _, tc := range []struct {
		status          int
		reason          string
		timestamp       int64
		invalid, failed bool
	}{
		{200, "", 0, false, false}, {410, "Unregistered", now.Add(-time.Hour).UnixMilli(), false, false},
		{410, "Unregistered", now.UnixMilli(), true, false}, {400, "BadDeviceToken", 0, true, false},
		{403, "InvalidProviderToken", 0, false, true}, {429, "TooManyRequests", 0, false, true}, {503, "ServiceUnavailable", 0, false, true},
	} {
		status, reason = tc.status, fmt.Sprintf(`{"reason":%q,"timestamp":%d}`, tc.reason, tc.timestamp)
		invalid, err := a.send(t.Context(), target, signal)
		if invalid != tc.invalid || (err != nil) != tc.failed {
			t.Errorf("%s: invalid %v, error %v", tc.reason, invalid, err)
		}
		target.Environment = "sandbox"
	}
}

// Keep the production HTTP transport and protocol negotiation. Only DNS and
// the trust root point at a local stand-in for Apple's sandbox.
func TestAPNSTransportUsesHTTP2(t *testing.T) {
	a, _ := testAPNS(t)
	apple := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || r.Host != "api.sandbox.push.apple.com" {
			t.Errorf("received %s to %s", r.Proto, r.Host)
		}
		w.WriteHeader(http.StatusOK)
	}))
	apple.EnableHTTP2 = true
	apple.StartTLS()
	defer apple.Close()
	tr := a.client.Transport.(*http.Transport)
	tr.Proxy = nil
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, apple.Listener.Addr().String())
	}
	roots := x509.NewCertPool()
	roots.AddCert(apple.Certificate())
	tr.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: "example.com"}
	if _, err := a.send(t.Context(), pushRegistration{Token: "abcd", Environment: "sandbox"}, pushAlert{text: "Test alert"}); err != nil {
		t.Fatal(err)
	}
}

func TestLifecyclePushFromHostSocket(t *testing.T) {
	tune(t, &holdFor, 200*time.Millisecond)
	a, _ := testAPNS(t)
	sent := make(chan string, 8)
	a.client.Transport = appleTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		sent <- r.URL.Path + " " + string(b)
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	})
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, APNS: a, LocalMCP: true}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	h := &harness{t, srv}
	for user, token := range map[string]string{"alice": "aa", "bob": "bb"} {
		code, _ := h.do("PUT", "/api/v1/push/installations/"+installID, "web:"+user, `{"token":"`+token+`","environment":"sandbox"}`)
		if code != 204 {
			t.Fatal(code)
		}
	}
	if code, _ := h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"machine"}`); code != 200 {
		t.Fatal(code)
	}
	ws, _ := h.host("host:alice", "machine")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	write := func(msg string) {
		t.Helper()
		if err := ws.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	ping := func() {
		write(`{"jsonrpc":"2.0","id":"p","method":"host.ping","params":{}}`)
		_, b, err := readHost(ctx, ws)
		if err != nil || !strings.Contains(string(b), `"pushEnabled":true`) {
			t.Fatalf("pong: %s %v", b, err)
		}
	}
	ping()
	notify := func(seq int, kind, id string) {
		write(fmt.Sprintf(`{"jsonrpc":"2.0","method":"host.lifecycle","params":{"v":1,"seq":%d,"at":"%s","attention":%q,"sessionId":%q}}`, seq, wire.Time(time.Now()), kind, id))
	}
	const id = "ses_9da6c920-0d50-4fc6-8d01-dee465e4f184"
	notify(1, "question", "private-session-title")
	notify(2, "unknown", id)
	notify(3, "completed", id)
	const requestID = "req_0123456789abcdef0123456789abcdef"
	write(fmt.Sprintf(`{"jsonrpc":"2.0","method":"host.lifecycle","params":{"v":1,"seq":4,"at":%q,"attention":"approval","sessionId":%q,"requestId":"PRIVATE command"}}`, wire.Time(time.Now()), id))
	write(fmt.Sprintf(`{"jsonrpc":"2.0","method":"host.lifecycle","params":{"v":1,"seq":4,"at":%q,"attention":"approval","sessionId":%q,"requestId":%q}}`, wire.Time(time.Now()), id, requestID))
	notify(4, "question", id)
	select {
	case got := <-sent:
		if !strings.HasPrefix(got, "/3/device/aa ") || strings.Contains(got, "PRIVATE") || !strings.Contains(got, id) ||
			!strings.Contains(got, `"hostId":"machine"`) || !strings.Contains(got, requestID) {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal("missing push")
	}
	// A browser's open socket on another machine of the account holds nothing back: only a
	// client's lease says someone is using an app.
	other := &hostConn{owner: "alice", clients: map[uint32]*clientConn{1: {clientType: "browser"}}}
	s.mu.Lock()
	s.hosts["second"] = other
	s.mu.Unlock()
	notify(5, "question", id)
	select {
	case got := <-sent:
		if !strings.Contains(got, `"attention":"question"`) {
			t.Fatalf("unexpected push with a browser socket open: %s", got)
		}
	case <-ctx.Done():
		t.Fatal("a browser's socket held a question back")
	}
	write(`{"jsonrpc":"2.0","id":7,"method":"host.notifyOperator","params":{"owner":"bob","message":"private"}}`)
	if _, b, err := readHost(ctx, ws); err != nil || !strings.Contains(string(b), "invalid operator notification") {
		t.Fatalf("unexpected operator arguments: %s %v", b, err)
	}
	write(`{"jsonrpc":"2.0","id":8,"method":"host.notifyOperator"}`)
	if _, b, err := readHost(ctx, ws); err != nil || !strings.Contains(string(b), `"result":{}`) {
		t.Fatalf("operator alert with browser open: %s %v", b, err)
	}
	select {
	case got := <-sent:
		if got != `/3/device/aa {"aps":{"alert":"Your Outpost agent needs your attention.","sound":"default"}}` {
			t.Fatalf("unexpected operator push: %s", got)
		}
	case <-ctx.Done():
		t.Fatal("missing explicit push while browser connected")
	}
	write(fmt.Sprintf(`{"jsonrpc":"2.0","id":9,"method":"host.notifyOperator","params":{"message":"Nightly job finished.","sessionId":%q}}`, id))
	if _, b, err := readHost(ctx, ws); err != nil || !strings.Contains(string(b), `"result":{}`) {
		t.Fatalf("linked operator alert: %s %v", b, err)
	}
	select {
	case got := <-sent:
		if got != `/3/device/aa {"aps":{"alert":"Nightly job finished.","sound":"default"},"hostId":"machine","sessionId":"`+id+`"}` {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal("missing linked operator push")
	}
	// A reminder carries no words: the phone takes them from its own strings, by loc-key.
	write(fmt.Sprintf(`{"jsonrpc":"2.0","id":20,"method":"host.notifyOperator","params":{"reason":"reminder","sessionId":%q}}`, id))
	if _, b, err := readHost(ctx, ws); err != nil || !strings.Contains(string(b), `"result":{}`) {
		t.Fatalf("reminder: %s %v", b, err)
	}
	select {
	case got := <-sent:
		if got != `/3/device/aa {"aps":{"alert":{"loc-key":"notice.reminder"},"sound":"default"},"hostId":"machine","sessionId":"`+id+`","reason":"reminder"}` {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal("missing reminder push")
	}
	for n, params := range []string{
		`{"reason":"reminder"}`, // about no session
		fmt.Sprintf(`{"reason":"reminder","sessionId":%q,"message":"words"}`, id),
		fmt.Sprintf(`{"reason":"reminder","sessionId":%q,"requestId":%q}`, id, requestID),
		fmt.Sprintf(`{"reason":"birthday","sessionId":%q}`, id),
	} {
		write(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"host.notifyOperator","params":%s}`, 30+n, params))
		if _, b, err := readHost(ctx, ws); err != nil || !strings.Contains(string(b), "invalid operator notification") {
			t.Fatalf("%s: %s %v", params, b, err)
		}
	}
	// An agent that pings about the request it is waiting on, a moment after the request's own
	// alert went out: once is enough.
	write(fmt.Sprintf(`{"jsonrpc":"2.0","id":10,"method":"host.notifyOperator","params":{"sessionId":%q,"requestId":%q}}`, id, requestID))
	if _, b, err := readHost(ctx, ws); err != nil || !strings.Contains(string(b), `"result":{}`) {
		t.Fatalf("generic ping for a pending request: %s %v", b, err)
	}
	select {
	case got := <-sent:
		t.Fatalf("the phone was alerted twice about one request: %s", got)
	case <-time.After(holdFor + 100*time.Millisecond):
	}
	// Later, it is a reminder, and goes out.
	write(fmt.Sprintf(`{"jsonrpc":"2.0","id":11,"method":"host.notifyOperator","params":{"sessionId":%q,"requestId":%q,"kind":"steer"}}`, id, requestID))
	if _, b, err := readHost(ctx, ws); err != nil || !strings.Contains(string(b), `"result":{}`) {
		t.Fatalf("generic ping for a pending request: %s %v", b, err)
	}
	select {
	case got := <-sent:
		if !strings.Contains(got, `"requestId":"`+requestID+`"`) || !strings.Contains(got, `"alert":"Your Outpost agent needs your attention."`) {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal("generic request ping was suppressed by open browser")
	}
	s.mu.Lock()
	delete(s.hosts, "second")
	s.mu.Unlock()
	notify(6, "failed", id)
	select {
	case got := <-sent:
		var payload struct{ Attention string }
		_, body, _ := strings.Cut(got, " ")
		if err := json.Unmarshal([]byte(body), &payload); err != nil || payload.Attention != "failed" {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal("missing failure push")
	}
}

func TestHostWatchesOnlyWithRegisteredInstallation(t *testing.T) {
	a, _ := testAPNS(t)
	s := &Server{Auth: DevAuth{}, Devices: &MemoryStore{}, AutoEnrol: true, APNS: a, LocalMCP: true}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	watching := make(chan bool, 4)
	c := conn.New(conn.Config{
		URL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/hosts/connect", DeviceID: "dev-machine",
		Hello: func() wire.HostHelloParams { return wire.HostHelloParams{} }, PingEvery: 20 * time.Millisecond,
		WatchLifecycle: func(ctx context.Context, _ func(wire.HostLifecycleParams)) {
			watching <- true
			<-ctx.Done()
			watching <- false
		},
	})
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	defer func() { cancel(); <-done }()
	h := &harness{t, srv}
	path := "/api/v1/push/installations/" + installID
	if code, _ := h.do("PUT", path, "", `{"environment":"sandbox","token":"abcd"}`); code != 204 {
		t.Fatal(code)
	}
	expect := func(want bool) {
		t.Helper()
		select {
		case got := <-watching:
			if got != want {
				t.Fatalf("watching=%v, want %v", got, want)
			}
		case <-ctx.Done():
			t.Fatal("missing change to lifecycle subscription")
		}
	}
	expect(true)
	if code, _ := h.do("DELETE", path, "", ""); code != 204 {
		t.Fatal(code)
	}
	expect(false)
	if err := c.NotifyOperator(ctx, wire.HostNotifyOperatorParams{}); err == nil || !strings.Contains(err.Error(), "nobody to notify") {
		t.Fatalf("notify_operator after unregister: %v", err)
	}
}

func TestNotifyOperatorWithPushDisabled(t *testing.T) {
	s := &Server{Auth: DevAuth{}, Devices: &MemoryStore{}, AutoEnrol: true}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ws, _ := (&harness{t, srv}).host("", "dev-machine")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"jsonrpc":"2.0","id":1,"method":"host.notifyOperator"}`)); err != nil {
		t.Fatal(err)
	}
	if _, b, err := readHost(ctx, ws); err != nil || !strings.Contains(string(b), "disabled") {
		t.Fatalf("disabled operator alert: %s %v", b, err)
	}
}
