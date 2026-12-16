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

// AgentDeleteInput deletes a named agent in two calls: one to see what would go, one to confirm it.
type AgentDeleteInput struct {
	Machine  string `json:"machine" jsonschema:"home machine ID or name"`
	Session  string `json:"session" jsonschema:"the named agent's permanent session ID"`
	Confirm  string `json:"confirm,omitempty" jsonschema:"the agent's exact name, to delete it; leave out to see what would be deleted"`
	Revision string `json:"revision,omitempty" jsonschema:"with confirm: the revision the call without confirm returned"`
}

type AgentDeleteResult struct {
	MachineID string               `json:"machineId,omitempty"`
	SessionID string               `json:"sessionId,omitempty"`
	Name      string               `json:"name,omitempty"`
	Job       string               `json:"job,omitempty"`
	Harness   string               `json:"harness,omitempty"`
	Revision  string               `json:"revision,omitempty" jsonschema:"pass with confirm to delete this agent as shown"`
	Schedules []wire.NamedSchedule `json:"schedules,omitempty"`
	Wakes     []wire.AgentWake     `json:"wakes,omitempty"`
	Schedule  *ScheduleState       `json:"schedule,omitempty" jsonschema:"the schedule and pending wakes deleting cancels"`
	Deleted   bool                 `json:"deleted" jsonschema:"true only once the agent is gone"`
	Next      string               `json:"next,omitempty"`
	Access    string               `json:"access,omitempty"`
	Error     string               `json:"error,omitempty"`
}

func (s *Tools) agentDelete(ctx context.Context, req *mcp.CallToolRequest, in AgentDeleteInput) (*mcp.CallToolResult, AgentDeleteResult, error) {
	var result AgentDeleteResult
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, result, err
	}
	in.Machine, in.Session = strings.TrimSpace(in.Machine), strings.TrimSpace(in.Session)
	if in.Machine == "" || in.Session == "" {
		return nil, result, errors.New("pass the agent's home machine and permanent session ID")
	}
	if (in.Confirm == "") != (in.Revision == "") {
		return nil, result, errors.New("to delete, pass both confirm (the agent's exact name) and the revision from a call without them; to look first, pass neither")
	}
	ctx, cancel := context.WithTimeout(ctx, perHost+5*time.Second)
	defer cancel()
	c, h, early, err := s.reach(ctx, u, in.Machine, true)
	if c == nil {
		result.MachineID, result.Access, result.Error = h.ID, early.Access, early.Error
		return nil, result, err
	}
	defer c.Close()
	fail := func(err error) (*mcp.CallToolResult, AgentDeleteResult, error) {
		var rpcErr *wire.Error
		switch {
		case needsSteer(err):
			return nil, AgentDeleteResult{}, readOnlyOn(h)
		case errors.As(err, &rpcErr) && (rpcErr.Code == wire.CodeMethodNotFound || (rpcErr.Code == peer.CodeForbidden && strings.Contains(rpcErr.Message, `"admin" scope`))):
			return nil, AgentDeleteResult{}, fmt.Errorf("update Outpost on %s to delete agents from Outpost MCP, or delete it under Agents in the Outpost web app", h.Name)
		case errors.As(err, &rpcErr) && rpcErr.Code == wire.CodeConflict:
			return nil, AgentDeleteResult{}, errors.New("the agent changed since you looked: call agent_delete without confirm again, and check it is still the one to delete")
		case errors.As(err, &rpcErr) && rpcErr.Code == wire.CodeNotFound:
			return nil, AgentDeleteResult{}, errors.New("no named agent has that session ID on " + h.Name + "; nothing was deleted")
		}
		return nil, AgentDeleteResult{}, err
	}
	var p wire.AgentProfile
	if err := c.Call(ctx, wire.MethodAgentsReadDefinition, wire.AgentIDParams{ID: in.Session}, &p); err != nil {
		return fail(err)
	}
	if p.Revision == nil {
		// A standalone definition, not a named agent: not this tool's to remove.
		return nil, result, errors.New("no named agent has that session ID on " + h.Name + "; nothing was deleted")
	}
	result = AgentDeleteResult{MachineID: h.ID, SessionID: in.Session, Name: wire.Val(p.Name, ""), Job: wire.Val(p.Job, ""),
		Harness: string(wire.Val(p.Harness, "")), Revision: *p.Revision}
	if in.Confirm == "" {
		var schedules wire.NamedSchedulesResult
		if err := c.Call(ctx, wire.MethodAgentsListSchedules, wire.SessionIDParams{SessionID: in.Session}, &schedules); err == nil {
			result.Schedules = schedules.Schedules
			var wakes wire.WakesResult
			if err := c.Call(ctx, wire.MethodAgentsListWakes, wire.SessionIDParams{SessionID: in.Session}, &wakes); err != nil {
				return fail(err)
			}
			result.Wakes = wakes.Wakes
		} else {
			var state wire.AgentScheduleState
			if err := c.Call(ctx, wire.MethodAgentsGetSchedule, wire.SessionIDParams{SessionID: in.Session}, &state); err == nil {
				if st, err := scheduleStateOf(state); err == nil {
					result.Schedule = &st
				}
			}
		}
		result.Next = "Nothing was deleted. Only if the user asked to delete this agent, call agent_delete again with confirm set to its exact name and this revision."
		return nil, result, nil
	}
	if in.Confirm != result.Name {
		return nil, AgentDeleteResult{}, fmt.Errorf("confirm must be this agent's exact name, %q; nothing was deleted", result.Name)
	}
	if in.Revision != result.Revision {
		return fail(&wire.Error{Code: wire.CodeConflict})
	}
	// The machine checks the revision again under its lock, so a rename or edit in between refuses.
	if err := c.Call(ctx, wire.MethodAgentsDelete, wire.AgentIDParams{ID: in.Session, Revision: &in.Revision}, nil); err != nil {
		return fail(err)
	}
	result.Deleted, result.Revision = true, ""
	return nil, result, nil
}
