package antigravity

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"syscall"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

func promptBlocks(in session.TurnInput) ([]object, error) {
	blocks := []object{}
	if in.Text != "" {
		blocks = append(blocks, object{"type": "text", "text": in.Text})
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
		blocks = append(blocks, object{"type": "image", "mimeType": mime, "data": base64.StdEncoding.EncodeToString(b)})
		remaining -= int64(len(b))
	}
	return blocks, nil
}
func (rt *runtime) StartTurn(in session.TurnInput) error { return rt.dispatch(in, false) }
func (rt *runtime) Steer(in session.TurnInput) error     { return rt.dispatch(in, true) }
func (rt *runtime) dispatch(in session.TurnInput, steer bool) error {
	rt.control.Lock()
	defer rt.control.Unlock()
	blocks, err := promptBlocks(in)
	if err != nil {
		return err
	}
	if !steer {
		rt.mu.Lock()
		active := len(rt.prompts) > 0
		rt.mu.Unlock()
		if active {
			return errors.New("Gemini is running a turn")
		}
		if err := rt.selectOptions(); err != nil {
			return err
		}
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if steer && (len(rt.prompts) == 0 || rt.turnStatus != session.TurnCompleted || in.TurnsEnded != rt.ended) {
		return &session.TurnEndedError{Reason: "Gemini turn is over"}
	}
	id := rt.seq.Add(1)
	if err := rt.write(object{"method": "session/prompt", "id": id, "params": object{"sessionId": rt.sid, "prompt": blocks}}); err != nil {
		return err
	}
	rt.prompts[id] = true
	if !steer {
		rt.turnStatus = session.TurnCompleted
		rt.failure = nil
		rt.usage = nil
		rt.tools = map[string]*tool{}
		rt.out.Send(session.AdapterEvent{Kind: session.EventTurnStarted})
	}
	return nil
}
func (rt *runtime) Interrupt() error {
	rt.control.Lock()
	defer rt.control.Unlock()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if len(rt.prompts) == 0 {
		return nil
	}
	if err := rt.write(object{"method": "session/cancel", "params": object{"sessionId": rt.sid}}); err != nil {
		return err
	}
	rt.turnStatus = session.TurnInterrupted
	rt.cancelRequests()
	return nil
}

// The first of two overlapping ACP prompts may end while its tool is still
// running. Keep a single Outpost turn until every dispatched prompt has replied.
func (rt *runtime) promptResult(id int64, f frame) {
	delete(rt.prompts, id)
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
		rt.failure = &session.Failure{Class: "transport", Message: "Invalid Gemini prompt response"}
	case r.StopReason == "cancelled" && rt.failure == nil:
		rt.turnStatus = session.TurnInterrupted
	case r.StopReason != "end_turn":
		rt.turnStatus = session.TurnFailed
		rt.failure = &session.Failure{Class: "provider", Message: "Gemini stopped: " + r.StopReason}
	}
	if u := r.Usage; u != nil && (rt.usage == nil || len(rt.prompts) == 0) {
		rt.usage = &session.Usage{Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CachedReadTokens, CacheWrite: u.CachedWriteTokens, Reasoning: u.ThoughtTokens}
	}
	if len(rt.prompts) == 0 {
		rt.end()
	}
}
func (rt *runtime) cancelRequests() {
	for k, p := range rt.requests {
		if p.kind == "permission" {
			rt.reply(object{"id": p.id, "result": object{"outcome": object{"outcome": "cancelled"}}})
		} else {
			rt.reply(object{"id": p.id, "result": object{"action": "cancel"}})
		}
		rt.out.Send(session.AdapterEvent{Kind: session.EventRequestClosed, RequestKey: k, Outcome: session.RequestCancelled})
		delete(rt.requests, k)
	}
}
func (rt *runtime) end() {
	rt.finishText()
	rt.cancelRequests()
	rt.out.Send(session.AdapterEvent{Kind: session.EventTurnEnded, Status: rt.turnStatus, Failure: rt.failure, Usage: rt.usage})
	rt.ended++
}
