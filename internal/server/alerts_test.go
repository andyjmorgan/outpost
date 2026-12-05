package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/coder/websocket"
)

const (
	alertSession = "ses_9da6c920-0d50-4fc6-8d01-dee465e4f184"
	otherSession = "ses_1b2c3d4e-0d50-4fc6-8d01-dee465e4f184"
	alertRequest = "req_0123456789abcdef0123456789abcdef"
	otherRequest = "req_fedcba9876543210fedcba9876543210"
	seenPath     = "/api/v1/alerts/seen"
)

// alertRig is one process with Apple push on, an account (alice) with a phone, and her machine
// connected. What Apple was asked to send arrives on sent.
type alertRig struct {
	t    *testing.T
	s    *Server
	h    *harness
	ws   *websocket.Conn
	sent chan string
	seq  int
}

func newAlertRig(t *testing.T, store DeviceStore) *alertRig {
	t.Helper()
	a, _ := testAPNS(t)
	sent := make(chan string, 16)
	a.client.Transport = appleTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		sent <- string(b)
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	})
	s := &Server{Auth: tokenAuth{}, Devices: store, APNS: a, Features: Features{FeatureAPNS: true, FeaturePresenceOnly: true}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close(); s.Close() })
	r := &alertRig{t: t, s: s, h: &harness{t, srv}, sent: sent}
	if code, _ := r.h.do("PUT", "/api/v1/push/installations/"+installID, "web:alice", `{"token":"aa","environment":"sandbox","kinds":["approval","question","failed","completed"]}`); code != 204 {
		t.Fatal(code)
	}
	if code, _ := r.h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"machine"}`); code != 200 {
		t.Fatal(code)
	}
	r.ws, _ = r.h.host("host:alice", "machine")
	t.Cleanup(func() { r.ws.CloseNow() })
	r.ping()
	return r
}

func (r *alertRig) write(msg string) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(r.t.Context(), 5*time.Second)
	defer cancel()
	if err := r.ws.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
		r.t.Fatal(err)
	}
}

// ping returns once the process has dealt with everything the machine sent before it.
func (r *alertRig) ping() {
	r.t.Helper()
	r.write(`{"jsonrpc":"2.0","id":"p","method":"host.ping","params":{}}`)
	ctx, cancel := context.WithTimeout(r.t.Context(), 5*time.Second)
	defer cancel()
	if _, b, err := readHost(ctx, r.ws); err != nil || !strings.Contains(string(b), `"pushEnabled":true`) {
		r.t.Fatalf("pong: %s %v", b, err)
	}
}

// alert has the machine report that a session needs attention.
func (r *alertRig) alert(kind wire.Attention, session, request string) {
	r.t.Helper()
	r.seq++
	req := ""
	if request != "" {
		req = fmt.Sprintf(`,"requestId":%q`, request)
	}
	r.write(fmt.Sprintf(`{"jsonrpc":"2.0","method":"host.lifecycle","params":{"v":1,"seq":%d,"at":%q,"attention":%q,"sessionId":%q%s}}`,
		r.seq, wire.Time(time.Now()), kind, session, req))
	r.ping()
}

func (r *alertRig) lease(state string) {
	r.t.Helper()
	if code, _ := r.h.do("PUT", "/api/v1/presence", "web:alice", leaseSeen(leaseClient, "web", state)); code != 204 {
		r.t.Fatal(code)
	}
}

func seenBody(host, session, request string) string {
	if request == "" {
		return fmt.Sprintf(`{"host":%q,"session":%q}`, host, session)
	}
	return fmt.Sprintf(`{"host":%q,"session":%q,"request":%q}`, host, session, request)
}

func (r *alertRig) seen(token, session, request string) {
	r.t.Helper()
	if code, body := r.h.do("POST", seenPath, token, seenBody("machine", session, request)); code != 204 {
		r.t.Fatalf("seen: %d %s", code, body)
	}
}

// pushed waits for one alert to reach the phone, and says what it carried.
func (r *alertRig) pushed(when string) string {
	r.t.Helper()
	select {
	case got := <-r.sent:
		return got
	case <-time.After(5 * time.Second):
		r.t.Fatalf("%s: the phone was not alerted", when)
		return ""
	}
}

// quiet fails if the phone is alerted within d.
func (r *alertRig) quiet(d time.Duration, when string) {
	r.t.Helper()
	select {
	case got := <-r.sent:
		r.t.Fatalf("%s: the phone was alerted: %s", when, got)
	case <-time.After(d):
	}
}

func (r *alertRig) holding() int {
	r.s.holds.mu.Lock()
	defer r.s.holds.mu.Unlock()
	return len(r.s.holds.held)
}

// Someone is using an app. A request that needs them waits to be seen there, and goes to the
// phone if no app says it was.
func TestAnAlertNobodySawGoesToThePhone(t *testing.T) {
	tune(t, &holdFor, 400*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.lease("active")
	began := time.Now()
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.quiet(200*time.Millisecond, "while it waits to be seen")
	if got := r.pushed("nobody saw it"); !strings.Contains(got, alertRequest) {
		t.Fatalf("the alert lost its request: %s", got)
	}
	if waited := time.Since(began); waited < holdFor {
		t.Fatalf("pushed after %s, before the wait was over", waited)
	}
	if n := r.s.stats.alertsHeld[heldUnseen].Load(); n != 1 {
		t.Fatalf("counted %d unseen", n)
	}
	// The person is still in the app when it goes, and that does not stop it.
	r.quiet(100*time.Millisecond, "after the one alert")
}

func TestAnAlertSeenInTheAppStaysOffThePhone(t *testing.T) {
	tune(t, &holdFor, 300*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.lease("active")
	r.alert(wire.AttentionQuestion, alertSession, alertRequest)
	r.seen("web:alice", alertSession, alertRequest)
	if r.holding() != 0 {
		t.Fatal("a seen alert is still held")
	}
	r.quiet(2*holdFor, "seen in the app")
	if n := r.s.stats.alertsHeld[heldSeen].Load(); n != 1 {
		t.Fatalf("counted %d seen", n)
	}
}

// The app hears of a request over its own channel, which can be quicker than the machine's
// word to the relay.
func TestSeenBeforeTheAlertArrives(t *testing.T) {
	tune(t, &holdFor, 300*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.lease("active")
	r.seen("web:alice", alertSession, alertRequest)
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	if r.holding() != 0 {
		t.Fatal("an alert already seen was held")
	}
	r.quiet(2*holdFor, "seen before it arrived")
	// That was for one alert. The next request in the session waits like any other.
	r.alert(wire.AttentionApproval, alertSession, otherRequest)
	r.pushed("the next request, which nobody saw")
}

func TestSeenIsForOneAlert(t *testing.T) {
	tune(t, &holdFor, 400*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.lease("active")
	if code, _ := r.h.do("POST", "/api/v1/devices/enrol", "host:bob", `{"deviceId":"bobs"}`); code != 200 {
		t.Fatal(code)
	}
	if code, _ := r.h.do("PUT", "/api/v1/presence", "web:bob", lease(otherClient, "web", "active")); code != 204 {
		t.Fatal(code)
	}
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	// Another request, another session, another machine, another account: none of them saw this.
	r.seen("web:alice", alertSession, otherRequest)
	r.seen("web:alice", otherSession, alertRequest)
	r.seen("web:bob", alertSession, alertRequest)
	if code, _ := r.h.do("POST", seenPath, "web:alice", seenBody("another", alertSession, alertRequest)); code != 204 {
		t.Fatal(code)
	}
	if r.holding() != 1 {
		t.Fatal("an alert was dropped by word of another")
	}
	r.pushed("nobody saw this one")

	// A client that names no request has shown the session, whatever it is asking.
	r.alert(wire.AttentionQuestion, alertSession, otherRequest)
	r.seen("web:alice", alertSession, "")
	r.quiet(2*holdFor, "the session was seen")
	// And a machine that names no request is answered by any word about the session.
	r.alert(wire.AttentionQuestion, otherSession, "")
	r.seen("web:alice", otherSession, alertRequest)
	r.quiet(2*holdFor, "the session was seen, by a client that knew the request")
}

// The same request reported twice is one alert.
func TestTheSameRequestIsHeldOnce(t *testing.T) {
	tune(t, &holdFor, 300*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.lease("active")
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	if r.holding() != 1 {
		t.Fatalf("holding %d", r.holding())
	}
	r.pushed("nobody saw it")
	r.quiet(2*holdFor, "after the one alert")
}

// A session that finished or failed asks for nothing: while someone is in an app it is theirs
// to find there, and nothing waits or is sent.
func TestOnlyRequestsWaitToBeSeen(t *testing.T) {
	tune(t, &holdFor, 200*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.lease("active")
	r.alert(wire.AttentionCompleted, alertSession, "")
	r.alert(wire.AttentionFailed, alertSession, "")
	if r.holding() != 0 {
		t.Fatal("a notification was held")
	}
	r.quiet(3*holdFor, "someone is in an app")
	// With nobody there they go to the phone at once, as before.
	r.lease("away")
	r.alert(wire.AttentionFailed, alertSession, "")
	r.pushed("nobody in an app")
}

// Only an app someone is using has shown them anything.
func TestSeenFromAnAppNobodyIsUsing(t *testing.T) {
	tune(t, &holdFor, 400*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.lease("active")
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.lease("away")
	r.seen("web:alice", alertSession, alertRequest)
	if r.holding() != 1 {
		t.Fatal("a client nobody is using took the alert")
	}
	r.pushed("the person had left")
}

// A client from before it could say what it shows cannot be waited for: while someone is
// using it, it holds the alert back, as it did.
func TestAnOlderClientIsNotWaitedFor(t *testing.T) {
	tune(t, &holdFor, 200*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	if code, _ := r.h.do("PUT", "/api/v1/presence", "web:alice", lease(otherClient, "desktop", "active")); code != 204 {
		t.Fatal(code)
	}
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	if r.holding() != 0 {
		t.Fatal("an alert waited for a client that cannot say it showed it")
	}
	r.quiet(3*holdFor, "someone is using an older app")
	// Beside a newer client in use, still: one that says nothing is enough.
	r.lease("active")
	r.alert(wire.AttentionApproval, alertSession, otherRequest)
	r.quiet(3*holdFor, "an older and a newer app both in use")
	// Once the older one is left, the newer one is asked.
	if code, _ := r.h.do("PUT", "/api/v1/presence", "web:alice", lease(otherClient, "desktop", "away")); code != 204 {
		t.Fatal(code)
	}
	r.alert(wire.AttentionQuestion, otherSession, otherRequest)
	r.pushed("only the newer app in use, and it did not say")
}

// brokenTell is a store that cannot carry word to the other processes.
type brokenTell struct{ *MemoryStore }

func (brokenTell) Tell(context.Context, Event) error { return errors.New("the store is unreachable") }

func TestSeenIsRefusedPlainly(t *testing.T) {
	r := newAlertRig(t, brokenTell{&MemoryStore{}})
	r.lease("active")
	for _, c := range []struct {
		token, body string
		want        int
	}{
		{"", seenBody("machine", alertSession, alertRequest), 401},
		// A machine's token is no client's.
		{"host:alice", seenBody("machine", alertSession, alertRequest), 401},
		{"web:alice", `{`, 400},
		{"web:alice", seenBody("", alertSession, ""), 400},
		{"web:alice", seenBody("not a machine", alertSession, ""), 400},
		{"web:alice", seenBody("machine", "my own session name", ""), 400},
		{"web:alice", seenBody("machine", alertSession, "request 1"), 400},
		// A field from a newer client is let through.
		{"web:alice", `{"host":"machine","session":"` + alertSession + `","client":"x"}`, 204},
		// A machine held elsewhere, and no way to pass word on: say so.
		{"web:alice", seenBody("elsewhere", alertSession, ""), 500},
	} {
		if code, body := r.h.do("POST", seenPath, c.token, c.body); code != c.want {
			t.Errorf("%s as %q: %d %s, want %d", c.body, c.token, code, body, c.want)
		}
	}
	req, _ := http.NewRequest("POST", r.h.srv.URL+seenPath, strings.NewReader(seenBody("machine", alertSession, "")))
	req.Header.Set("Authorization", "Bearer web:alice")
	req.Header.Set("Content-Type", "text/plain")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("a form post: %d", res.StatusCode)
	}
}

// When the store cannot say whether anyone is using an app, a "seen" is not believed.
func TestSeenWhenTheStoreCannotSay(t *testing.T) {
	tune(t, &holdFor, 300*time.Millisecond)
	store := &flakyLeases{MemoryStore: &MemoryStore{}}
	r := newAlertRig(t, store)
	r.lease("active")
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	store.broken.Store(true)
	r.seen("web:alice", alertSession, alertRequest)
	r.pushed("the store could not say")
}

// A process that stops in an orderly way sends what it holds: the alerts would be lost with it.
func TestStoppingSendsHeldAlerts(t *testing.T) {
	tune(t, &holdFor, time.Minute)
	r := newAlertRig(t, &MemoryStore{})
	r.lease("active")
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.alert(wire.AttentionQuestion, otherSession, otherRequest)
	r.quiet(100*time.Millisecond, "while they wait")
	r.s.Close()
	got := r.pushed("the first") + r.pushed("the second")
	if !strings.Contains(got, alertRequest) || !strings.Contains(got, otherRequest) {
		t.Fatalf("stopping sent %s", got)
	}
	if n := r.s.stats.alertsHeld[heldFlushed].Load(); n != 2 {
		t.Fatalf("counted %d flushed", n)
	}
	// And holds nothing after: what arrives while it stops goes straight to the phone.
	if r.s.hold("alice", pushAlert{attention: wire.AttentionApproval, hostID: "machine", sessionID: new(alertSession)}) {
		t.Fatal("a stopping process held an alert")
	}
}

// An alert with nothing an app could name it by cannot wait for one.
func TestAnAlertWithNoSessionIsNotHeld(t *testing.T) {
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}}
	if s.hold("alice", pushAlert{attention: wire.AttentionApproval}) {
		t.Fatal("held an alert no app could say it saw")
	}
}

// The app's word arrives at one process, and the machine's alert is held at another.
func TestSeenAtAnotherProcess(t *testing.T) {
	tune(t, &holdFor, time.Minute)
	c := newCluster(t, 2)
	c.enrol("alice", "box")
	ws, _ := c.h[0].host("host:alice", "box")
	defer ws.CloseNow()
	waitFor(t, "the machine's socket", func() bool { return c.conn(0, "box") != nil })
	if code, _ := c.h[1].do("PUT", "/api/v1/presence", "web:alice", leaseSeen(leaseClient, "web", "active")); code != 204 {
		t.Fatal(code)
	}
	holding := func() int {
		c.s[0].holds.mu.Lock()
		defer c.s[0].holds.mu.Unlock()
		return len(c.s[0].holds.held)
	}
	alert := pushAlert{attention: wire.AttentionApproval, hostID: "box", sessionID: new(alertSession), requestID: new(alertRequest)}
	if route := c.s[0].routePush(c.conn(0, "box"), alert); route != pushHold {
		t.Fatalf("a lease taken at the other process: route %d", route)
	}
	if !c.s[0].hold("alice", alert) || holding() != 1 {
		t.Fatal("the alert was not held")
	}
	// Word of another session changes nothing.
	if code, _ := c.h[1].do("POST", seenPath, "web:alice", seenBody("box", otherSession, "")); code != 204 {
		t.Fatal(code)
	}
	if code, _ := c.h[1].do("POST", seenPath, "web:alice", seenBody("box", alertSession, alertRequest)); code != 204 {
		t.Fatal(code)
	}
	waitFor(t, "word that it was seen to cross", func() bool { return holding() == 0 })
	if n := c.s[0].stats.alertsHeld[heldSeen].Load(); n != 1 {
		t.Fatalf("counted %d seen", n)
	}
	// The process that only passed word on keeps nothing.
	c.s[1].holds.mu.Lock()
	kept := len(c.s[1].holds.seen) + len(c.s[1].holds.held)
	c.s[1].holds.mu.Unlock()
	if kept != 0 {
		t.Fatalf("the other process kept %d", kept)
	}
}
