package server

import (
	"context"
	"encoding/json"
	"errors"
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
//
// Seen is not answered. A request the person was shown is kept, in the store, until the
// machine says it needs nobody any more (host.lifecycle with attention "cleared"). If they
// leave Outpost first, or it stands unanswered for repushAfter, the phone is alerted after
// all, once. This needs an agent that reports cleared; for an older one, seen is the end of it.

var (
	// holdFor is how long an alert waits to be seen.
	holdFor = 10 * time.Second
	// nearbyFor is how long an alert waits when nobody is in an app but someone is at a
	// computer where the desktop app notifies: time to notice the notification and click it.
	nearbyFor = 20 * time.Second
	// seenKept is how long a "seen" is remembered when it arrives before its alert: the app
	// hears of a request over its own channel, which can be quicker than the machine's word
	// to the relay.
	seenKept = 30 * time.Second
	// maxHeld bounds what one process holds and remembers. Past it nothing more is held.
	maxHeld = 4096
	// repushAfter is how long a request the person saw may stand unanswered before the phone
	// is alerted even though they are still in an app.
	repushAfter = 15 * time.Minute
	// keptEvery is how often a process looks for kept alerts whose owner has left.
	keptEvery = 5 * time.Second
)

// KeptAlert is a request the person was shown in an app and has not answered.
type KeptAlert struct {
	Owner, Host, Session, Request string
	// Attention is "approval" or "question".
	Attention string
}

// sameRequest reports whether both name one request, whatever each says it needs.
func (k KeptAlert) sameRequest(o KeptAlert) bool {
	return k.Owner == o.Owner && k.Host == o.Host && k.Session == o.Session && k.Request == o.Request
}

// DueAlert is a kept alert that should now go to the phone. Late: it stood unanswered too
// long; otherwise its owner left.
type DueAlert struct {
	KeptAlert
	Late bool
}

// How a held alert ended, for the counter outpost.relay.alerts.held.
const (
	heldSeen = iota
	heldUnseen
	heldFlushed
	heldAnswered
	heldOutcomes
)

var heldOutcomeNames = [heldOutcomes]string{"seen", "unseen", "flushed", "answered"}

// How a kept alert ended, for the counter outpost.relay.alerts.kept.
const (
	keptAnswered = iota
	keptLeft
	keptLate
	keptOutcomes
)

var keptOutcomeNames = [keptOutcomes]string{"answered", "left", "late"}

// alertKey names one alert: the request, or the session when the alert names no request.
type alertKey struct{ owner, host, session, request string }

type heldAlert struct {
	alert pushAlert
	timer *time.Timer
	// keep: once seen, it is kept until the machine says it was answered.
	keep bool
}

type alertHolds struct {
	mu   sync.Mutex
	held map[alertKey]*heldAlert
	// seen are the alerts said to be seen before they arrived, and until when that is believed.
	seen map[alertKey]time.Time
	// sent are the requests whose alert went to the phone a moment ago, and until when a
	// second alert about the same request is one too many.
	sent map[alertKey]time.Time
	// answered are the requests the machine took back a moment ago, and until when that is
	// remembered: a seen alert still on its way into the store must not outlive its answer.
	answered map[alertKey]time.Time
	// closed: the process is stopping, and holds nothing more.
	closed bool
}

// steer reports whether the alert asks the person for a decision.
func steer(a pushAlert) bool {
	return a.attention == wire.AttentionApproval || a.attention == wire.AttentionQuestion
}

// hold keeps a for an app to say it was seen, and alerts the phones of owner if none does in
// time. It reports false when it cannot hold it, and the caller must send it now. With keep,
// the machine reports when the request is answered, so a seen alert is kept until then.
func (s *Server) hold(owner string, a pushAlert, keep bool, wait time.Duration) bool {
	if a.hostID == "" || a.sessionID == nil {
		// Nothing an app could name it by.
		return false
	}
	key := alertKey{owner, a.hostID, *a.sessionID, wire.Val(a.requestID, "")}
	// Only a request can be reported answered.
	keep = keep && a.requestID != nil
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
			if keep {
				go s.keep(owner, a)
			}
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
	held := &heldAlert{alert: a, keep: keep}
	held.timer = time.AfterFunc(wait, func() { s.unseen(key, held) })
	h.held[key] = held
	return true
}

// repeated reports whether the phone was alerted about this same request a moment ago, and
// notes that it is being alerted now. An agent that calls notify_operator while its question
// is pending would otherwise buzz the phone twice. Only an alert that names a request can
// repeat: two messages from one session are two things to say.
func (s *Server) repeated(owner string, a pushAlert) bool {
	if a.hostID == "" || a.sessionID == nil || a.requestID == nil {
		return false
	}
	key := alertKey{owner, a.hostID, *a.sessionID, *a.requestID}
	h := &s.holds
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	for k, until := range h.sent {
		if !until.After(now) {
			delete(h.sent, k)
		}
	}
	if _, ok := h.sent[key]; ok {
		return true
	}
	if len(h.sent) < maxHeld {
		if h.sent == nil {
			h.sent = map[alertKey]time.Time{}
		}
		h.sent[key] = now.Add(holdFor)
	}
	return false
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
			if held.keep {
				go s.keep(owner, held.alert)
			}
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

// keep remembers a request the person was shown, until the machine says it was answered. If
// the store cannot take it, the phone is alerted now: otherwise nothing would, should they
// walk away from it.
func (s *Server) keep(owner string, a pushAlert) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	k := KeptAlert{Owner: owner, Host: a.hostID, Session: *a.sessionID, Request: *a.requestID, Attention: string(a.attention)}
	err := s.Devices.KeepAlert(ctx, k)
	if err != nil && !errors.Is(err, errAccountDeleted) {
		s.logf("keeping a seen alert: %v", err)
		s.sendPush(ctx, owner, a, nil)
		return
	}
	// Answered while it was being written: cleared found nothing to forget.
	h := &s.holds
	h.mu.Lock()
	until, gone := h.answered[alertKey{k.Owner, k.Host, k.Session, k.Request}]
	h.mu.Unlock()
	if gone && until.After(time.Now()) {
		if _, err := s.Devices.ClearAlert(ctx, k); err != nil {
			s.logf("forgetting an answered alert: %v", err)
		}
	}
}

// cleared takes back the alert for a request the machine says needs nobody any more: one
// still waiting to be seen is dropped, and one that was seen is forgotten.
func (s *Server) cleared(owner, host, session, request string) {
	h := &s.holds
	h.mu.Lock()
	key := alertKey{owner, host, session, request}
	if held := h.held[key]; held != nil {
		held.timer.Stop()
		delete(h.held, key)
		s.stats.alertsHeld[heldAnswered].Add(1)
	}
	// Word that it was seen may still be on its way; there is nothing left for it to answer.
	delete(h.seen, key)
	now := time.Now()
	for k, until := range h.answered {
		if !until.After(now) {
			delete(h.answered, k)
		}
	}
	if len(h.answered) < maxHeld {
		if h.answered == nil {
			h.answered = map[alertKey]time.Time{}
		}
		h.answered[key] = now.Add(seenKept)
	}
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Wherever it was seen: the machine's socket may have been at another process then.
	if was, err := s.Devices.ClearAlert(ctx, KeptAlert{Owner: owner, Host: host, Session: session, Request: request}); err != nil {
		s.logf("forgetting an answered alert: %v", err)
	} else if was {
		s.stats.alertsKept[keptAnswered].Add(1)
	}
}

// pushDue alerts the phones for kept requests whose owner has left Outpost, or that have
// stood unanswered too long. Every process looks; the store hands each alert to one.
func (s *Server) pushDue(ctx context.Context) {
	if !s.applePushOn() {
		return
	}
	due, err := s.Devices.DueAlerts(ctx, repushAfter)
	if err != nil {
		s.logf("looking for alerts that are due: %v", err)
		return
	}
	for _, d := range due {
		kind := wire.Attention(d.Attention)
		if alertText[kind] == "" {
			continue
		}
		if d.Late {
			s.stats.alertsKept[keptLate].Add(1)
		} else {
			s.stats.alertsKept[keptLeft].Add(1)
		}
		s.sendPush(ctx, d.Owner, pushAlert{text: alertText[kind], attention: kind, hostID: d.Host, sessionID: &d.Session, requestID: &d.Request}, nil)
	}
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
	if active, err := s.Devices.LeaseHeld(r.Context(), owner, PresenceActive); err != nil || !active.Held {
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
