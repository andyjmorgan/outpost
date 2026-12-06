package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// desktopHeader is what the app's window sends: the header a page elsewhere cannot set, and the
// launch key no other program has.
var desktopHeader = map[string]string{"X-Outpost-Desktop": "1", "Content-Type": "application/json", "Cookie": keyCookie + "=" + testKey}

// The window's state, the events and the notifications are for the app's own window. Another
// program on the computer can send the header, but not the launch key.
func TestTheWindowsPathsNeedTheLaunchKey(t *testing.T) {
	s, sh, _ := newTest(t)
	const note = `{"id":"a","title":"Hello","body":"","path":"/"}`
	for name, headers := range map[string]map[string]string{
		"no key":      {"X-Outpost-Desktop": "1", "Content-Type": "application/json"},
		"another key": {"X-Outpost-Desktop": "1", "Content-Type": "application/json", "Cookie": keyCookie + "=" + strings.Repeat("0", len(testKey))},
		"no header":   {"Content-Type": "application/json", "Cookie": keyCookie + "=" + testKey},
		"another origin": {"X-Outpost-Desktop": "1", "Content-Type": "application/json", "Cookie": keyCookie + "=" + testKey,
			"Origin": "https://evil.example"},
	} {
		for _, req := range []struct{ method, target, body string }{
			{"GET", "/desktop/window", ""},
			{"GET", "/desktop/events", ""},
			{"POST", "/desktop/notifications", ""},
			{"POST", "/desktop/notify", note},
			{"DELETE", "/desktop/notify?id=a", ""},
		} {
			if w := do(s, req.method, req.target, strings.NewReader(req.body), headers); w.Code != 403 {
				t.Errorf("%s %s with %s: %d", req.method, req.target, name, w.Code)
			}
		}
	}
	if sh.asked != 0 || len(sh.notices) != 0 || len(sh.withdrawn) != 0 {
		t.Fatalf("reached the system: asked %d, shown %v, withdrawn %v", sh.asked, sh.notices, sh.withdrawn)
	}
	// The cookie the window gets at the start covers them: it is for everything under /desktop/.
	enter := do(s, "GET", strings.TrimPrefix(s.entryURL(), testOrigin), nil, nil).Result().Cookies()
	if len(enter) != 1 || enter[0].Path != "/desktop/" {
		t.Fatalf("cookies %v", enter)
	}
	with := map[string]string{"X-Outpost-Desktop": "1", "Origin": testOrigin, "Cookie": enter[0].Name + "=" + enter[0].Value}
	if w := do(s, "GET", "/desktop/window", nil, with); w.Code != 200 {
		t.Fatalf("window with the cookie: %d", w.Code)
	}
	if w := do(s, "POST", "/desktop/notify", strings.NewReader(note), with); w.Code != 204 || len(sh.notices) != 1 {
		t.Fatalf("notify with the cookie: %d %v", w.Code, sh.notices)
	}
}

func TestWindowState(t *testing.T) {
	s, sh, _ := newTest(t)
	idle := 12
	sh.window = windowState{Visible: true, Focused: true, IdleSeconds: &idle, Notifications: true}
	// Without the app's header a page elsewhere cannot ask, as for every /desktop/ path.
	if w := do(s, "GET", "/desktop/window", nil, nil); w.Code != 403 {
		t.Fatalf("without the header: %d", w.Code)
	}
	w := do(s, "GET", "/desktop/window", nil, desktopHeader)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"visible":true,"focused":true,"idleSeconds":12,"locked":false,"notifications":true}` {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("the window's state may be cached")
	}
	// Where the system cannot say how long since the last input, the page is not told a number.
	sh.window = windowState{Locked: true}
	if w := do(s, "GET", "/desktop/window", nil, desktopHeader); strings.TrimSpace(w.Body.String()) != `{"visible":false,"focused":false,"locked":true,"notifications":false}` {
		t.Fatal(w.Body.String())
	}
	if w := do(s, "POST", "/desktop/window", nil, desktopHeader); w.Code != 405 {
		t.Fatalf("POST: %d", w.Code)
	}
}

func TestInputStateBecomesWindowState(t *testing.T) {
	// A window cannot have the keyboard while it is hidden, whatever the toolkit says.
	st := inputState{Idle: 90500 * time.Millisecond, Known: true}.state(false, true, true)
	if st.Visible || st.Focused || st.IdleSeconds == nil || *st.IdleSeconds != 90 || !st.Notifications {
		t.Fatalf("%+v", st)
	}
	if st := (inputState{Locked: true}).state(true, true, false); st.IdleSeconds != nil || !st.Locked || !st.Focused {
		t.Fatalf("%+v", st)
	}
}

func TestNotify(t *testing.T) {
	s, sh, _ := newTest(t)
	const ok = `{"id":"box/ses_1/req_1","title":"Fix the login page","body":"Needs you · studio","path":"/machines/box/sessions/ses_1"}`
	if w := do(s, "POST", "/desktop/notify", strings.NewReader(ok), nil); w.Code != 403 {
		t.Fatalf("without the header: %d", w.Code)
	}
	if w := do(s, "POST", "/desktop/notify", strings.NewReader(ok), desktopHeader); w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if len(sh.notices) != 1 || sh.notices[0] != (notice{ID: "box/ses_1/req_1", Title: "Fix the login page", Body: "Needs you · studio", Path: "/machines/box/sessions/ses_1"}) {
		t.Fatalf("%+v", sh.notices)
	}
	// A click must only ever lead into the client: never to another site, or a path the window
	// would read as one.
	for _, bad := range []string{
		`{`,
		`{"id":"","title":"t","path":"/x"}`,
		`{"id":"a","title":" ","path":"/x"}`,
		`{"id":"a","title":"t","path":"https://evil.example/"}`,
		`{"id":"a","title":"t","path":"//evil.example/"}`,
		`{"id":"a","title":"t","path":"/\\evil.example"}`,
		`{"id":"a","title":"t","path":"x"}`,
		`{"id":"a","title":"t\u0007","path":"/x"}`,
		`{"id":"a","title":"` + strings.Repeat("t", 201) + `","path":"/x"}`,
		`{"id":"a","title":"t","body":"` + strings.Repeat("b", 301) + `","path":"/x"}`,
	} {
		if w := do(s, "POST", "/desktop/notify", strings.NewReader(bad), desktopHeader); w.Code != 400 {
			t.Fatalf("%s: %d", bad, w.Code)
		}
	}
	if len(sh.notices) != 1 {
		t.Fatalf("a refused notification was shown: %+v", sh.notices)
	}
	// The system says no: the page is told, so it does not count the notification as shown.
	sh.notifyFail = errNoNotifications
	if w := do(s, "POST", "/desktop/notify", strings.NewReader(ok), desktopHeader); w.Code != 403 {
		t.Fatalf("not allowed: %d", w.Code)
	}
	sh.notifyFail = errors.New("the notification daemon is gone")
	if w := do(s, "POST", "/desktop/notify", strings.NewReader(ok), desktopHeader); w.Code != 500 {
		t.Fatalf("failed: %d", w.Code)
	}
	// Answered elsewhere: it is taken back.
	if w := do(s, "DELETE", "/desktop/notify?id=box%2Fses_1%2Freq_1", nil, desktopHeader); w.Code != 204 || len(sh.withdrawn) != 1 || sh.withdrawn[0] != "box/ses_1/req_1" {
		t.Fatalf("withdraw: %d %v", w.Code, sh.withdrawn)
	}
	if w := do(s, "DELETE", "/desktop/notify", nil, desktopHeader); w.Code != 400 {
		t.Fatalf("withdraw without an id: %d", w.Code)
	}
	if w := do(s, "GET", "/desktop/notify", nil, desktopHeader); w.Code != 405 {
		t.Fatalf("GET: %d", w.Code)
	}
}

func TestAskingToNotify(t *testing.T) {
	s, sh, _ := newTest(t)
	if w := do(s, "POST", "/desktop/notifications", nil, desktopHeader); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"allowed":false}` {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	sh.allowed = true
	if w := do(s, "POST", "/desktop/notifications", nil, desktopHeader); strings.TrimSpace(w.Body.String()) != `{"allowed":true}` || sh.asked != 2 {
		t.Fatalf("%s, asked %d", w.Body.String(), sh.asked)
	}
	if w := do(s, "GET", "/desktop/notifications", nil, desktopHeader); w.Code != 405 {
		t.Fatalf("GET: %d", w.Code)
	}
}

func TestLocalPath(t *testing.T) {
	for _, ok := range []string{"/", "/machines/a/sessions/b", "/agents/a/b?x=1"} {
		if !localPath(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "x", "//evil.example", "https://evil.example/", "/a\\b", "/a\nb", "/" + strings.Repeat("a", 512)} {
		if localPath(bad) {
			t.Errorf("%q allowed", bad)
		}
	}
}

// readEvents collects the stream's lines as they come.
func readEvents(t *testing.T, s *server, headers map[string]string) (<-chan event, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = "127.0.0.1:47615"
		s.ServeHTTP(w, r)
	}))
	req, _ := http.NewRequest("GET", srv.URL+"/desktop/events", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		t.Fatalf("events: %d", res.StatusCode)
	}
	out := make(chan event, 16)
	go func() {
		defer close(out)
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if len(sc.Bytes()) == 0 {
				out <- event{} // a keep-alive
				continue
			}
			var e event
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				out <- e
			}
		}
	}()
	return out, func() { res.Body.Close(); srv.Close() }
}

func next(t *testing.T, events <-chan event) event {
	t.Helper()
	select {
	case e, ok := <-events:
		if !ok {
			t.Fatal("the stream ended")
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return event{}
	}
}

func TestEventsReachThePage(t *testing.T) {
	s, sh, _ := newTest(t)
	if w := do(s, "GET", "/desktop/events", nil, nil); w.Code != 403 {
		t.Fatalf("without the header: %d", w.Code)
	}
	sh.window = windowState{Visible: true, Focused: true}
	events, stop := readEvents(t, s, desktopHeader)
	defer stop()
	// A page that connects starts from the window as it is.
	if e := next(t, events); e.Window == nil || !e.Window.Visible || !e.Window.Focused {
		t.Fatalf("first event: %+v", e)
	}
	s.hub.publish(event{Window: &windowState{}})
	if e := next(t, events); e.Window == nil || e.Window.Visible {
		t.Fatalf("hidden: %+v", e)
	}
	s.hub.publish(event{Open: "/machines/box/sessions/ses_1"})
	if e := next(t, events); e.Open != "/machines/box/sessions/ses_1" {
		t.Fatalf("open: %+v", e)
	}
}

func TestAClickWaitsForAPageThatIsNotListening(t *testing.T) {
	s, _, _ := newTest(t)
	// Clicked while the page was loading: the next page to listen hears it, once.
	s.hub.publish(event{Open: "/machines/box/sessions/ses_1"})
	// A window change with nobody listening is not kept: the first line says where it stands.
	s.hub.publish(event{Window: &windowState{Visible: true}})
	events, stop := readEvents(t, s, desktopHeader)
	if e := next(t, events); e.Window == nil {
		t.Fatalf("first event: %+v", e)
	}
	if e := next(t, events); e.Open != "/machines/box/sessions/ses_1" {
		t.Fatalf("the waiting click: %+v", e)
	}
	stop()
	again, stop := readEvents(t, s, desktopHeader)
	defer stop()
	next(t, again)
	s.hub.publish(event{Window: &windowState{}})
	if e := next(t, again); e.Open != "" || e.Window == nil {
		t.Fatalf("the click was heard twice: %+v", e)
	}
}

func TestAnIdleStreamIsKeptAlive(t *testing.T) {
	old := keepAlive
	keepAlive = 20 * time.Millisecond
	t.Cleanup(func() { keepAlive = old })
	s, _, _ := newTest(t)
	events, stop := readEvents(t, s, desktopHeader)
	defer stop()
	next(t, events)
	if e := next(t, events); e.Window != nil || e.Open != "" {
		t.Fatalf("expected an empty line, got %+v", e)
	}
}

// The system's own answer, where this test runs: whatever it is, asking must not fail or hang.
func TestReadInputAnswers(t *testing.T) {
	done := make(chan inputState, 1)
	go func() { done <- readInput() }()
	select {
	case in := <-done:
		t.Logf("idle %v (known %v), locked %v", in.Idle, in.Known, in.Locked)
		if in.Known && in.Idle < 0 {
			t.Fatalf("negative idle time: %v", in.Idle)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("reading the system's idle time hung")
	}
}
