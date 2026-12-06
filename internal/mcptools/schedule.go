package mcptools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type AgentScheduleInput struct {
	Machine  string    `json:"machine" jsonschema:"home machine ID or name"`
	Session  string    `json:"session" jsonschema:"permanent named-agent session ID"`
	Action   string    `json:"action" jsonschema:"get to read the schedule and pending wakes; set to save a schedule; cancel to remove the schedule"`
	Schedule *Schedule `json:"schedule,omitempty" jsonschema:"For set, use interval with an RFC3339 first run at and positive integer hours, or daily with HH:MM time and IANA zone. Optional task is the assignment. For a one-off run use agent_wake."`
	Revision *string   `json:"revision,omitempty" jsonschema:"revision returned by get; send on edits to detect intervening changes"`
}

// deviceAgentScheduleInput is agent_schedule on outpost-local, where action get may omit both
// machine and session to list the socket-attributed calling session's pending wakes.
type deviceAgentScheduleInput struct {
	Machine  string    `json:"machine,omitempty" jsonschema:"home machine ID or name; for action get, omit both machine and session to list this session's pending wakes"`
	Session  string    `json:"session,omitempty" jsonschema:"permanent named-agent session ID; for action get, omit both machine and session to list this session's pending wakes"`
	Action   string    `json:"action" jsonschema:"get to read the schedule and pending wakes; set to save a named agent's schedule; cancel to remove a named agent's schedule"`
	Schedule *Schedule `json:"schedule,omitempty" jsonschema:"For set, use interval with an RFC3339 first run at and positive integer hours, or daily with HH:MM time and IANA zone. Optional task is the assignment. For a one-off run use agent_wake."`
	Revision *string   `json:"revision,omitempty" jsonschema:"revision returned by get; send on edits to detect intervening changes"`
}

// Schedule is a named agent's recurring assignment.
type Schedule struct {
	Kind  string `json:"kind"`
	At    string `json:"at,omitempty"`
	Hours int64  `json:"hours,omitempty"`
	Time  string `json:"time,omitempty"`
	Zone  string `json:"zone,omitempty"`
	Task  string `json:"task,omitempty"`
}

// ScheduleState is a named agent's schedule and its pending wakes.
type ScheduleState struct {
	Schedule *Schedule  `json:"schedule"`
	NextAt   *time.Time `json:"nextAt,omitempty"`
	Revision string     `json:"revision"`
	Wakes    []Wake     `json:"wakes"`
}

// Wake is one pending wake. A machine from before several wakes reports its one wake without an id.
type Wake struct {
	ID      string    `json:"id,omitempty"`
	At      time.Time `json:"at"`
	Message string    `json:"message,omitempty"`
}

type AgentScheduleResult struct {
	ScheduleState
	Access string `json:"access,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (s *Tools) deviceAgentSchedule(ctx context.Context, req *mcp.CallToolRequest, in deviceAgentScheduleInput) (*mcp.CallToolResult, AgentScheduleResult, error) {
	if in.Action != "get" && in.Action != "set" && in.Action != "cancel" {
		return nil, AgentScheduleResult{}, errors.New("choose get, set with a schedule, or cancel")
	}
	if in.Action == "get" {
		if (in.Machine == "") != (in.Session == "") {
			return nil, AgentScheduleResult{}, errors.New("pass both machine and session, or omit both to list this session's wakes")
		}
		if in.Machine == "" && in.Session == "" {
			if s.LocalTarget == nil {
				return nil, AgentScheduleResult{}, errors.New("cannot identify the calling session; pass machine and session for a named agent")
			}
			machine, session, ok := s.LocalTarget()
			if !ok || machine == "" || session == "" {
				return nil, AgentScheduleResult{}, errors.New("cannot identify the calling session; pass machine and session for a named agent")
			}
			in.Machine, in.Session = machine, session
		}
	} else if in.Machine == "" || in.Session == "" {
		return nil, AgentScheduleResult{}, errors.New("pass a home machine and permanent session for recurring schedules")
	}
	return s.agentSchedule(ctx, req, AgentScheduleInput{
		Machine:  in.Machine,
		Session:  in.Session,
		Action:   in.Action,
		Schedule: in.Schedule,
		Revision: in.Revision,
	})
}

func (s *Tools) agentSchedule(ctx context.Context, req *mcp.CallToolRequest, in AgentScheduleInput) (*mcp.CallToolResult, AgentScheduleResult, error) {
	var result AgentScheduleResult
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, result, err
	}
	if in.Machine == "" || in.Session == "" {
		return nil, result, errors.New("pass a home machine and permanent session")
	}
	if (in.Action != "get" && in.Action != "set" && in.Action != "cancel") || (in.Action == "set") != (in.Schedule != nil) {
		return nil, result, errors.New("choose get, set with a schedule, or cancel")
	}
	if in.Schedule != nil && in.Schedule.Kind != "daily" && in.Schedule.Kind != "interval" {
		return nil, result, errors.New("choose a daily or interval schedule; for a one-off run use agent_wake with at and a message")
	}
	ctx, cancel := context.WithTimeout(ctx, perHost+15*time.Second)
	defer cancel()
	c, h, early, err := s.reach(ctx, u, in.Machine, true)
	if c == nil {
		result.Access, result.Error = early.Access, early.Error
		return nil, result, err
	}
	defer c.Close()
	var state wire.AgentScheduleState
	if in.Action == "get" {
		err = c.Call(ctx, wire.MethodAgentsGetSchedule, wire.SessionIDParams{SessionID: in.Session}, &state)
	} else {
		err = c.Call(ctx, wire.MethodAgentsSetSchedule, wire.AgentsSetScheduleParams{SessionID: in.Session, Schedule: in.Schedule.wire(),
			Cancel: wire.Ptr(in.Action == "cancel"), Revision: in.Revision}, &state)
	}
	if err == nil {
		result.ScheduleState, err = scheduleStateOf(state)
	}
	if needsSteer(err) {
		return nil, result, readOnlyOn(h)
	}
	var rpcErr *wire.Error
	if in.Schedule != nil && in.Schedule.Kind == "interval" && errors.As(err, &rpcErr) && strings.Contains(rpcErr.Message, "choose once or daily") {
		return nil, result, fmt.Errorf("update Outpost on %s to use hourly schedules", h.Name)
	}
	if errors.As(err, &rpcErr) && (rpcErr.Code == wire.CodeMethodNotFound || (rpcErr.Code == peer.CodeForbidden && (strings.Contains(rpcErr.Message, `"admin" scope`) || strings.Contains(rpcErr.Message, "may only reach sessions")))) {
		return nil, result, fmt.Errorf("update Outpost on %s to manage agent schedules", h.Name)
	}
	return nil, result, err
}

func (sc *Schedule) wire() *wire.AgentScheduleSpec {
	if sc == nil {
		return nil
	}
	return &wire.AgentScheduleSpec{Kind: sc.Kind, At: wire.Opt(sc.At), Hours: wire.Opt(sc.Hours), Time: wire.Opt(sc.Time), Zone: wire.Opt(sc.Zone), Task: wire.Opt(sc.Task)}
}

// scheduleStateOf reads a schedule's state as the host sent it.
func scheduleStateOf(w wire.AgentScheduleState) (ScheduleState, error) {
	out := ScheduleState{Revision: w.Revision}
	if sc := w.Schedule; sc != nil {
		out.Schedule = &Schedule{Kind: sc.Kind, At: wire.Val(sc.At, ""), Hours: wire.Val(sc.Hours, 0), Time: wire.Val(sc.Time, ""), Zone: wire.Val(sc.Zone, ""), Task: wire.Val(sc.Task, "")}
	}
	var err error
	if out.NextAt, err = readTimePtr(w.NextAt); err != nil {
		return ScheduleState{}, err
	}
	out.Wakes = []Wake{}
	for _, wk := range w.Wakes {
		at, err := time.Parse(time.RFC3339Nano, wk.At)
		if err != nil {
			return ScheduleState{}, err
		}
		out.Wakes = append(out.Wakes, Wake{ID: wk.ID, At: at, Message: wire.Val(wk.Message, "")})
	}
	if old, err := readTimePtr(w.WakeAt); err != nil {
		return ScheduleState{}, err
	} else if old != nil && len(w.Wakes) == 0 {
		out.Wakes = append(out.Wakes, Wake{At: *old})
	}
	return out, nil
}
