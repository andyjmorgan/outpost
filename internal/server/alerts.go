package server

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Waiting for an app to say the person saw an alert.
//
// An active lease (presence.go) says someone is using an app, not that they saw this request:
// the app's channel to the machine may be broken, or the tab may have hung. So a request that
// needs a decision is held for a short time, and the app that showed it says so
// (POST /api/v1/alerts/seen). Seen: the phone is left alone. Not seen in time: the phone is
// alerted. Whenever it is unclear, the phone is alerted: twice is better than not at all.
//
// Only requests that need a decision are held (an approval, a question). A session that
// finished or failed is not worth a phone alert while someone is in an app, seen or not.
//
// Held alerts live in the process that holds the machine's socket, and die with it. A process
// that stops in an orderly way sends what it holds first (Close).

var (
	// holdFor is how long an alert waits to be seen.
	holdFor = 10 * time.Second
	// seenKept is how long a "seen" is remembered when it arrives before its alert: the app
	// hears of a request over its own channel, which can be quicker than the machine's word
	// to the relay.
	seenKept = 30 * time.Second
	// maxHeld bounds what one process holds and remembers. Past it nothing more is held.
	maxHeld = 4096
)

// How a held alert ended, for the counter outpost.relay.alerts.held.
const (
	heldSeen = iota
	heldUnseen
	heldFlushed
	heldOutcomes
)

var heldOutcomeNames = [heldOutcomes]string{"seen", "unseen", "flushed"}

// alertKey names one alert: the request, or the session when the alert names no request.
type alertKey struct{ owner, host, session, request string }

type heldAlert struct {
	alert pushAlert
	timer *time.Timer
}

type alertHolds struct {
	mu   sync.Mutex
	held map[alertKey]*heldAlert
	// seen are the alerts said to be seen before they arrived, and until when that is believed.
	seen map[alertKey]time.Time
	// closed: the process is stopping, and holds nothing more.
	closed bool
}

// steer reports whether the alert asks the person for a decision.
func steer(a pushAlert) bool {
	return a.attention == wire.AttentionApproval || a.attention == wire.AttentionQuestion
}

// hold keeps a for an app to say it was seen, and alerts the phones of owner if none does in
// time. It reports false when it cannot hold it, and the caller must send it now.
func (s *Server) hold(owner string, a pushAlert) bool {
	if a.hostID == "" || a.sessionID == nil {
		// Nothing an app could name it by.
		return false
	}
	key := alertKey{owner, a.hostID, *a.sessionID, wire.Val(a.requestID, "")}
	h := &s.holds
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	now := time.Now()
	for k, until := range h.seen {
		if !until.After(now) {
			delete(h.seen, k)
		}
	}
	// Seen already, by this request or by the session as a whole.
	for _, k := range []alertKey{key, {owner, a.hostID, *a.sessionID, ""}} {
		if _, ok := h.seen[k]; ok {
			delete(h.seen, k)
			s.stats.alertsHeld[heldSeen].Add(1)
			return true
		}
	}
	if _, ok := h.held[key]; ok {
		// The same request again: one alert is enough.
		return true
	}
	if len(h.held) >= maxHeld {
		return false
	}
	if h.held == nil {
		h.held = map[alertKey]*heldAlert{}
	}
	held := &heldAlert{alert: a}
	held.timer = time.AfterFunc(holdFor, func() { s.unseen(key, held) })
	h.held[key] = held
	return true
}

// unseen sends a held alert nobody said they saw.
func (s *Server) unseen(key alertKey, held *heldAlert) {
	h := &s.holds
	h.mu.Lock()
	if h.held[key] != held {
		h.mu.Unlock()
		return
	}
	delete(h.held, key)
	h.mu.Unlock()
	s.stats.alertsHeld[heldUnseen].Add(1)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s.sendPush(ctx, key.owner, held.alert, nil)
}

// seen drops the alert an app showed the person. With no request it is every alert held for
// the session. An alert that has not arrived yet is dropped when it does.
func (s *Server) seen(owner, host, session, request string) {
	h := &s.holds
	h.mu.Lock()
	defer h.mu.Unlock()
	found := false
	for k, held := range h.held {
		if k.owner == owner && k.host == host && k.session == session && (request == "" || k.request == "" || k.request == request) {
			held.timer.Stop()
			delete(h.held, k)
			s.stats.alertsHeld[heldSeen].Add(1)
			found = true
		}
	}
	if found || h.closed || len(h.seen) >= maxHeld {
		return
	}
	if h.seen == nil {
		h.seen = map[alertKey]time.Time{}
	}
	h.seen[alertKey{owner, host, session, request}] = time.Now().Add(seenKept)
}

// flushHolds sends every held alert now and holds nothing more: the process is stopping, and
// an alert it kept would be lost with it.
func (s *Server) flushHolds() {
	h := &s.holds
	h.mu.Lock()
	h.closed = true
	held := h.held
	h.held, h.seen = nil, nil
	h.mu.Unlock()
	if len(held) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var sending sync.WaitGroup
	for key, a := range held {
		// One whose time is just up is sent here too: unseen will find it gone.
		a.timer.Stop()
		s.stats.alertsHeld[heldFlushed].Add(1)
		sending.Go(func() { s.sendPush(ctx, key.owner, a.alert, nil) })
	}
	sending.Wait()
}

// alertSeen takes an app's word that it showed the person an alert, so the phone is left alone.
//
//	POST /api/v1/alerts/seen {"host", "session", "request"?}
//
// It counts only while one of the account's clients holds an active lease: an app nobody is
// using has shown nobody anything. The answer is the same either way, and whether or not such
// an alert was held: the app has nothing to do about it.
func (s *Server) alertSeen(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	if !jsonRequest(w, r) {
		return
	}
	var body struct {
		Host    string `json:"host"`
		Session string `json:"session"`
		Request string `json:"request"`
	}
	// Fields this server does not know are let through, as for a lease.
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body) != nil || !validDeviceID(body.Host) ||
		!wire.IsOpaqueSessionID(body.Session) || (body.Request != "" && !wire.IsOpaqueRequestID(body.Request)) {
		http.Error(w, "invalid alert", http.StatusBadRequest)
		return
	}
	if active, _, err := s.Devices.LeaseHeld(r.Context(), owner, PresenceActive); err != nil || !active {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.mu.Lock()
	h := s.hosts[body.Host]
	s.mu.Unlock()
	if h != nil && h.owner == owner {
		s.seen(owner, body.Host, body.Session, body.Request)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// The machine's socket, and so the alert, is at another process. If word does not reach
	// it, the phone is alerted.
	if err := s.Devices.Tell(r.Context(), Event{Kind: EventSeen, Owner: owner, ID: body.Host, Session: body.Session, Request: body.Request}); err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
