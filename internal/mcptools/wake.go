package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxWakeMessage matches the machine's limit on a wake's message, in bytes.
const maxWakeMessage = 4 << 10

// AgentWakeInput adds or cancels wakes for a permanent conversation.
type AgentWakeInput struct {
	Action  string `json:"action,omitempty" jsonschema:"list reads pending wakes; omit to add or cancel"`
	Machine string `json:"machine" jsonschema:"home machine ID or name"`
	Session string `json:"session" jsonschema:"permanent named-agent session ID"`
	At      string `json:"at,omitempty" jsonschema:"when to resume, in RFC3339 with time zone; adds a wake"`
	Message string `json:"message,omitempty" jsonschema:"with at: plain text (at most 4 KiB) to deliver after the wake notice; omit for the standard reminder"`
	Cancel  bool   `json:"cancel,omitempty" jsonschema:"remove wakes instead of adding one: the wake named by id, or every pending wake without an id"`
	ID      string `json:"id,omitempty" jsonschema:"with cancel: the wake to remove, as returned when it was added or listed by agent_schedule get"`
}

// deviceAgentWakeInput is agent_wake on outpost-local, where omitting both machine and session
// targets the socket-attributed calling session on this machine.
type deviceAgentWakeInput struct {
	Action  string `json:"action,omitempty" jsonschema:"list reads pending wakes; omit to add or cancel"`
	Machine string `json:"machine,omitempty" jsonschema:"home machine ID or name; omit both machine and session to target this session"`
	Session string `json:"session,omitempty" jsonschema:"permanent named-agent session ID; omit both machine and session to target this session"`
	At      string `json:"at,omitempty" jsonschema:"when to resume, in RFC3339 with time zone; adds a wake"`
	Message string `json:"message,omitempty" jsonschema:"with at: plain text (at most 4 KiB) to deliver after the wake notice; omit for the standard reminder"`
	Cancel  bool   `json:"cancel,omitempty" jsonschema:"remove wakes instead of adding one: the wake named by id, or every pending wake without an id"`
	ID      string `json:"id,omitempty" jsonschema:"with cancel: the wake to remove, as returned when it was added or listed by agent_schedule get"`
}

type AgentWakeResult struct {
	Wakes     []wire.AgentWake `json:"wakes,omitempty"`
	ID        string           `json:"id,omitempty"`
	At        *time.Time       `json:"at,omitempty"`
	Cancelled *int64           `json:"cancelled,omitempty"`
	Access    string           `json:"access,omitempty"`
	Error     string           `json:"error,omitempty"`
}

func (s *Tools) deviceAgentWake(ctx context.Context, req *mcp.CallToolRequest, in deviceAgentWakeInput) (*mcp.CallToolResult, AgentWakeResult, error) {
	if (in.Machine == "") != (in.Session == "") {
		return nil, AgentWakeResult{}, errors.New("pass both machine and session, or omit both to target this session")
	}
	if in.Machine == "" && in.Session == "" {
		var err error
		if in.Machine, in.Session, err = s.callingSession(); err != nil {
			return nil, AgentWakeResult{}, err
		}
	}
	return s.agentWake(ctx, req, AgentWakeInput(in))
}

// callingSession is this machine and the session outpost-local attributed the caller to.
func (s *Tools) callingSession() (machine, session string, err error) {
	if s.LocalTarget != nil {
		if m, sess, ok := s.LocalTarget(); ok && m != "" && sess != "" {
			return m, sess, nil
		}
	}
	return "", "", errors.New("cannot identify the calling session; pass machine and session for a named agent")
}

func (s *Tools) agentWake(ctx context.Context, req *mcp.CallToolRequest, in AgentWakeInput) (*mcp.CallToolResult, AgentWakeResult, error) {
	var result AgentWakeResult
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, result, err
	}
	if in.Action == "list" {
		if in.Machine == "" || in.Session == "" || in.At != "" || in.Cancel || in.ID != "" || in.Message != "" {
			return nil, result, errors.New("list needs only machine and session")
		}
		ctx, cancel := context.WithTimeout(ctx, perHost)
		defer cancel()
		c, h, early, err := s.reach(ctx, u, in.Machine, true)
		if c == nil {
			result.Access, result.Error = early.Access, early.Error
			return nil, result, err
		}
		defer c.Close()
		var state wire.WakesResult
		err = c.Call(ctx, wire.MethodAgentsListWakes, wire.SessionIDParams{SessionID: in.Session}, &state)
		if needsSteer(err) {
			return nil, result, readOnlyOn(h)
		}
		result.Wakes = state.Wakes
		return nil, result, err
	}
	if in.Action != "" {
		return nil, result, errors.New("choose action list, or omit action to add or cancel")
	}
	if in.Machine == "" || in.Session == "" || (in.At == "") != in.Cancel {
		return nil, result, errors.New("pass the machine, permanent session and either at or cancel")
	}
	if in.Cancel && in.Message != "" {
		return nil, result, errors.New("a message goes with at, not cancel")
	}
	if !in.Cancel && in.ID != "" {
		return nil, result, errors.New("an id goes with cancel; at adds a new wake")
	}
	if len(in.Message) > maxWakeMessage || !utf8.ValidString(in.Message) {
		return nil, result, errors.New("message must be plain text of at most 4 KiB")
	}
	var at *time.Time
	if !in.Cancel {
		due, err := time.Parse(time.RFC3339Nano, in.At)
		if err != nil {
			return nil, result, errors.New("at must be RFC3339 with a time zone")
		}
		at = &due
	}
	ctx, cancel := context.WithTimeout(ctx, perHost+15*time.Second)
	defer cancel()
	c, h, early, err := s.reach(ctx, u, in.Machine, true)
	if c == nil {
		result.Access, result.Error = early.Access, early.Error
		return nil, result, err
	}
	defer c.Close()
	tooOld := fmt.Errorf("update Outpost on %s to schedule named-agent wakes", h.Name)
	// A machine from before several wakes would replace its one wake, or cancel it whatever the
	// id. It is the one whose schedule leaves out the wakes list.
	if err = multipleWakes(ctx, c, in.Session); err == nil {
		var set wire.AgentsSetWakeResult
		err = c.Call(ctx, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{At: wire.TimePtr(at), Message: wire.Opt(in.Message), Cancel: wire.Ptr(in.Cancel), ID: wire.Opt(in.ID), SessionID: in.Session}, &set)
		if err == nil {
			result.At, err = readTimePtr(set.At)
			result.ID, result.Cancelled = wire.Val(set.ID, ""), set.Cancelled
		}
	}
	if err != nil {
		if needsSteer(err) {
			return nil, result, readOnlyOn(h)
		}
		if errors.Is(err, errSingleWake) || agentsTooOld(err) {
			return nil, result, tooOld
		}
		return nil, result, err
	}
	return nil, result, nil
}

var errSingleWake = errors.New("this machine keeps one wake per agent")

// multipleWakes asks the machine whether it keeps several wakes per agent: one that does lists
// them with the agent's schedule. An error about the session itself is left to agents.setWake.
func multipleWakes(ctx context.Context, c Conn, session string) error {
	var state map[string]json.RawMessage
	if err := c.Call(ctx, wire.MethodAgentsListWakes, wire.SessionIDParams{SessionID: session}, &state); err == nil {
		return nil
	} else {
		var rpcErr *wire.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != wire.CodeMethodNotFound {
			return err
		}
	}
	if err := c.Call(ctx, wire.MethodAgentsGetSchedule, wire.SessionIDParams{SessionID: session}, &state); err != nil {
		var rpcErr *wire.Error
		if errors.As(err, &rpcErr) && rpcErr.Code == wire.CodeNotFound {
			return nil
		}
		return err
	}
	if _, ok := state["wakes"]; !ok {
		return errSingleWake
	}
	return nil
}
