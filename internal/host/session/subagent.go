package session

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// routeChanged says what a client that expected another route should offer now.
var routeChanged = map[string]string{
	ChildDirect: "this agent now takes messages directly; send again",
	ChildMail:   "this agent is working again and takes messages directly; send again",
	ChildParent: "this agent is no longer working; send via parent instead",
}

// planChildCommand carries out subagent.send and subagent.stop for a stored sub-agent card of this
// session. A send goes by the route the harness gives for the agent now; the client names the
// route it offered (route, default direct), and a send by a route it did not offer is refused,
// so a person is never charged a parent turn, or has an image dropped, by surprise.
//
// A direct or mailbox send is an attempt recorded in the outbox (sending) before it is handed
// to the harness, and settled after: done with the command's receipt, failed on a refusal
// (nothing was sent, so the same id may be sent again from the person's draft), or uncertain
// when no answer came. An attempt still sending when the command is tried again, or after a
// restart, may have reached the harness and is made uncertain. An uncertain command is refused
// as uncertain every time it is retried, never sent again and never reported as sent. A send via
// the parent is an ordinary message of the parent session, with that message's queueing,
// steering and recovery.
func (s *Service) planChildCommand(ctx context.Context, l *live, sess *Session, cmd Command, may Allowed, w Write) (int64, error) {
	var a struct {
		ItemID string   `json:"itemId"`
		Text   string   `json:"text"`
		Images []string `json:"images"`
		Route  string   `json:"route"`
	}
	send := cmd.Op == "subagent.send"
	if json.Unmarshal(cmd.Args, &a) != nil || a.ItemID == "" || (send && strings.TrimSpace(a.Text) == "" && len(a.Images) == 0) {
		return 0, errf("invalid", "%s needs a child item and send needs text or an image", cmd.Op)
	}
	if err := s.attach(a.Images, may); err != nil {
		return 0, err
	}
	item, err := s.store.Item(ctx, a.ItemID)
	if err != nil {
		return 0, err
	}
	if item == nil || item.SessionID != sess.ID || item.Type != "subagent" {
		return 0, errf("not_found", "no such sub-agent in this session")
	}
	messenger, ok := s.adapter(sess.Harness, sess.Profile).(ChildMessenger)
	if !ok {
		return 0, errf("unavailable", "this harness does not accept child commands")
	}
	if !send {
		child, ok := l.rt.(ChildCommander)
		if !ok {
			return 0, errf("conflict", "this child has no available process")
		}
		if err := child.ChildCommand(item, cmd.Op, "", TurnInput{}); err != nil {
			return 0, errf("conflict", "%v", err)
		}
		return s.commitChild(ctx, l, w, nil)
	}

	if sess.ArchivedAt != nil {
		return 0, errComplete()
	}
	// What an earlier try of this command left, whatever route it took.
	attempt := childAttempt(sess.ID, cmd.ID)
	tried, err := s.childTried(ctx, l, sess, item, attempt)
	if err != nil {
		return 0, err
	}

	route, err := messenger.ChildRoute(item, l.rt)
	if err != nil {
		return 0, errf("unavailable", "%v", err)
	}
	if want := cmp.Or(a.Route, ChildDirect); want != route {
		e := errf("conflict", "%s", cmp.Or(routeChanged[route], "this agent cannot take messages that way now"))
		e.Reason = "route_changed"
		return 0, e
	}
	if route != ChildDirect && len(a.Images) > 0 {
		e := errf("invalid", "only text can be sent this way; remove the images")
		e.Reason = "text_only"
		return 0, e
	}

	if route == ChildParent {
		// A message to the parent would be taken as the answer to a question it has parked
		// (answerParked), which this text is not.
		if asked, err := s.parentAsked(ctx, sess.ID, &w); err != nil {
			return 0, err
		} else if asked {
			e := errf("conflict", "answer or dismiss the parent's question first, then send via parent")
			e.Reason = "parent_question"
			return 0, e
		}
		text, err := messenger.ChildRelay(item, a.Text)
		if err != nil {
			return 0, errf("unavailable", "%v", err)
		}
		// Steered in when the parent is working, so it is passed on while the agent still is.
		after, err := s.planSend(ctx, l, sess, &w, TurnInput{MessageID: cmd.ID, Text: text, childRelay: true}, "steer")
		if err != nil {
			return 0, err
		}
		for _, c := range w.Changes {
			if m, ok := c.(*Item); ok && m.ID == cmd.ID {
				m.Body = withField(m.Body, "childItemId", item.ID)
			}
		}
		return s.commitChild(ctx, l, w, after)
	}
	return s.deliverChild(ctx, l, sess, w, item, attempt, tried, route, TurnInput{MessageID: cmd.ID, Text: GuardAnswerTag(a.Text), Images: a.Images})
}

// childAnswer is an answer to a question a sub-agent asked, to be delivered to that agent.
type childAnswer struct {
	requestID string
	card      *Item
	in        TurnInput
}

// answerChild delivers an answer to the sub-agent that asked, directly or by its mailbox, and
// records it (w: the request resolved, with the command's receipt) only once it was taken. The
// attempt is the request's, not the command's: an answer tried again under another command id
// is the same answer, refused as uncertain if the first try may have arrived. An agent that can
// now only be reached through its parent is not answered here: that would charge the parent a
// turn without asking, so the request stays pending and the person is pointed to Send via parent.
func (s *Service) answerChild(ctx context.Context, l *live, sess *Session, w Write, c *childAnswer) (seq int64, err error) {
	defer func() {
		var e *Error
		if errors.As(err, &e) && e.Reason == "uncertain" {
			copy := *e
			copy.Message = "couldn't confirm this answer reached the agent; check its conversation before dismissing the question. Use the agent's message box for a new message"
			err = &copy
		}
	}()
	if sess.ArchivedAt != nil {
		return 0, errComplete()
	}
	messenger, ok := s.adapter(sess.Harness, sess.Profile).(ChildMessenger)
	if !ok {
		return 0, errf("unavailable", "this harness does not accept child commands")
	}
	attempt := childAttempt(sess.ID, "answer_"+c.requestID)
	tried, err := s.childTried(ctx, l, sess, c.card, attempt)
	if err != nil {
		return 0, err
	}
	route, err := messenger.ChildRoute(c.card, l.rt)
	if err != nil {
		return 0, errf("unavailable", "%v", err)
	}
	if route == ChildParent {
		e := errf("conflict", "this agent can only be reached through its parent now; answer it with Send via parent in its conversation")
		e.Reason = "parent_only"
		return 0, e
	}
	return s.deliverChild(ctx, l, sess, w, c.card, attempt, tried, route, c.in)
}

// childTried is what an earlier try of an attempt left: "" or failed may go (again); one that
// may have reached the harness is refused as uncertain, never sent twice.
func (s *Service) childTried(ctx context.Context, l *live, sess *Session, card *Item, attempt string) (string, error) {
	tried, err := s.store.EffectStatus(ctx, attempt)
	if err != nil {
		return "", err
	}
	switch tried {
	case "", EffectFailed:
		return tried, nil
	case EffectPending, EffectSending:
		// It was handed over, or about to be, and nothing was recorded after: it may have
		// arrived.
		return "", s.childUncertain(ctx, l, sess, card, attempt)
	default:
		return "", errUncertain()
	}
}

// deliverChild hands a message to a sub-agent directly or by its mailbox as a recorded attempt,
// and commits w with the attempt done once the harness took it.
func (s *Service) deliverChild(ctx context.Context, l *live, sess *Session, w Write, item *Item, attempt, tried, route string, in TurnInput) (int64, error) {
	var err error
	rt := l.rt
	if rt == nil {
		if rt, err = s.runtime(ctx, l, sess.ID, ""); err != nil {
			return 0, err
		}
	}
	child, ok := rt.(ChildCommander)
	if !ok {
		return 0, errf("conflict", "this child has no available process")
	}
	start := Write{Finish: []Finished{{ID: attempt, Status: EffectSending}}}
	if tried == "" {
		start.Effects = []Effect{{ID: attempt, SessionID: sess.ID, Kind: "subagent.send", Payload: body(map[string]string{"itemId": item.ID, "route": route})}}
	}
	if _, err := s.commit(ctx, start); err != nil {
		return 0, err
	}
	err = child.ChildCommand(item, "subagent.send", route, in)
	// From here the outcome is recorded even if the caller has gone: it decides whether the
	// same id may go again.
	ctx = context.WithoutCancel(ctx)
	var unsure *UncertainError
	if errors.As(err, &unsure) {
		s.Logf("session %s: message to sub-agent %s: %v", sess.ID, item.ID, err)
		return 0, s.childUncertain(ctx, l, sess, item, attempt)
	}
	if err != nil {
		if _, ferr := s.commit(ctx, Write{Finish: []Finished{{ID: attempt, Status: EffectFailed}}}); ferr != nil {
			// Unsettled, it stays sending, and a retry is refused as uncertain: never sent twice.
			s.Logf("session %s: recording a refused message to sub-agent %s: %v", sess.ID, item.ID, ferr)
		}
		if errors.Is(err, ErrRouteChanged) {
			e := errf("conflict", "%v", err)
			e.Reason = "route_changed"
			return 0, e
		}
		return 0, errf("conflict", "%v", err)
	}
	if route == ChildMail {
		// The harness shows nothing for mail, so the message is drawn in the agent's
		// conversation here, marked as queued: Codex took it into the mailbox, which says
		// nothing of the agent reading it. Its id is the host's own: a command id is the
		// client's, and could name an item that exists (the card itself, even).
		w.Changes = append(w.Changes, l.childStep(item, newID("itm"), "user_message",
			map[string]any{"text": in.Text, "images": []string{}, "intent": "mail"}), touch(sess))
	}
	w.Finish = append(w.Finish, Finished{ID: attempt, Status: EffectDone})
	seq, err := s.commitChild(ctx, l, w, nil)
	if err != nil {
		// Sent, but not recorded: the attempt is still sending, so a retry is uncertain.
		s.Logf("session %s: recording a message to sub-agent %s: %v", sess.ID, item.ID, err)
		return 0, errUncertain()
	}
	return seq, nil
}

// parentAsked is whether the parent has a question of its own parked that a message to it
// would answer (answerParked).
func (s *Service) parentAsked(ctx context.Context, sessionID string, w *Write) (bool, error) {
	pending, err := s.pendingAfter(ctx, sessionID, w)
	if err != nil {
		return false, err
	}
	for _, r := range pending {
		if r.Answer != AnswerMessage {
			continue
		}
		item, err := s.store.Item(ctx, r.ItemID)
		if err != nil {
			return false, err
		}
		if item == nil || item.ParentItemID == nil {
			return true, nil
		}
	}
	return false, nil
}

func errComplete() *Error {
	e := errf("conflict", "this session is complete; reopen it to message its agents")
	e.Reason = "complete"
	return e
}

// childAttempt is the outbox row of a command's message to a sub-agent, one per session: the
// same client id used in another session is another command.
func childAttempt(sessionID, commandID string) string {
	return "eff_child_" + sessionID + "_" + commandID
}

func errUncertain() *Error {
	e := errf("unavailable", "couldn't confirm this was taken; check the agent, and change the message to send it again")
	e.Reason = "uncertain"
	return e
}

// childUncertain settles an attempt as uncertain, with a notice in the agent's conversation,
// and returns the refusal to give. The caller holds l.mu.
func (s *Service) childUncertain(ctx context.Context, l *live, sess *Session, card *Item, attempt string) error {
	w := Write{Finish: []Finished{{ID: attempt, Status: EffectUncertain}}}
	if err := l.load(ctx, s.store, sess.ID); err != nil {
		return err
	}
	w.Changes = append(w.Changes, l.childStep(card, newID("itm"), "notice", map[string]string{"text": noticeChildUncertain, "level": "warning"}), touch(sess))
	if _, err := s.commit(ctx, w); err != nil {
		l.loaded = false
		return err
	}
	return errUncertain()
}

const noticeChildUncertain = "Outpost couldn't confirm the harness took a message for this agent. Check it before sending again."

// recoverChildSend keeps an unfinished send uncertain when its process is gone, including
// completion. It retains the attempt for the same retry window as command receipts.
func (s *Service) recoverChildSend(ctx context.Context, l *live, sess *Session, e Effect, w *Write) error {
	var payload struct {
		ItemID string `json:"itemId"`
	}
	_ = json.Unmarshal(e.Payload, &payload)
	w.Finish = append(w.Finish, Finished{ID: e.ID, Status: EffectUncertain})
	card, err := s.store.Item(ctx, payload.ItemID)
	if err != nil {
		return err
	}
	if card != nil && card.SessionID == sess.ID {
		w.Changes = append(w.Changes, l.childStep(card, newID("itm"), "notice", map[string]string{"text": noticeChildUncertain, "level": "warning"}))
	}
	return nil
}

// commitChild commits a child command's write and queues what it does afterwards.
func (s *Service) commitChild(ctx context.Context, l *live, w Write, after []func()) (int64, error) {
	seq, err := s.commit(ctx, w)
	if err != nil {
		l.loaded = false
		return 0, err
	}
	for _, f := range after {
		l.effects.push(f)
	}
	return seq, nil
}

// childStep is a finished item drawn inside a sub-agent's card. The caller holds l.mu.
func (l *live) childStep(card *Item, id, typ string, content any) *Item {
	now := time.Now().UTC()
	l.itemOrd++
	parent := card.ID
	return &Item{ID: id, SessionID: card.SessionID, TurnID: card.TurnID, ParentItemID: &parent, Ordinal: l.itemOrd, Type: typ,
		Status: ItemCompleted, StartedAt: now, EndedAt: &now, Body: body(content)}
}

// withField is a body with one field set.
func withField(raw json.RawMessage, key string, value any) json.RawMessage {
	var b map[string]any
	if json.Unmarshal(raw, &b) != nil || b == nil {
		b = map[string]any{}
	}
	b[key] = value
	return body(b)
}
