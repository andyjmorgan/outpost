// Package acp is a client for the Agent Client Protocol: JSON-RPC 2.0, a message a line, on a
// coding agent's stdin and stdout. It holds what every ACP agent shares. What differs between
// them (the program, sign-in, how a session is made, how modes are chosen, and any extensions)
// is a Flavour.
package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

type Object = map[string]any

// Config is what an adapter gives every session it opens.
type Config struct {
	Name string // what the person calls the agent, as in "Gemini is running a turn"
	CLI  string // what the program is called, as in "Antigravity exited"

	OnWire func(sessionID, direction string, line []byte)
	// OnUnknown is told about a request, notification or session/update kind neither this
	// package nor the flavour has a mapping for (the shape flywheel).
	OnUnknown func(where string, raw json.RawMessage)
	// Report is put before where in what OnUnknown is told, as in "gemini update plan": the
	// reports are named for the harness, as the other adapters' are.
	Report string
	Spawn  func(sessionID string) (env []string, started func(int), done func())
	// SkipCommands are slash commands the agent lists that are not offered to the person, by
	// name without the slash: ones that do nothing over ACP, or that this client sends itself.
	SkipCommands []string
	// DisableCommands gives the reason slash commands are unavailable in this process.
	DisableCommands string
	// RefuseCommands are slash commands a message may not begin with, each with why: a turn or a
	// steer that starts with one is refused and nothing is sent to the agent.
	RefuseCommands map[string]string
}

// CLI is an agent's program on this machine, and how an adapter's processes are made from it.
type CLI struct {
	Binary   string          // the program's name, as in "agy"
	Missing  string          // what to say when it is not installed
	Env      func() []string // the environment it runs in; nil is this process's
	ExtraEnv []string        // set on top of that for every process
}

// Command is the program with args, not yet started.
func (c CLI) Command(ctx context.Context, args ...string) (*exec.Cmd, error) {
	env := os.Environ()
	if c.Env != nil {
		env = c.Env()
	}
	// On Windows, nothing named without a path is looked for in the session's folder first.
	env = hostenv.Harness(env)
	path := hostenv.LookPath(env, c.Binary)
	if path == "" {
		return nil, errors.New(c.Missing)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(env, c.ExtraEnv...)
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

// Flavour is one ACP agent's own behaviour. Open is given one Flavour per session, so it may
// keep that session's state.
//
// Command, Open, Apply, Steer and StopTask run on the caller's goroutine and may wait on the
// agent with Runtime.Call. The rest run on the reader's, with the runtime locked: they are
// given a State, and must not wait on the agent, since its answer could not be read.
type Flavour interface {
	// Command is the process for s, not yet started: the binary, its arguments and environment.
	Command(ctx context.Context, s session.Session) (*exec.Cmd, error)
	// Open shakes hands on a new connection and makes, resumes or forks the native session.
	Open(ctx context.Context, rt *Runtime, s session.Session) (Setup, error)
	// Apply makes the session's mode, model and effort match c. It runs before each turn that
	// StartTurn opens, once the turn before it is over; an error stops the prompt being sent.
	Apply(ctx context.Context, rt *Runtime, c session.Config) error
	// Steer delivers a message into the running turn, or returns a session.TurnEndedError.
	Steer(rt *Runtime, in session.TurnInput, blocks []Object) error
	StopTask(rt *Runtime, taskID string) error

	// Request is offered every request from the agent before this package looks at it. True
	// means the flavour has answered it, or will (State.Reply, State.OpenRequest).
	Request(s *State, id json.RawMessage, method string, params json.RawMessage) bool
	// Notification is offered every notification other than session/update.
	Notification(s *State, method string, params json.RawMessage) bool
	// Update is offered each session/update for this session before this package maps it,
	// with the notification's own _meta (nil when it has none). True means the flavour has
	// dealt with it and nothing more is done.
	Update(s *State, update, meta json.RawMessage) bool
	// ForeignUpdate is given a session/update for another session on the same connection, such
	// as a sub-agent's. This package never maps those itself.
	ForeignUpdate(s *State, sessionID string, update json.RawMessage) bool
	// ToolCall is offered a tool_call or tool_call_update once t holds what is known of the
	// call, before the item is reported. True means the flavour reported it, or hid it.
	// It is offered once more, with a nil update, for a call still running when its turn ends:
	// t.Status is then how the call is being closed.
	ToolCall(s *State, id string, t *Tool, update json.RawMessage) bool
	// TurnEnding runs when a turn is over and its open tool calls are closed, before that is
	// reported. The flavour may report what else is still open, and change how the turn is
	// said to have ended.
	TurnEnding(s *State, t *Turn)
}

// Setup is the session a Flavour opened. It decodes the result of session/new and its kin.
type Setup struct {
	ID      string              `json:"sessionId"`
	Options []Selection         `json:"configOptions"`
	Servers []session.MCPServer `json:"-"` // what Inspect reports: the MCP servers the session was given
}

// Selection is one session config option and its current value.
type Selection struct {
	ID      string
	Current string `json:"currentValue"`
}

// Turn is how a turn ended.
type Turn struct {
	Status  string
	Failure *session.Failure
	Usage   *session.Usage
	// Interrupted: the person stopped the turn, with Interrupt or by cancelling a request.
	// An interrupted Status without it is the agent's own doing.
	Interrupted bool
	// Result and Error are the answer to the turn's last session/prompt. Both are nil when
	// the turn was not ended by one.
	Result json.RawMessage
	Error  *RPCError
	// Steered is for the flavour to fill in: the ids of messages steered into the turn that it
	// ended without taking in, when the agent answers them next in a turn it starts itself.
	Steered []string
}

// RPCError is a JSON-RPC error from the agent.
type RPCError struct {
	Message string
	Code    int
	Data    json.RawMessage
}

// Standard is the standard protocol's answer to the parts of a Flavour an agent with no
// extensions leaves alone. Embed it and define the rest.
type Standard struct{}

func (Standard) Steer(rt *Runtime, in session.TurnInput, blocks []Object) error {
	return rt.SteerPrompt(in, blocks)
}
func (Standard) StopTask(rt *Runtime, _ string) error {
	return errors.New(rt.cfg.Name + " cannot stop an individual background task")
}
func (Standard) Request(*State, json.RawMessage, string, json.RawMessage) bool { return false }
func (Standard) Notification(*State, string, json.RawMessage) bool             { return false }
func (Standard) Update(*State, json.RawMessage, json.RawMessage) bool          { return false }
func (Standard) ForeignUpdate(*State, string, json.RawMessage) bool            { return false }
func (Standard) ToolCall(*State, string, *Tool, json.RawMessage) bool          { return false }
func (Standard) TurnEnding(*State, *Turn)                                      {}

// State is the runtime while it is locked: what a Flavour may do from the reader's goroutine,
// or inside Runtime.Do.
type State struct{ rt *Runtime }

func (s *State) SessionID() string { return s.rt.sid }

// ToolName identifies the call behind a request, if announced in this turn.
func (s *State) ToolName(id string) string {
	if t := s.rt.tools.Get(id); t != nil {
		return t.Name
	}
	return ""
}

// Option is Runtime.Option for a flavour that already has the runtime locked.
func (s *State) Option(id string) string { return s.rt.current[id] }

// Unknown reports a message the flavour has no mapping for, as this package does its own.
func (s *State) Unknown(where string, raw json.RawMessage) { s.rt.unknown(where, raw) }

// Active reports whether a turn is open.
func (s *State) Active() bool { return s.rt.active() }

// Asking reports whether a request from the agent may be put to the person: a turn is open and
// they have not stopped it. One that may not is answered at once as if cancelled, or the agent
// waits on it for ever.
func (s *State) Asking() bool { return s.rt.asking() }

// Send reports an event. FinishText first when it should follow the text streamed so far.
func (s *State) Send(e session.AdapterEvent) { s.rt.out.Send(e) }

// Item reports an item as it now stands, under the item parent when that is not "".
func (s *State) Item(key, parent, kind, status string, body Object) {
	raw, _ := json.Marshal(body)
	s.rt.out.Send(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: key, ParentKey: parent, Type: kind, Status: status, Body: raw}})
}

// PlanStep is one entry of the agent's to-do list. Status is "in_progress" or "completed";
// anything else is a step not yet started.
type PlanStep struct{ Text, Status string }

// Plan reports the agent's to-do list, whole each time. One item a turn holds the latest.
func (s *State) Plan(steps []PlanStep) {
	rt := s.rt
	if !rt.active() {
		return
	}
	rt.finishText()
	if rt.planKey == "" {
		rt.planKey = "plan:" + wire.NewUUID()
	}
	body := make([]Object, 0, len(steps))
	status := session.ItemCompleted
	for _, e := range steps {
		if e.Status != "in_progress" && e.Status != "completed" {
			e.Status = "pending"
		}
		if e.Status != "completed" {
			status = session.ItemRunning
		}
		body = append(body, Object{"text": e.Text, "status": e.Status})
	}
	s.Item(rt.planKey, "", "plan", status, Object{"steps": body})
}

// FinishText completes the assistant message or reasoning item being streamed, if there is one.
func (s *State) FinishText() { s.rt.finishText() }

// BeginTurn opens a turn the agent started by itself, which no session/prompt reply will end.
// It reports false, and does nothing, when a turn is already open, or once the agent has
// exited: the exit is the last thing reported.
func (s *State) BeginTurn() bool {
	rt := s.rt
	if rt.gone || rt.active() {
		return false
	}
	rt.driven = true
	rt.beginTurn()
	return true
}

// HoldTurn keeps the open turn open until EndTurn, whatever the answers to its prompts say:
// a turn of the agent's own is running in it. It reports false when no turn is open.
func (s *State) HoldTurn() bool {
	if !s.rt.active() {
		return false
	}
	s.rt.driven = true
	return true
}

// Prompting reports whether a prompt sent in the open turn is still unanswered.
func (s *State) Prompting() bool { return len(s.rt.prompts) > 0 }

// EndTurn ends the turn BeginTurn opened, or lets go of one HoldTurn kept. Prompts sent in it
// keep it open until they are answered too.
func (s *State) EndTurn(status string, failure *session.Failure, usage *session.Usage) {
	rt := s.rt
	if !rt.driven {
		return
	}
	rt.driven = false
	// A user interrupt wins here as it does over a prompt's reply, and so does the failure of a
	// prompt steered into the turn: which of the two endings arrives first is the agent's timing.
	if rt.turnStatus == session.TurnCompleted {
		rt.turnStatus, rt.failure = status, failure
	}
	if usage != nil {
		rt.usage = usage
	}
	if !rt.active() {
		rt.end()
	}
}

// Steerable is nil when in may be steered into the open turn: there is one, it has not been
// interrupted or failed, and it is the turn the service chose.
func (s *State) Steerable(in session.TurnInput) error { return s.rt.steerable(in) }

// Reply answers a request from the agent.
func (s *State) Reply(id json.RawMessage, result Object) {
	s.rt.reply(Object{"id": id, "result": result})
}

// OpenRequest puts a request from the agent to the person, under open.Key or else the
// request's id. The caller has checked Asking. answer turns the person's answer into the result sent back; its error refuses
// the answer and leaves the request open. cancelled is the result sent if the turn ends or is
// interrupted first.
func (s *State) OpenRequest(id json.RawMessage, open *session.RequestOpen, answer func(session.Answer) (Object, error), cancelled Object) {
	rt := s.rt
	if open.Key == "" {
		open.Key = string(id)
	}
	rt.requests[open.Key] = pending{id: id, kind: "extension", answer: answer, cancelled: cancelled}
	rt.finishText()
	rt.out.Send(session.AdapterEvent{Kind: session.EventRequestOpened, Request: open})
}

// OpenPermission puts a session/request_permission to the person for work that is not the open
// turn's: a sub-agent's, shown under the item parent. It stays open across turns, until it is
// answered, CancelRequests(parent) is called or the agent exits. It reports false, having done
// nothing, when params cannot be read.
func (s *State) OpenPermission(id, params json.RawMessage, parent string) bool {
	rt := s.rt
	var p struct {
		ToolCall update
		Options  []permissionOption
	}
	if json.Unmarshal(params, &p) != nil || parent == "" {
		return false
	}
	// The key is this showing of it: the agent may use a request id again.
	open, options := rt.permissionRequest("permission:"+wire.NewUUID(), p.ToolCall, p.Options)
	open.ParentKey = parent
	rt.requests[open.Key] = pending{id: id, kind: "permission", options: options, owner: parent}
	rt.out.Send(session.AdapterEvent{Kind: session.EventRequestOpened, Request: open})
	return true
}

// CancelRequests answers as cancelled, and closes, the requests OpenPermission opened for parent.
func (s *State) CancelRequests(parent string) {
	if parent != "" {
		s.rt.cancelOwned(parent)
	}
}
