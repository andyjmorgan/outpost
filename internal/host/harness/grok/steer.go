package grok

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// A message goes into a running turn with _x.ai/interject. Grok says it back at once in an
// _x.ai/session/interjection notification, and answers {status: "queued"}. What becomes of it
// is Grok's to decide:
//
//   - it is read at the model's next step, in the same turn, which goes on for it even when
//     the answer was already being written. Nothing says so;
//   - at a point where the turn stops (it is ending, or a plan has just been approved) it is
//     put in Grok's queue instead, as an entry called remote-turn-<uuid>, and run once the turn
//     is over as a turn of its own. _x.ai/queue/changed lists the queue each time it changes;
//   - with no turn running, that turn of its own starts at once, and _x.ai/queue/changed names
//     it as running before the interject is answered.
//
// Such a turn has no session/prompt and no answer to one. Its updates carry its name as their
// prompt id, and a turn_completed notification ends it. Grok runs one turn at a time: a
// session/prompt sent while one of these is running or queued waits behind it.
//
// Nothing Grok sends names the message a queue entry or a turn was made of. They are told apart
// by order: messages are sent one at a time, each answered before the next goes, and Grok takes
// them in that order.
const remoteTurn = "remote-turn-"

// steer is a message sent into a turn, kept until it is known what Grok did with it.
type steer struct {
	id, text string
	taken    bool   // Grok has it: it said it back, or answered the interject
	late     bool   // the turn it was sent into was over before Grok had it
	remote   string // the turn of its own Grok is making of it, once that is known
	promised bool   // the service has been told that turn is coming, and waits for it
}

// Steer takes text only: _x.ai/interject has nowhere to put an image, and ignores one sent
// with it. A message with images is handed back, to be the next turn with its images.
func (f *flavour) Steer(rt *acp.Runtime, in session.TurnInput, _ []acp.Object) error {
	if len(in.Images) > 0 {
		return &session.TurnEndedError{Reason: "Grok takes images only with the message that starts a turn"}
	}
	st := &steer{id: in.MessageID, text: in.Text}
	var err error
	rt.Do(func(s *acp.State) {
		// Noted before it is sent: Grok may say what it did with it before it answers.
		if err = s.Steerable(in); err == nil {
			f.steers = append(f.steers, st)
		}
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err = rt.Call(ctx, "_x.ai/interject", object{"sessionId": rt.SessionID(), "text": in.Text}, nil)
	rt.Do(func(s *acp.State) { err = f.answered(s, st, err) })
	return err
}

// answered is given Grok's answer to the interject that carried st, and returns the error left
// to report.
func (f *flavour) answered(s *acp.State, st *steer, err error) error {
	waiting := slices.Contains(f.steers, st)
	if err != nil {
		f.forget(st)
	}
	st.taken = st.taken || err == nil
	if !st.promised {
		if err != nil {
			return explain(err)
		}
		return nil
	}
	// The turn it was sent into ended first, and the service is waiting for the turn Grok was
	// to make of it. If that turn has begun, or Grok has named it, it will say how it went.
	if !waiting || (err == nil && st.remote != "") {
		return nil
	}
	// It is not coming: Grok refused the message, or took it and started nothing for it. The
	// turn the service is waiting for is opened and closed here, or it would wait for ever.
	f.forget(st)
	if s.BeginTurn() {
		if err != nil {
			s.EndTurn(session.TurnFailed, &session.Failure{Class: "provider", Message: "Grok did not take the message: " + explain(err).Error()}, nil)
		} else {
			s.EndTurn(session.TurnCompleted, nil, nil)
		}
	}
	return nil
}

func (f *flavour) forget(st *steer) {
	f.steers = slices.DeleteFunc(f.steers, func(s *steer) bool { return s == st })
}

// interjected reads _x.ai/session/interjection: Grok has the oldest message it had not yet said back.
func (f *flavour) interjected(params json.RawMessage) {
	var p struct{ Text string }
	_ = json.Unmarshal(params, &p)
	if i := slices.IndexFunc(f.steers, func(s *steer) bool { return !s.taken && s.text == p.Text }); i >= 0 {
		f.steers[i].taken = true
	}
}

// queued reads _x.ai/queue/changed: what waits in Grok's queue, and what it is running.
func (f *flavour) queued(params json.RawMessage) {
	var p struct {
		Entries []struct{ ID, Text string }
		Running string `json:"runningPromptId"`
	}
	_ = json.Unmarshal(params, &p)
	f.queue, f.running = f.queue[:0], ""
	for _, e := range p.Entries {
		if strings.HasPrefix(e.ID, remoteTurn) {
			f.queue = append(f.queue, e.ID)
		}
	}
	known := func(id string) bool {
		return id == f.remote || f.inside[id] || slices.ContainsFunc(f.steers, func(s *steer) bool { return s.remote == id })
	}
	// An entry says only what its message says, and two messages may say the same. Once Grok
	// queues one message of a turn it queues all that follow, so the entries are the last
	// messages sent: each new one, from the back, is the latest message with its text that has
	// no entry yet. A message sent earlier with the same words was read in the turn.
	for _, e := range slices.Backward(p.Entries) {
		if !strings.HasPrefix(e.ID, remoteTurn) || known(e.ID) {
			continue
		}
		for _, st := range slices.Backward(f.steers) {
			if st.remote == "" && st.text == e.Text {
				st.remote = e.ID
				break
			}
		}
	}
	if !strings.HasPrefix(p.Running, remoteTurn) {
		return
	}
	// Grok names the turn it runs for a background task this way too. Only one made of a
	// steered message sends updates and a turn_completed under the name.
	f.running = p.Running
	if known(p.Running) {
		return
	}
	// Started without ever being queued: Grok had nothing running when it took the message,
	// which is the one whose own turn was over first.
	if i := slices.IndexFunc(f.steers, func(s *steer) bool { return s.late && s.remote == "" }); i >= 0 {
		f.steers[i].remote = p.Running
	}
}

// turnOver settles the messages steered into the turn that is ending, and returns the ids of
// those Grok answers next, in a turn it starts itself. The service gives them that turn and
// holds whatever else is waiting behind it.
func (f *flavour) turnOver() []string {
	var next *steer // the message whose turn Grok runs next
	place := func(st *steer) int {
		if st.remote == f.running {
			return -1
		}
		return slices.Index(f.queue, st.remote)
	}
	var late []*steer
	kept := f.steers[:0]
	for _, st := range f.steers {
		switch {
		case st.remote != "":
			// Still in the queue Grok listed as the turn ended: stopping a turn does not empty
			// it. One that has gone from it without running is not coming.
			if st.remote != f.running && !slices.Contains(f.queue, st.remote) {
				continue
			}
			if next == nil || place(st) < place(next) {
				next = st
			}
		case !st.taken:
			// Still on its way when the turn ended. Grok takes it with nothing running.
			st.late = true
			late = append(late, st)
		default:
			continue // taken and never queued: it was read in the turn
		}
		kept = append(kept, st)
	}
	clear(f.steers[len(kept):])
	f.steers = kept
	if next != nil {
		late = []*steer{next}
	}
	var ids []string
	for _, st := range late {
		st.promised = true
		ids = append(ids, st.id)
	}
	return ids
}

// begin is called for everything Grok sends about a turn it started for a steered message. At
// the first of them, with no turn open, it opens one: every update after it is then that
// turn's.
func (f *flavour) begin(s *acp.State, id string) {
	if f.remote == id || f.inside[id] {
		return
	}
	f.steers = slices.DeleteFunc(f.steers, func(st *steer) bool { return st.remote == id })
	if s.BeginTurn() {
		f.remote = id
		return
	}
	// A turn is open already: a prompt was sent before this side knew Grok had a turn of its
	// own to run first. Grok runs that one, then the prompt, and the person sees one turn: what
	// Grok says for the earlier message, a notice where that ends, then the prompt's answer.
	f.inside[id] = true
}

// remoteEnded is turn_completed for a turn Grok started for a steered message.
func (f *flavour) remoteEnded(s *acp.State, id, reason string, u *tokens, e *acp.RPCError) {
	// One that failed or finished without an update is a turn all the same.
	f.begin(s, id)
	status, failed := session.TurnFailed, &session.Failure{Class: "provider", Message: "Grok stopped: " + reason}
	switch {
	case e != nil:
		failed = failure(e)
	case reason == "end_turn":
		status, failed = session.TurnCompleted, nil
	case reason == "cancelled":
		status, failed = session.TurnInterrupted, nil
	}
	if f.remote == id {
		f.remote = ""
		s.EndTurn(status, failed, u.session())
		return
	}
	// It ran inside the turn of a prompt, which goes on: how it ended is said where it ended,
	// and what it used is counted with the turn's.
	delete(f.inside, id)
	f.extra = sum(f.extra, u.session())
	switch status {
	case session.TurnCompleted:
		f.notice(s, "Grok answered a message sent earlier first. This turn's message is next.", "info")
	case session.TurnFailed:
		f.notice(s, "Grok's answer to a message sent earlier failed: "+failed.Message, "warning")
	}
}

func (f *flavour) notice(s *acp.State, text, level string) {
	s.FinishText()
	body, _ := json.Marshal(object{"text": text, "level": level})
	s.Send(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "notice:" + wire.NewUUID(), Type: "notice", Status: session.ItemCompleted, Body: body}})
}

// wakeEnded is turn_completed for a turn Grok started for a background task, which is not shown
// yet. Grok names such a turn as running the way it names one made of a message, so a message
// that arrived as it started was taken to be what it was for. Grok read that message in the
// task's turn instead, and no turn of its own is coming for it.
func (f *flavour) wakeEnded(s *acp.State, id string) {
	i := slices.IndexFunc(f.steers, func(st *steer) bool { return st.remote == id })
	if i < 0 {
		return
	}
	st := f.steers[i]
	f.forget(st)
	if st.promised && s.BeginTurn() {
		s.EndTurn(session.TurnCompleted, nil, nil) // the turn the service was waiting for
	}
}

// sum is two turns' usage as one. Either may be nil.
func sum(a, b *session.Usage) *session.Usage {
	if a == nil || b == nil {
		return cmp.Or(a, b)
	}
	return &session.Usage{Input: a.Input + b.Input, Output: a.Output + b.Output, CacheRead: a.CacheRead + b.CacheRead,
		CacheWrite: a.CacheWrite + b.CacheWrite, Reasoning: a.Reasoning + b.Reasoning}
}
