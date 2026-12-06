package main

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// What the app tells its page as it happens: that the window showed, hid, or gained or lost
// the keyboard, and that a notification was clicked. The page holds GET /desktop/events open
// and reads one JSON object a line (web/src/desktop.ts).
//
// Not Wails' ExecJS: it holds scripts back until Wails' own runtime has loaded in the page,
// and this page is the web client from the loopback server, which never loads it. Nothing
// sent that way would arrive.

// event is one line of the stream: exactly one field is set.
type event struct {
	// Window is the window's state now.
	Window *windowState `json:"window,omitempty"`
	// Open is a path of the client to go to: the notification for it was clicked.
	Open string `json:"open,omitempty"`
}

// openKept is how long a click waits for a page that is not listening at that moment (it is
// loading, or its stream is between connections).
const openKept = 10 * time.Second

// hub passes events to every page listening. A page that is not keeping up misses window
// events, which the next one supersedes; it asks again on its own timer besides.
type hub struct {
	mu   sync.Mutex
	subs map[chan event]struct{}
	// open is the last click nobody was there to hear, and when.
	open   string
	openAt time.Time
}

func newHub() *hub { return &hub{subs: map[chan event]struct{}{}} }

func (h *hub) publish(e event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.Open != "" && len(h.subs) == 0 {
		h.open, h.openAt = e.Open, time.Now()
		return
	}
	for ch := range h.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// subscribe returns the events from now on, a click that was waiting for a listener, and how
// to stop.
func (h *hub) subscribe() (events <-chan event, waiting string, stop func()) {
	ch := make(chan event, 16)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subs[ch] = struct{}{}
	if h.open != "" && time.Since(h.openAt) < openKept {
		waiting = h.open
	}
	h.open = ""
	return ch, waiting, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs, ch)
	}
}

// keepAlive is how often an idle stream is written to, so a dead one is noticed.
var keepAlive = 20 * time.Second

// events streams the app's events to the page until it goes away. The first line is the
// window's state, so a page that connects late starts from the truth.
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is not supported", http.StatusInternalServerError)
		return
	}
	ch, waiting, stop := s.hub.subscribe()
	defer stop()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	enc := json.NewEncoder(w)
	send := func(e event) bool {
		if enc.Encode(e) != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	now := s.shell.Window()
	if !send(event{Window: &now}) || (waiting != "" && !send(event{Open: waiting})) {
		return
	}
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case e := <-ch:
			if !send(e) {
				return
			}
		case <-tick.C:
			// An empty line: the page skips it.
			if _, err := w.Write([]byte("\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
