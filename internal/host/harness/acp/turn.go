package acp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

func promptBlocks(in session.TurnInput) ([]Object, error) {
	blocks := []Object{}
	if in.Text != "" {
		blocks = append(blocks, Object{"type": "text", "text": in.Text})
	}
	const budget = 32 << 20
	remaining := int64(budget)
	for _, path := range in.Images {
		f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return nil, err
		}
		stat, err := f.Stat()
		if err != nil || !stat.Mode().IsRegular() || stat.Size() > remaining {
			f.Close()
			return nil, fmt.Errorf("cannot attach %q: a regular image within the 32 MiB prompt limit is required", path)
		}
		b, err := io.ReadAll(io.LimitReader(f, remaining+1))
		f.Close()
		if err != nil {
			return nil, err
		}
		if int64(len(b)) > remaining {
			return nil, errors.New("image attachments exceed 32 MiB")
		}
		mime := http.DetectContentType(b)
		switch mime {
		case "image/jpeg", "image/png", "image/webp", "image/gif":
		default:
			return nil, fmt.Errorf("unsupported image type %s", mime)
		}
		blocks = append(blocks, Object{"type": "image", "mimeType": mime, "data": base64.StdEncoding.EncodeToString(b)})
		remaining -= int64(len(b))
	}
	return blocks, nil
}
func (rt *Runtime) StartTurn(in session.TurnInput) error { return rt.dispatch(in, false) }
func (rt *Runtime) Steer(in session.TurnInput) error     { return rt.dispatch(in, true) }
func (rt *Runtime) dispatch(in session.TurnInput, steer bool) error {
	rt.control.Lock()
	defer rt.control.Unlock()
	if name, ok := strings.CutPrefix(strings.TrimSpace(in.Text), "/"); ok {
		if rt.cfg.DisableCommands != "" {
			return errors.New(rt.cfg.DisableCommands)
		}
		if i := strings.IndexFunc(name, unicode.IsSpace); i >= 0 {
			name = name[:i]
		}
		if why := rt.cfg.RefuseCommands[strings.ToLower(name)]; why != "" {
			return errors.New(why)
		}
	}
	blocks, err := promptBlocks(in)
	if err != nil {
		return err
	}
	if steer {
		return rt.flavour.Steer(rt, in, blocks)
	}
	rt.mu.Lock()
	active := rt.active()
	rt.mu.Unlock()
	if active {
		return errors.New(rt.cfg.Name + " is running a turn")
	}
	// Apply choices before dispatch, once the preceding turn is finished. A failed
	// mode, model or effort change must never send a prompt with the wrong configuration.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := rt.flavour.Apply(ctx, rt, rt.config); err != nil {
		return err
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	// The agent may have opened a turn of its own while the choices were being applied.
	if rt.active() {
		return errors.New(rt.cfg.Name + " is running a turn")
	}
	if err := rt.prompt(blocks); err != nil {
		return err
	}
	rt.beginTurn()
	return nil
}

// SteerPrompt steers the standard way: a second session/prompt while the first is running,
// which the agent takes into the same turn.
func (rt *Runtime) SteerPrompt(in session.TurnInput, blocks []Object) error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if err := rt.steerable(in); err != nil {
		return err
	}
	return rt.prompt(blocks)
}

func (rt *Runtime) prompt(blocks []Object) error {
	id := rt.seq.Add(1)
	if err := rt.write(Object{"method": "session/prompt", "id": id, "params": Object{"sessionId": rt.sid, "prompt": blocks}}); err != nil {
		return err
	}
	rt.prompts[id] = true
	return nil
}

func (rt *Runtime) steerable(in session.TurnInput) error {
	if !rt.active() || rt.turnStatus != session.TurnCompleted || in.TurnsEnded != rt.ended {
		return &session.TurnEndedError{Reason: rt.cfg.Name + " turn is over"}
	}
	return nil
}

// A turn is open while a prompt awaits its reply, or from a flavour's BeginTurn to its EndTurn.
func (rt *Runtime) active() bool { return len(rt.prompts) > 0 || rt.driven }

// A request may be put to the person while a turn is open that they have not stopped. Stopping
// one answers the requests open then; one that arrives after it, before the agent has wound the
// turn up, would be shown with nobody waiting and hold the agent for ever.
func (rt *Runtime) asking() bool { return rt.active() && !rt.interrupted }

func (rt *Runtime) beginTurn() {
	rt.turnStatus = session.TurnCompleted
	rt.interrupted = false
	rt.failure = nil
	rt.usage = nil
	rt.result, rt.rpcError = nil, nil
	rt.tools = Tools{}
	rt.planKey = ""
	rt.out.Send(session.AdapterEvent{Kind: session.EventTurnStarted})
}
func (rt *Runtime) Interrupt() error {
	rt.control.Lock()
	defer rt.control.Unlock()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.active() {
		return nil
	}
	if err := rt.write(Object{"method": "session/cancel", "params": Object{"sessionId": rt.sid}}); err != nil {
		return err
	}
	rt.turnStatus, rt.interrupted = session.TurnInterrupted, true
	rt.cancelRequests()
	return nil
}

// The first of two overlapping ACP prompts may end while its tool is still
// running. Keep a single Outpost turn until every dispatched prompt has replied.
func (rt *Runtime) promptResult(id int64, f frame) {
	delete(rt.prompts, id)
	rt.result, rt.rpcError = f.Result, f.Error
	var r struct {
		StopReason string
		Usage      *struct{ InputTokens, OutputTokens, CachedReadTokens, CachedWriteTokens, ThoughtTokens int64 }
	}
	err := json.Unmarshal(f.Result, &r)
	switch {
	case rt.turnStatus == session.TurnInterrupted: // a user interrupt wins over the CLI's cancellation error
	case f.Error != nil:
		rt.turnStatus = session.TurnFailed
		rt.failure = &session.Failure{Class: "provider", Message: f.Error.Message}
	case err != nil:
		rt.turnStatus = session.TurnFailed
		rt.failure = &session.Failure{Class: "transport", Message: "Invalid " + rt.cfg.Name + " prompt response"}
	case r.StopReason == "cancelled" && rt.failure == nil:
		rt.turnStatus = session.TurnInterrupted
	case r.StopReason != "end_turn":
		rt.turnStatus = session.TurnFailed
		rt.failure = &session.Failure{Class: "provider", Message: rt.cfg.Name + " stopped: " + r.StopReason}
	}
	if u := r.Usage; u != nil && (rt.usage == nil || len(rt.prompts) == 0) {
		rt.usage = &session.Usage{Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CachedReadTokens, CacheWrite: u.CachedWriteTokens, Reasoning: u.ThoughtTokens}
	}
	if !rt.active() {
		rt.end()
	}
}
func (rt *Runtime) cancelRequests() { rt.cancelOwned("") }

// cancelOwned answers and closes the open requests of one owner: "" is the turn.
func (rt *Runtime) cancelOwned(owner string) {
	for k, p := range rt.requests {
		if p.owner != owner {
			continue
		}
		switch p.kind {
		case "permission":
			rt.reply(Object{"id": p.id, "result": Object{"outcome": Object{"outcome": "cancelled"}}})
		case "extension":
			rt.reply(Object{"id": p.id, "result": p.cancelled})
		default:
			rt.reply(Object{"id": p.id, "result": Object{"action": "cancel"}})
		}
		rt.out.Send(session.AdapterEvent{Kind: session.EventRequestClosed, RequestKey: k, Outcome: session.RequestCancelled})
		delete(rt.requests, k)
	}
}
func (rt *Runtime) end() {
	rt.finishText()
	rt.cancelRequests()
	// Calls are closed by how the agent ended the turn, before the flavour has its say on how
	// the turn is reported.
	rt.closeTools(rt.turnStatus)
	t := Turn{Status: rt.turnStatus, Failure: rt.failure, Usage: rt.usage, Interrupted: rt.interrupted, Result: rt.result, Error: rt.rpcError}
	rt.flavour.TurnEnding(&State{rt}, &t)
	rt.out.Send(session.AdapterEvent{Kind: session.EventTurnEnded, Status: t.Status, Failure: t.Failure, Usage: t.Usage, Steered: t.Steered})
	rt.ended++
}
