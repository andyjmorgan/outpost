package server

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func (s *Server) applePushOn() bool { return s.APNS != nil && s.Features.On(FeatureAPNS) }

func (s *Server) pushInstallation(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut && !s.applePushOn() {
		http.NotFound(w, r)
		return
	}
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	id := strings.ToLower(r.PathValue("id"))
	if !uuidPattern.MatchString(id) {
		http.Error(w, "installation ID must be a UUID", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodDelete {
		if err := s.Devices.unregisterPush(ctx, owner, id); err != nil {
			http.Error(w, "storage error", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !jsonRequest(w, r) {
		return
	}
	var body struct {
		Token       string   `json:"token"`
		Environment string   `json:"environment"`
		Kinds       []string `json:"kinds"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF ||
		(body.Environment != "sandbox" && body.Environment != "production") ||
		body.Token == "" || len(body.Token) > 1024 {
		http.Error(w, "invalid push registration", http.StatusBadRequest)
		return
	}
	if _, err := hex.DecodeString(body.Token); err != nil {
		http.Error(w, "token must be hexadecimal", http.StatusBadRequest)
		return
	}
	if body.Kinds == nil {
		body.Kinds = []string{"approval", "question", "failed"}
	}
	if len(body.Kinds) == 0 || len(body.Kinds) > len(alertText) {
		http.Error(w, "choose at least one notification kind", http.StatusBadRequest)
		return
	}
	seen := map[string]bool{}
	for _, k := range body.Kinds {
		if _, ok := alertText[wire.Attention(k)]; !ok || seen[k] {
			http.Error(w, "invalid notification kinds", http.StatusBadRequest)
			return
		}
		seen[k] = true
	}
	err := s.Devices.registerPush(ctx, pushRegistration{Owner: owner, Installation: id, Topic: s.APNS.topic,
		Environment: body.Environment, Token: strings.ToLower(body.Token), Kinds: body.Kinds, RegisteredAt: time.Now().UTC()})
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) pushEnabled(h *hostConn) bool {
	if !s.applePushOn() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ok, err := s.Devices.hasPush(ctx, h.owner, s.APNS.topic)
	return ok && err == nil
}

// agentPushIdentity reports whether owner wants the sender's name and icon on a phone alert.
func (s *Server) agentPushIdentity(owner string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.featureFor(ctx, owner, FeatureAgentPushIdentity)
}

// What to do with an alert.
type pushRoute int

const (
	// pushNo: someone is using an app and sees it there, or the machine's connection is not
	// the current one.
	pushNo pushRoute = iota
	// pushNow: alert the phone.
	pushNow
	// pushHold: someone is using an app; wait for it to say they saw this (alerts.go).
	pushHold
	// pushHoldNearby: nobody is using an app, but someone is at a computer where the desktop
	// app shows a system notification; wait, longer, for them to open it.
	pushHoldNearby
)

// A person using an app sees lifecycle events there, so the phone is left alone. Explicit
// operator alerts always go to the phone.
//
// Someone is using an app when a client of the account holds an active lease (presence.go).
// Until FeaturePresenceOnly an app's open socket counts too. The socket may be to a machine
// held by another process, so when none is open here the store is asked whether any process
// vouches for one.
//
// A lease says someone is there, not that they saw this alert. A request that needs a decision
// is therefore held until an app says it was seen, when every client in use is one that says
// (Lease.Seen). A socket, or a lease from a client that does not say, is taken at its word as
// before: someone is using that app, and it holds the alert back.
func (s *Server) routePush(host *hostConn, alert pushAlert) pushRoute {
	s.mu.Lock()
	current := s.hosts[host.id] == host
	var mine []*hostConn
	for _, h := range s.hosts {
		if h.owner == host.owner {
			mine = append(mine, h)
		}
	}
	s.mu.Unlock()
	if !current {
		return pushNo
	}
	if alert.attention == "" {
		return pushNow
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Until leases decide alone, an app's open socket counts as someone using it, here or at
	// another process.
	if !s.Features.On(FeaturePresenceOnly) {
		for _, h := range mine {
			if h.hasApp() {
				return pushNo
			}
		}
		// When the store cannot say, send: an extra notification is better than a missed one.
		present, err := s.Devices.Present(ctx, host.owner)
		if err != nil {
			return pushNow
		}
		if present {
			return pushNo
		}
	}
	active, err := s.Devices.LeaseHeld(ctx, host.owner, PresenceActive)
	switch {
	case err != nil:
		return pushNow
	case !active.Held:
		// At the computer, not in Outpost: the desktop app raises a system notification for a
		// request that needs a decision. Anything else has nowhere to show, and goes now.
		if nearby, err := s.Devices.LeaseHeld(ctx, host.owner, PresenceNearby); steer(alert) && err == nil && nearby.Held && nearby.Seen {
			return pushHoldNearby
		}
		return pushNow
	// A client in use that does not say what it shows is taken at its word, as a socket is.
	case steer(alert) && active.Seen:
		return pushHold
	}
	return pushNo
}

func (s *Server) queuePush(h *hostConn, msg *wire.Message) {
	if msg.IsRequest() || h.push == nil || !h.pushEnabled {
		return
	}
	var p wire.HostLifecycleParams
	dec := json.NewDecoder(bytes.NewReader(msg.Params))
	dec.DisallowUnknownFields()
	if len(msg.Params) > 512 || dec.Decode(&p) != nil || p.V != 1 {
		return
	}
	// A request that needs nobody any more. It shares the number of the change that ended it,
	// which may be the next request's, so it is not ordered by it; taking an alert back twice
	// does nothing.
	if p.Attention == wire.AttentionCleared {
		if p.SessionID != nil && p.RequestID != nil && wire.IsOpaqueSessionID(*p.SessionID) && wire.IsOpaqueRequestID(*p.RequestID) {
			s.cleared(h.owner, h.id, *p.SessionID, *p.RequestID)
		}
		return
	}
	if p.Seq <= h.lastPushSeq || alertText[p.Attention] == "" || (p.SessionID != nil && !wire.IsOpaqueSessionID(*p.SessionID)) {
		return
	}
	if p.RequestID != nil && (p.SessionID == nil || !wire.IsOpaqueRequestID(*p.RequestID) ||
		(p.Attention != wire.AttentionApproval && p.Attention != wire.AttentionQuestion)) {
		return
	}
	if _, err := time.Parse(time.RFC3339Nano, p.At); err != nil {
		return
	}
	h.lastPushSeq = p.Seq
	alert := pushAlert{text: alertText[p.Attention], attention: p.Attention, sessionID: p.SessionID, requestID: p.RequestID}
	if p.SessionID != nil {
		alert.hostID = h.id
	}
	switch s.routePush(h, alert) {
	case pushNo:
		return
	case pushHold:
		if s.hold(h.owner, alert, h.clears(), holdFor) {
			return
		}
	case pushHoldNearby:
		if s.hold(h.owner, alert, h.clears(), nearbyFor) {
			return
		}
	}
	if s.repeated(h.owner, alert) {
		return
	}
	select {
	case h.push <- alert:
	default:
		s.logf("push queue full")
	}
}

// notifyOperator takes an alert a session's agent raised itself (the notify_operator tool).
//
// The machine sends the same notice to the owner's clients over their own channels
// (operator.notice). While a client that shows notices is in use, the phone is left alone: a
// steer alert waits to be seen there, as a request does, and an info alert is left to the app.
// Otherwise the phone is alerted. The call fails only when there is neither a phone nor an app
// to show it.
func (s *Server) notifyOperator(h *hostConn, msg *wire.Message) {
	if !msg.IsRequest() {
		return
	}
	var p wire.HostNotifyOperatorParams
	if len(msg.Params) != 0 {
		dec := json.NewDecoder(bytes.NewReader(msg.Params))
		dec.DisallowUnknownFields()
		if len(msg.Params) > 4096 || dec.Decode(&p) != nil || (p.SessionID != nil && !wire.IsOpaqueSessionID(*p.SessionID)) ||
			(p.Message != nil && p.SessionID == nil) || (p.RequestID != nil &&
			(p.SessionID == nil || p.Message != nil || !wire.IsOpaqueRequestID(*p.RequestID))) ||
			(p.Kind != nil && *p.Kind != wire.NoticeKindSteer && *p.Kind != wire.NoticeKindInfo) ||
			(p.Reason != nil && (*p.Reason != wire.NoticeReasonReminder || p.SessionID == nil || p.Message != nil || p.RequestID != nil)) ||
			(p.AgentName != nil && p.SessionID == nil) {
			h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "invalid operator notification")))
			return
		}
		if err := wire.ValidatePushMessage(p.Message); err != nil {
			h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "%s", err)))
			return
		}
		if err := wire.ValidatePushAgent(p.AgentName, p.AgentIconURL); err != nil {
			h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "%s", err)))
			return
		}
	}
	if !s.LocalMCP {
		h.reply(wire.NewError(msg.ID, wire.Errorf(403, "operator notifications are disabled on this relay")))
		return
	}
	// Left out, it is steer: an older agent is never quietly made less urgent. Such an agent
	// tells no app about the note either, so no app can be counted on to show it.
	info := p.Kind != nil && *p.Kind == wire.NoticeKindInfo
	told := p.Kind != nil
	alert := pushAlert{text: wire.Val(p.Message, "Your Outpost agent needs your attention."), sessionID: p.SessionID, requestID: p.RequestID}
	if p.Reason != nil {
		alert.text, alert.reason = "", *p.Reason
	}
	if p.SessionID != nil {
		alert.hostID = h.id
	}
	// The sender goes on the push only while the owner wants it: an agent may still send it
	// for a moment after they turn the switch off.
	if p.AgentName != nil && s.agentPushIdentity(h.owner) {
		alert.agentName, alert.agentIcon = *p.AgentName, wire.Val(p.AgentIconURL, "")
	}
	if s.routePush(h, alert) == pushNo {
		h.reply(wire.NewError(msg.ID, wire.Errorf(403, "host connection is no longer current")))
		return
	}
	done := func() {
		res, _ := wire.NewResult(msg.ID, wire.EmptyResult{})
		h.reply(res)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	phones := false
	if s.applePushOn() {
		var err error
		if phones, err = s.Devices.hasPush(ctx, h.owner, s.APNS.topic); err != nil {
			h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeAgentError, "could not load push registrations")))
			return
		}
	}
	// Whether someone is using an app that shows the notice. When the store cannot say, nobody is.
	active, activeErr := s.Devices.LeaseHeld(ctx, h.owner, PresenceActive)
	shown := told && activeErr == nil && active.Held && active.Notices
	switch {
	case shown && info:
		done()
		return
	case shown && !phones:
		done()
		return
	case shown && active.Seen && s.hold(h.owner, alert, false, holdFor):
		done()
		return
	}
	// At the computer but not in Outpost: the desktop app shows a system notification, for a
	// note that needs them.
	var nearby Leased
	if told && !info {
		if l, err := s.Devices.LeaseHeld(ctx, h.owner, PresenceNearby); err == nil && l.Notices {
			nearby = l
		}
	}
	if !phones {
		if nearby.Held {
			done()
			return
		}
		h.reply(wire.NewError(msg.ID, wire.Errorf(404, "nobody to notify: no Outpost device is registered for push notifications, and nobody is using Outpost")))
		return
	}
	// The phone waits for them to open the notification, as for a request (routePush). Not
	// when the store could not say whether someone is in an app.
	if activeErr == nil && !active.Held && nearby.Held && nearby.Seen && s.hold(h.owner, alert, false, nearbyFor) {
		done()
		return
	}
	// An agent that pings about the request it is already waiting on: the request's own alert
	// went out a moment ago.
	if s.repeated(h.owner, alert) {
		done()
		return
	}
	select {
	case h.push <- alert:
		done()
	default:
		h.reply(wire.NewError(msg.ID, wire.Errorf(429, "push queue is full")))
	}
}

// Each host has a bounded, ordered queue. Apple and slow devices never block
// the socket that carries the account's encrypted traffic.
func (s *Server) deliverPush(ctx context.Context, h *hostConn) {
	for {
		select {
		case <-ctx.Done():
			return
		case p := <-h.push:
			// Asked again before each phone: someone may have opened an app since. An alert
			// that would now be held was held once already, or could not be.
			s.sendPush(ctx, h.owner, p, func() bool { return s.routePush(h, p) != pushNo })
		}
	}
}

// sendPush alerts each of owner's phones that asked for this kind of alert, for as long as
// still (when there is one) says to.
func (s *Server) sendPush(ctx context.Context, owner string, p pushAlert, still func() bool) {
	if s.APNS == nil {
		return
	}
	targets, err := s.Devices.pushTargets(ctx, owner, s.APNS.topic, string(p.attention))
	if err != nil {
		s.logf("could not load push registrations")
		return
	}
	for _, target := range targets {
		if ctx.Err() != nil || (still != nil && !still()) {
			break
		}
		invalid, err := s.APNS.send(ctx, target, p)
		if err != nil {
			s.logf("sending Apple push: %v", err)
		}
		if invalid && s.Devices.expirePush(ctx, target) != nil {
			s.logf("could not expire push registration")
		}
	}
}
