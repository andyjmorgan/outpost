package mcpserver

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
	Action   string    `json:"action" jsonschema:"get to read the schedule and temporary wake; set to save a schedule; cancel to remove the schedule"`
	Schedule *Schedule `json:"schedule,omitempty" jsonschema:"for set: kind once with RFC3339 at, or daily with time HH:MM and IANA zone; optional task is the assignment to run"`
	Revision *string   `json:"revision,omitempty" jsonschema:"revision returned by get; send on edits to detect intervening changes"`
}

// Schedule is a named agent's standing assignment.
type Schedule struct {
	Kind string `json:"kind"`
	At   string `json:"at,omitempty"`
	Time string `json:"time,omitempty"`
	Zone string `json:"zone,omitempty"`
	Task string `json:"task,omitempty"`
}

// ScheduleState is a named agent's schedule and its temporary wake.
type ScheduleState struct {
	Schedule *Schedule  `json:"schedule"`
	NextAt   *time.Time `json:"nextAt,omitempty"`
	Revision string     `json:"revision"`
	WakeAt   *time.Time `json:"wakeAt,omitempty"`
}

type AgentScheduleResult struct {
	ScheduleState
	Access string `json:"access,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (s *Server) agentSchedule(ctx context.Context, req *mcp.CallToolRequest, in AgentScheduleInput) (*mcp.CallToolResult, AgentScheduleResult, error) {
	var result AgentScheduleResult
	u, err := userOf(req)
	if err != nil {
		return nil, result, err
	}
	if in.Machine == "" || in.Session == "" {
		return nil, result, errors.New("pass a home machine and permanent session")
	}
	if (in.Action != "get" && in.Action != "set" && in.Action != "cancel") || (in.Action == "set") != (in.Schedule != nil) {
		return nil, result, errors.New("choose get, set with a schedule, or cancel")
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
	if errors.As(err, &rpcErr) && (rpcErr.Code == wire.CodeMethodNotFound || (rpcErr.Code == peer.CodeForbidden && (strings.Contains(rpcErr.Message, `"admin" scope`) || strings.Contains(rpcErr.Message, "may only reach sessions")))) {
		return nil, result, fmt.Errorf("update Outpost on %s to manage agent schedules", h.Name)
	}
	return nil, result, err
}

func (sc *Schedule) wire() *wire.AgentScheduleSpec {
	if sc == nil {
		return nil
	}
	return &wire.AgentScheduleSpec{Kind: sc.Kind, At: wire.Opt(sc.At), Time: wire.Opt(sc.Time), Zone: wire.Opt(sc.Zone), Task: wire.Opt(sc.Task)}
}

// scheduleStateOf reads a schedule's state as the host sent it.
func scheduleStateOf(w wire.AgentScheduleState) (ScheduleState, error) {
	out := ScheduleState{Revision: w.Revision}
	if sc := w.Schedule; sc != nil {
		out.Schedule = &Schedule{Kind: sc.Kind, At: wire.Val(sc.At, ""), Time: wire.Val(sc.Time, ""), Zone: wire.Val(sc.Zone, ""), Task: wire.Val(sc.Task, "")}
	}
	var err error
	if out.NextAt, err = readTimePtr(w.NextAt); err != nil {
		return ScheduleState{}, err
	}
	out.WakeAt, err = readTimePtr(w.WakeAt)
	return out, err
}
