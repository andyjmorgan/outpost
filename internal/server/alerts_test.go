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
	if r.s.hold("alice", pushAlert{attention: wire.AttentionApproval, hostID: "machine", sessionID: new(alertSession)}, false, holdFor) {
		t.Fatal("a stopping process held an alert")
	}
}

// An alert with nothing an app could name it by cannot wait for one.
func TestAnAlertWithNoSessionIsNotHeld(t *testing.T) {
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}}
	if s.hold("alice", pushAlert{attention: wire.AttentionApproval}, false, holdFor) {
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
	if !c.s[0].hold("alice", alert, false, holdFor) || holding() != 1 {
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

// reportsCleared has the machine's agent say it reports when a request is answered.
func (r *alertRig) reportsCleared() {
	r.t.Helper()
	r.write(`{"jsonrpc":"2.0","method":"host.hello","params":{"os":"linux","arch":"amd64","agentVersion":"test","protocol":1,"capabilities":["` + clearedCapability + `"]}}`)
	r.ping()
}

// cleared has the machine report that a request needs nobody any more. It carries the number
// of the change that ended it, which the next alert may share.
func (r *alertRig) cleared(session, request string) {
	r.t.Helper()
	r.write(fmt.Sprintf(`{"jsonrpc":"2.0","method":"host.lifecycle","params":{"v":1,"seq":%d,"at":%q,"attention":"cleared","sessionId":%q,"requestId":%q}}`,
		r.seq+1, wire.Time(time.Now()), session, request))
	r.ping()
}

func (r *alertRig) kept() int {
	r.t.Helper()
	store := r.s.Devices.(*MemoryStore)
	store.mu.Lock()
	defer store.mu.Unlock()
	return len(store.kept)
}

// Answered before anyone said they saw it: nothing is left to alert about.
func TestAnAnsweredRequestIsTakenBack(t *testing.T) {
	tune(t, &holdFor, 300*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.lease("active")
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.cleared(alertSession, alertRequest)
	if r.holding() != 0 {
		t.Fatal("an answered request is still held")
	}
	r.quiet(2*holdFor, "answered while it waited")
	if n := r.s.stats.alertsHeld[heldAnswered].Load(); n != 1 {
		t.Fatalf("counted %d answered", n)
	}
	// The request that follows at once shares the number of the change, and is not lost.
	r.alert(wire.AttentionApproval, alertSession, otherRequest)
	if r.holding() != 1 {
		t.Fatal("the next request was dropped with the one it followed")
	}
	// Word of another request, or of one nobody holds, changes nothing.
	r.cleared(alertSession, alertRequest)
	r.cleared(otherSession, otherRequest)
	r.pushed("the next request, which nobody saw")
}

// Seen is not answered. Whoever saw a request and then left Outpost is alerted on the phone.
func TestSeenThenLeft(t *testing.T) {
	tune(t, &holdFor, time.Minute)
	tune(t, &keptEvery, 50*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.reportsCleared()
	r.lease("active")
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.seen("web:alice", alertSession, alertRequest)
	waitFor(t, "the seen request to be kept", func() bool { return r.kept() == 1 })
	r.quiet(300*time.Millisecond, "still in the app")
	r.lease("away")
	if got := r.pushed("they left without answering"); !strings.Contains(got, alertRequest) || !strings.Contains(got, alertSession) {
		t.Fatalf("the alert lost what it is about: %s", got)
	}
	// Once.
	r.lease("active")
	r.lease("away")
	r.quiet(300*time.Millisecond, "after the one alert")
	if n := r.s.stats.alertsKept[keptLeft].Load(); n != 1 {
		t.Fatalf("counted %d left", n)
	}
}

func TestSeenThenAnswered(t *testing.T) {
	tune(t, &holdFor, time.Minute)
	tune(t, &keptEvery, 50*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.reportsCleared()
	r.lease("active")
	// Seen before the machine's word arrived, and kept all the same.
	r.seen("web:alice", alertSession, alertRequest)
	r.alert(wire.AttentionQuestion, alertSession, alertRequest)
	waitFor(t, "the seen request to be kept", func() bool { return r.kept() == 1 })
	r.cleared(alertSession, alertRequest)
	if r.kept() != 0 {
		t.Fatal("an answered request is still kept")
	}
	r.lease("away")
	r.quiet(300*time.Millisecond, "they answered, then left")
	if n := r.s.stats.alertsKept[keptAnswered].Load(); n != 1 {
		t.Fatalf("counted %d answered", n)
	}
}

// Still in the app, and the request still stands: the phone is alerted after a while, once.
func TestSeenAndLeftStanding(t *testing.T) {
	tune(t, &holdFor, time.Minute)
	tune(t, &keptEvery, 50*time.Millisecond)
	tune(t, &repushAfter, 400*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.reportsCleared()
	r.lease("active")
	began := time.Now()
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.seen("web:alice", alertSession, alertRequest)
	r.quiet(200*time.Millisecond, "seen a moment ago")
	r.pushed("left standing")
	if waited := time.Since(began); waited < repushAfter {
		t.Fatalf("alerted after %s", waited)
	}
	r.quiet(2*repushAfter, "after the one alert")
	if n := r.s.stats.alertsKept[keptLate].Load(); n != 1 {
		t.Fatalf("counted %d late", n)
	}
}

// An agent from before it reported answers cannot take an alert back, so nothing is kept for
// it: seen is the end of it, as it was. So is an alert that names no request.
func TestSeenIsFinalForAnOlderAgent(t *testing.T) {
	tune(t, &holdFor, time.Minute)
	tune(t, &keptEvery, 50*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.lease("active")
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.seen("web:alice", alertSession, alertRequest)
	r.reportsCleared()
	r.alert(wire.AttentionQuestion, otherSession, "")
	r.seen("web:alice", otherSession, "")
	time.Sleep(100 * time.Millisecond)
	if r.kept() != 0 {
		t.Fatal("kept an alert that can never be taken back")
	}
	r.lease("away")
	r.quiet(300*time.Millisecond, "they left")
}

// brokenKeep is a store that cannot keep an alert.
type brokenKeep struct{ *MemoryStore }

func (brokenKeep) KeepAlert(context.Context, KeptAlert) error {
	return errors.New("the store is unreachable")
}

// A seen request the store cannot keep would never reach the phone if they walked away.
func TestSeenAndTheStoreCannotKeepIt(t *testing.T) {
	tune(t, &holdFor, time.Minute)
	r := newAlertRig(t, brokenKeep{&MemoryStore{}})
	r.reportsCleared()
	r.lease("active")
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.seen("web:alice", alertSession, alertRequest)
	r.pushed("the store could not keep it")
}

// slowKeep is a store that takes its time keeping an alert, until told to go on.
type slowKeep struct {
	*MemoryStore
	began, goOn chan struct{}
}

func (k slowKeep) KeepAlert(ctx context.Context, a KeptAlert) error {
	close(k.began)
	<-k.goOn
	return k.MemoryStore.KeepAlert(ctx, a)
}

// The answer arrives while the seen alert is still being written: it must not be left behind
// to alert the phone when they go.
func TestAnsweredWhileBeingKept(t *testing.T) {
	tune(t, &holdFor, time.Minute)
	tune(t, &keptEvery, 50*time.Millisecond)
	store := slowKeep{&MemoryStore{}, make(chan struct{}), make(chan struct{})}
	r := newAlertRig(t, store)
	r.reportsCleared()
	r.lease("active")
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.seen("web:alice", alertSession, alertRequest)
	<-store.began
	r.cleared(alertSession, alertRequest)
	close(store.goOn)
	r.lease("away")
	r.quiet(300*time.Millisecond, "they answered, then left")
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.kept) != 0 {
		t.Fatal("an answered request is still kept")
	}
}

func TestKeptAlertStore(t *testing.T) {
	t.Run("memory", func(t *testing.T) { checkKeptAlerts(t, &MemoryStore{}) })
	t.Run("postgres", func(t *testing.T) { checkKeptAlerts(t, openTestPostgres(t)) })
}

func checkKeptAlerts(t *testing.T, store DeviceStore) {
	ctx := context.Background()
	owner, other := "kept-"+randomHex(5), "kept-"+randomHex(5)
	a := KeptAlert{Owner: owner, Host: "box", Session: alertSession, Request: alertRequest, Attention: "approval"}
	b := KeptAlert{Owner: owner, Host: "box", Session: alertSession, Request: otherRequest, Attention: "question"}
	c := KeptAlert{Owner: other, Host: "box", Session: alertSession, Request: alertRequest, Attention: "approval"}
	keep := func(k KeptAlert) {
		t.Helper()
		if err := store.KeepAlert(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	// due are this test's alerts among those now due; a shared database may hold others'.
	due := func(after time.Duration) []DueAlert {
		t.Helper()
		all, err := store.DueAlerts(ctx, after)
		if err != nil {
			t.Fatal(err)
		}
		var mine []DueAlert
		for _, d := range all {
			if d.Owner == owner || d.Owner == other {
				mine = append(mine, d)
			}
		}
		return mine
	}
	lease := func(o, state string) {
		t.Helper()
		if err := store.SetLease(ctx, Lease{Owner: o, Client: leaseClient, Kind: "web", State: state}, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	lease(owner, PresenceActive)
	lease(other, PresenceActive)
	keep(a)
	keep(a) // twice is once
	keep(b)
	keep(c)
	if got := due(time.Hour); len(got) != 0 {
		t.Fatalf("due while everyone is in an app: %+v", got)
	}
	// Answered: forgotten, and only that one, whatever kind the caller knows it as.
	if was, err := store.ClearAlert(ctx, KeptAlert{Owner: owner, Host: "box", Session: alertSession, Request: otherRequest}); err != nil || !was {
		t.Fatalf("clearing a kept alert: %v %v", was, err)
	}
	if was, err := store.ClearAlert(ctx, b); err != nil || was {
		t.Fatalf("clearing it again: %v %v", was, err)
	}
	// One account leaves (being at the computer is not being in Outpost): its alert is due, once.
	lease(owner, PresenceNearby)
	got := due(time.Hour)
	if len(got) != 1 || got[0].KeptAlert != a || got[0].Late {
		t.Fatalf("after the owner left: %+v", got)
	}
	if got := due(time.Hour); len(got) != 0 {
		t.Fatalf("handed out twice: %+v", got)
	}
	// The other is still there, and its alert has stood too long.
	time.Sleep(20 * time.Millisecond)
	got = due(10 * time.Millisecond)
	if len(got) != 1 || got[0].KeptAlert != c || !got[0].Late {
		t.Fatalf("left standing: %+v", got)
	}
	// Kept alerts go with the account.
	lease(owner, PresenceActive)
	keep(a)
	if err := store.DeleteAccount(ctx, owner, time.Now().Add(time.Hour), func(*GitHubAccount) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := store.KeepAlert(ctx, a); !errors.Is(err, errAccountDeleted) {
		t.Fatalf("keeping an alert for a deleted account: %v", err)
	}
	if got := due(0); len(got) != 0 {
		t.Fatalf("a deleted account's alert is still kept: %+v", got)
	}
}

// ---- alerts an agent raises itself (notify_operator) ----

// leaseNotices is what a client sends that also shows operator notices.
func leaseNotices(client, kind, state string) string {
	return `{"client":"` + client + `","kind":"` + kind + `","state":"` + state + `","seen":true,"notices":true}`
}

// inApp puts alice in an app that shows operator notices (state active), or takes her out.
func (r *alertRig) inApp(state string) {
	r.t.Helper()
	if code, _ := r.h.do("PUT", "/api/v1/presence", "web:alice", leaseNotices(leaseClient, "web", state)); code != 204 {
		r.t.Fatal(code)
	}
}

// operator has the machine pass on a notify_operator call, and returns the relay's answer.
func (r *alertRig) operator(params string) string {
	r.t.Helper()
	r.seq++
	r.write(fmt.Sprintf(`{"jsonrpc":"2.0","id":"op%d","method":"host.notifyOperator","params":%s}`, r.seq, params))
	ctx, cancel := context.WithTimeout(r.t.Context(), 5*time.Second)
	defer cancel()
	_, b, err := readHost(ctx, r.ws)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

func accepted(answer string) bool { return strings.Contains(answer, `"result":{}`) }

func TestAnOperatorAlertWaitsToBeSeen(t *testing.T) {
	tune(t, &holdFor, 400*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.s.LocalMCP = true
	r.inApp("active")
	steer := fmt.Sprintf(`{"sessionId":%q,"message":"Blocked: which branch?","kind":"steer"}`, alertSession)
	// Seen in the app: the phone is left alone.
	if got := r.operator(steer); !accepted(got) {
		t.Fatal(got)
	}
	if r.holding() != 1 {
		t.Fatal("a steer alert did not wait for the app")
	}
	r.seen("web:alice", alertSession, "")
	r.quiet(2*holdFor, "seen in the app")
	// Not seen: the phone gets the agent's own words.
	if got := r.operator(steer); !accepted(got) {
		t.Fatal(got)
	}
	r.quiet(200*time.Millisecond, "while it waits to be seen")
	if got := r.pushed("nobody saw it"); !strings.Contains(got, "Blocked: which branch?") || !strings.Contains(got, alertSession) {
		t.Fatalf("pushed %s", got)
	}
	// An agent from before kinds tells no app, so nothing waits for one: the phone has it
	// at once, as it always did.
	if got := r.operator(fmt.Sprintf(`{"sessionId":%q,"message":"From an older agent."}`, alertSession)); !accepted(got) {
		t.Fatal(got)
	}
	if r.holding() != 0 {
		t.Fatal("a note no app was told of waited for an app")
	}
	if got := r.pushed("an older agent"); !strings.Contains(got, "From an older agent.") {
		t.Fatalf("pushed %s", got)
	}
	// For information only: the app has it, and nothing waits or is sent.
	if got := r.operator(fmt.Sprintf(`{"sessionId":%q,"message":"Nightly job finished.","kind":"info"}`, alertSession)); !accepted(got) {
		t.Fatal(got)
	}
	if r.holding() != 0 {
		t.Fatal("an info alert was held")
	}
	r.quiet(2*holdFor, "an info alert with someone in the app")
	// Nobody in an app: both kinds go to the phone at once.
	r.inApp("away")
	for _, kind := range []string{"steer", "info"} {
		if got := r.operator(fmt.Sprintf(`{"sessionId":%q,"message":"Nightly job finished.","kind":%q}`, alertSession, kind)); !accepted(got) {
			t.Fatal(got)
		}
		r.pushed(kind + " with nobody in an app")
	}
	if got := r.operator(`{"kind":"loud"}`); !strings.Contains(got, "invalid operator notification") {
		t.Fatalf("an unknown kind: %s", got)
	}
}

// A client from before operator notices shows none, so it holds nothing back: the phone is
// alerted whoever is using it, as it always was.
func TestAnOperatorAlertAndAnOlderClient(t *testing.T) {
	tune(t, &holdFor, 200*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.s.LocalMCP = true
	r.lease("active") // says what it shows, but shows no notices
	for _, kind := range []string{"steer", "info"} {
		if got := r.operator(fmt.Sprintf(`{"sessionId":%q,"message":"Deploy done.","kind":%q}`, alertSession, kind)); !accepted(got) {
			t.Fatal(got)
		}
		if r.holding() != 0 {
			t.Fatal("an alert waited for a client that cannot show it")
		}
		r.pushed(kind + " with an older client in use")
	}
	// One newer client beside it is not enough to be sure it was the one in front of them.
	if code, _ := r.h.do("PUT", "/api/v1/presence", "web:alice", leaseNotices(otherClient, "desktop", "active")); code != 204 {
		t.Fatal(code)
	}
	if got := r.operator(fmt.Sprintf(`{"sessionId":%q,"message":"Deploy done.","kind":"info"}`, alertSession)); !accepted(got) {
		t.Fatal(got)
	}
	r.pushed("an older and a newer client both in use")
}

// With no phone registered, or no Apple push at all, an alert still reaches someone in an app.
// It fails only when there is nobody to show it to.
func TestAnOperatorAlertWithoutAPhone(t *testing.T) {
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, LocalMCP: true}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close(); s.Close() })
	r := &alertRig{t: t, s: s, h: &harness{t, srv}, sent: make(chan string)}
	if code, _ := r.h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"machine"}`); code != 200 {
		t.Fatal(code)
	}
	r.ws, _ = r.h.host("host:alice", "machine")
	t.Cleanup(func() { r.ws.CloseNow() })
	steer := fmt.Sprintf(`{"sessionId":%q,"message":"Blocked: which branch?","kind":"steer"}`, alertSession)
	info := fmt.Sprintf(`{"sessionId":%q,"message":"Nightly job finished.","kind":"info"}`, alertSession)
	older := fmt.Sprintf(`{"sessionId":%q,"message":"From an older agent."}`, alertSession)
	for _, p := range []string{steer, info, older} {
		if got := r.operator(p); !strings.Contains(got, `"code":404`) || !strings.Contains(got, "nobody to notify") {
			t.Fatalf("nobody there: %s", got)
		}
	}
	// A client that shows no notices is nobody, for this.
	r.lease("active")
	if got := r.operator(steer); !strings.Contains(got, "nobody to notify") {
		t.Fatalf("only an older client there: %s", got)
	}
	r.inApp("active")
	for _, p := range []string{steer, info} {
		if got := r.operator(p); !accepted(got) {
			t.Fatalf("someone in an app: %s", got)
		}
	}
	if r.holding() != 0 {
		t.Fatal("held an alert with no phone to fall back to")
	}
	// An agent from before kinds told no app, so nobody was shown its note.
	if got := r.operator(older); !strings.Contains(got, "nobody to notify") {
		t.Fatalf("an older agent with someone in an app: %s", got)
	}
	// At the computer but not in Outpost: the desktop app shows a steer notice, and only that.
	if code, _ := r.h.do("PUT", "/api/v1/presence", "web:alice", leaseNotices(leaseClient, "desktop", "nearby")); code != 204 {
		t.Fatal(code)
	}
	if got := r.operator(steer); !accepted(got) {
		t.Fatalf("someone at the computer: %s", got)
	}
	if got := r.operator(info); !strings.Contains(got, "nobody to notify") {
		t.Fatalf("an info alert with nobody in an app: %s", got)
	}
}

// atComputer puts alice at a computer where the desktop app is open but not in use (nearby),
// in the app (active), or away from it.
func (r *alertRig) atComputer(state string) {
	r.t.Helper()
	if code, _ := r.h.do("PUT", "/api/v1/presence", "web:alice", leaseNotices(leaseClient, "desktop", state)); code != 204 {
		r.t.Fatal(code)
	}
}

// Nobody is in Outpost, but someone is at a computer where the desktop app notifies. A request
// waits for them to open the notification, longer than it waits for an app in use.
func TestSomeoneAtTheComputer(t *testing.T) {
	tune(t, &holdFor, time.Minute)
	tune(t, &nearbyFor, 500*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.atComputer("nearby")
	// Nobody opened it: the phone has it after the wait.
	began := time.Now()
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.quiet(250*time.Millisecond, "while the notification is up")
	r.pushed("nobody opened the notification")
	if waited := time.Since(began); waited < nearbyFor {
		t.Fatalf("alerted after %s", waited)
	}
	// They click it: the window comes forward, the session opens, and the app says so.
	r.alert(wire.AttentionQuestion, alertSession, "req_11111111111111111111111111111111")
	r.atComputer("active")
	r.seen("web:alice", alertSession, "req_11111111111111111111111111111111")
	r.quiet(2*nearbyFor, "they opened the notification")
	// Coming to the app without opening that session is not seeing it.
	r.atComputer("nearby")
	r.alert(wire.AttentionApproval, otherSession, "req_22222222222222222222222222222222")
	r.atComputer("active")
	r.pushed("in the app, but never at that session")
	// Word that it was seen from an app nobody is in counts for nothing.
	r.atComputer("nearby")
	r.alert(wire.AttentionApproval, alertSession, "req_33333333333333333333333333333333")
	r.seen("web:alice", alertSession, "req_33333333333333333333333333333333")
	r.pushed("seen by an app nobody is using")
	// Nothing shows a session that finished or failed there, so those do not wait.
	r.alert(wire.AttentionFailed, alertSession, "")
	if r.holding() != 0 {
		t.Fatal("a failed session waited for a notification that is never shown")
	}
	r.pushed("a failed session with nobody in an app")
}

// A browser tab cannot be nearby, and a desktop app from before it told what it showed is not
// waited for.
func TestNearbyThatHoldsNothing(t *testing.T) {
	tune(t, &nearbyFor, time.Minute)
	r := newAlertRig(t, &MemoryStore{})
	if code, _ := r.h.do("PUT", "/api/v1/presence", "web:alice", leaseNotices(leaseClient, "web", "nearby")); code != 400 {
		t.Fatalf("a browser said nearby: %d", code)
	}
	if code, _ := r.h.do("PUT", "/api/v1/presence", "web:alice", lease(leaseClient, "desktop", "nearby")); code != 204 {
		t.Fatal(code)
	}
	r.alert(wire.AttentionApproval, alertSession, alertRequest)
	r.pushed("a desktop app that does not say what it shows")
	if r.holding() != 0 {
		t.Fatal("held for a client that never says seen")
	}
}

// A note that needs the person waits for the desktop notification the same way. One that only
// informs has nowhere to show outside an app, and goes to the phone.
func TestAnOperatorAlertAtTheComputer(t *testing.T) {
	tune(t, &holdFor, time.Minute)
	tune(t, &nearbyFor, 400*time.Millisecond)
	r := newAlertRig(t, &MemoryStore{})
	r.s.LocalMCP = true
	r.atComputer("nearby")
	steer := fmt.Sprintf(`{"sessionId":%q,"message":"Blocked: which branch?","kind":"steer"}`, alertSession)
	if got := r.operator(steer); !accepted(got) {
		t.Fatal(got)
	}
	r.quiet(200*time.Millisecond, "while the notification is up")
	if got := r.pushed("nobody opened it"); !strings.Contains(got, "Blocked: which branch?") {
		t.Fatalf("pushed %s", got)
	}
	if got := r.operator(steer); !accepted(got) {
		t.Fatal(got)
	}
	r.atComputer("active")
	r.seen("web:alice", alertSession, "")
	r.quiet(2*nearbyFor, "they opened it")
	r.atComputer("nearby")
	if got := r.operator(fmt.Sprintf(`{"sessionId":%q,"message":"Nightly job finished.","kind":"info"}`, alertSession)); !accepted(got) {
		t.Fatal(got)
	}
	if r.holding() != 0 {
		t.Fatal("an info note waited for a notification that is never shown")
	}
	r.pushed("an info note with nobody in an app")
	// From an agent that tells no app, nothing is shown on the computer either.
	if got := r.operator(fmt.Sprintf(`{"sessionId":%q,"message":"From an older agent."}`, alertSession)); !accepted(got) {
		t.Fatal(got)
	}
	if r.holding() != 0 {
		t.Fatal("a note no app was told of waited for one")
	}
	r.pushed("an older agent")
}
