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

// interjectWait is how long Grok has to answer an interject.
var interjectWait = 15 * time.Second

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
	ctx, cancel := context.WithTimeout(context.Background(), interjectWait)
	defer cancel()
	err = rt.Call(ctx, "_x.ai/interject", object{"sessionId": rt.SessionID(), "text": in.Text}, nil)
	rt.Do(func(s *acp.State) { err = f.answered(s, st, err) })
	return err
}

// answered is given Grok's answer to the interject that carried st, and returns the error left
// to report.
func (f *flavour) answered(s *acp.State, st *steer, err error) error {
	// What Grok did with the message outweighs an answer that was lost or late: a message it said
	// back, named a turn for or has begun to answer was not refused. Reporting it as failed would
	// have it sent again, or give it a second turn beside the one Grok runs for it.
	if !slices.Contains(f.steers, st) || st.remote != "" {
		return nil
	}
	if st.taken = st.taken || err == nil; !st.taken {
		f.forget(st)
	}
	if !st.promised {
		if !st.taken {
			return explain(err)
		}
		return nil
	}
	// The turn it was sent into ended first, and the service is waiting for the turn Grok was to
	// make of it. None is coming: Grok refused the message, or took it and started nothing for
	// it. The turn is opened and closed here, or the service would wait for ever.
	f.forget(st)
	if !st.taken {
		f.empty(s, session.TurnFailed, "Grok did not take the message: "+explain(err).Error())
	} else {
		f.empty(s, session.TurnCompleted, "")
	}
	return nil
}

// empty opens and ends the turn the service was told to expect, when Grok will not run it.
func (f *flavour) empty(s *acp.State, status, why string) {
	if !s.BeginTurn() {
		return // a turn is open: that is the one the service gave the message
	}
	var failed *session.Failure
	if why != "" {
		failed = &session.Failure{Class: "provider", Message: why}
	}
	s.EndTurn(status, failed, nil)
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
func (f *flavour) queued(s *acp.State, params json.RawMessage) {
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
	// An entry says only what its message says, and two messages may say the same. Once Grok
	// queues one message of a turn it queues all that follow, so the entries are the last
	// messages sent: each new one, from the back, is the latest message with its text that has
	// no entry yet. A message sent earlier with the same words was read in the turn.
	for _, e := range slices.Backward(p.Entries) {
		if !strings.HasPrefix(e.ID, remoteTurn) || f.known(e.ID) {
			continue
		}
		for _, st := range slices.Backward(f.steers) {
			if st.remote == "" && st.text == e.Text {
				st.remote = e.ID
				break
			}
		}
	}
	if strings.HasPrefix(p.Running, remoteTurn) {
		f.running = p.Running
		f.started(s, p.Running)
	}
	f.settle(s)
}

// known reports whether id is a turn of Grok's own this side has already placed.
func (f *flavour) known(id string) bool {
	return id == f.remote || f.inside[id] || slices.Contains(f.over, id) ||
		slices.ContainsFunc(f.steers, func(s *steer) bool { return s.remote == id })
}

// started is Grok saying it is running a turn of its own. One made of a steered message is
// opened here and not at its first update: it may begin by asking the person something, which
// only an open turn can show, or say nothing at all.
func (f *flavour) started(s *acp.State, id string) {
	if !f.known(id) {
		// Started without ever being queued. With nothing running when Grok took a message,
		// that is the message whose own turn was over first. Otherwise the turn the messages
		// were sent into is over at Grok's end and this side has not heard: had Grok kept more
		// than one of them for later it would have queued them, so it is the last.
		i := slices.IndexFunc(f.steers, func(st *steer) bool { return st.late && st.remote == "" })
		if i < 0 && s.Prompting() {
			for j, st := range f.steers {
				if st.remote == "" {
					i = j
				}
			}
		}
		// With no message it could be for, it is a turn for a background task or a sub-agent
		// that finished, which Grok names the same way. A message that arrived as such a turn
		// started is read in it, so that turn is the message's too.
		if i >= 0 {
			f.steers[i].remote = id
		}
	}
	f.begin(s, id)
}

// settle is run on every list of the queue. A message the service was told Grok answers next,
// whose entry has left the queue without being run, is not going to be answered: the turn the
// service waits for is opened and closed here.
func (f *flavour) settle(s *acp.State) {
	for _, st := range slices.Clone(f.steers) {
		if st.promised && st.remote != "" && st.remote != f.running && !slices.Contains(f.queue, st.remote) {
			f.forget(st)
			f.empty(s, session.TurnFailed, "Grok dropped the message from its queue without answering it")
		}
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
			// Taken and never queued. Grok lists its queue, with what it kept for later, before
			// it answers the prompt, so this one was read in the turn. Should Grok still make a
			// turn of it, that turn is shown as one Grok started.
			continue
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

// begin is called for everything Grok sends about a turn it started by itself. At the first of
// them, with no turn open, it opens one: every update after it is then that turn's. It reports
// false for a turn that is already over.
func (f *flavour) begin(s *acp.State, id string) bool {
	if f.remote == id || f.inside[id] {
		return true
	}
	if slices.Contains(f.over, id) {
		return false
	}
	f.steers = slices.DeleteFunc(f.steers, func(st *steer) bool { return st.remote == id })
	if s.BeginTurn() {
		f.remote = id
		return true
	}
	// A turn is open already. Either a prompt was sent before this side knew Grok had a turn of
	// its own to run first, and Grok runs that one and then the prompt; or the open turn is over
	// at Grok's end and its answer has not arrived yet. The person sees one turn either way, and
	// it is held open until both are done.
	if !s.HoldTurn() {
		return false // the process has exited
	}
	f.inside[id] = true
	return true
}

// remoteEnded is turn_completed for a turn Grok started by itself.
func (f *flavour) remoteEnded(s *acp.State, id, reason string, u *tokens, e *acp.RPCError) {
	// One that failed or finished without an update is a turn all the same. One Grok says ended
	// twice ended once.
	if !f.begin(s, id) {
		return
	}
	if f.over = append(f.over, id); len(f.over) > 32 {
		f.over = f.over[1:]
	}
	defer delete(f.woke, id)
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
		for next := range f.inside {
			// Another of Grok's turns began in this one: the turn is now that one's.
			delete(f.inside, next)
			f.remote = next
			f.extra = sum(f.extra, u.session())
			f.said(s, id, status, failed)
			return
		}
		s.EndTurn(status, failed, u.session())
		return
	}
	delete(f.inside, id)
	f.extra = sum(f.extra, u.session())
	switch {
	case f.remote != "":
		f.said(s, id, status, failed) // inside another of Grok's turns, which goes on
	case s.Prompting():
		// The prompt's own answer is still to come: how this one ended is said where it ended.
		f.said(s, id, status, failed)
		s.EndTurn(session.TurnCompleted, nil, nil)
	default:
		// The prompt was answered first, so the turn ends here, as this one ended.
		s.EndTurn(status, failed, nil)
	}
}

// said puts how a turn of Grok's own ended into the turn it ran in, which goes on.
func (f *flavour) said(s *acp.State, id, status string, failed *session.Failure) {
	done, broke := "Grok answered a message sent earlier first. This turn's message is next.", "Grok's answer to a message sent earlier failed: "
	switch f.woke[id] {
	case "work":
		done, broke = "Grok first followed up on background work that finished. This turn's message is next.", "Grok's follow-up on background work that finished failed: "
	case "goal":
		done, broke = "Grok first went on with its goal. This turn's message is next.", "Grok's work on its goal failed: "
	}
	switch status {
	case session.TurnCompleted:
		f.notice(s, done, "info")
	case session.TurnFailed:
		f.notice(s, broke+failed.Message, "warning")
	}
}

// notice adds a line to the conversation. One with no level is plain: muted, with no icon.
func (f *flavour) notice(s *acp.State, text, level string) {
	body := object{"text": text, "tone": "muted"}
	if level != "" {
		body = object{"text": text, "level": level}
	}
	s.FinishText()
	s.Item("notice:"+wire.NewUUID(), "", "notice", session.ItemCompleted, body)
}

// sum is two turns' usage as one. Either may be nil.
func sum(a, b *session.Usage) *session.Usage {
	if a == nil || b == nil {
		return cmp.Or(a, b)
	}
	return &session.Usage{Input: a.Input + b.Input, Output: a.Output + b.Output, CacheRead: a.CacheRead + b.CacheRead,
		CacheWrite: a.CacheWrite + b.CacheWrite, Reasoning: a.Reasoning + b.Reasoning}
}
