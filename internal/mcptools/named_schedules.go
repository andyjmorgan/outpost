package mcptools

import (
	"context"
	"errors"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type NamedSchedulesInput struct {
	Machine    string                   `json:"machine" jsonschema:"home machine ID or name"`
	Session    string                   `json:"session" jsonschema:"permanent named-agent session ID"`
	Action     string                   `json:"action" jsonschema:"list, get, create, update, pause, resume, remove"`
	ScheduleID string                   `json:"schedule_id,omitempty" jsonschema:"stable schedule ID; required except list and create"`
	Revision   string                   `json:"revision,omitempty" jsonschema:"definition revision from list; required for every edit"`
	RequestID  string                   `json:"request_id,omitempty" jsonschema:"unique request ID for a mutation; reuse unchanged when retrying"`
	Spec       *wire.NamedScheduleSpec  `json:"spec,omitempty" jsonschema:"complete definition for create; daily, interval or weekly and whenDue wait or skip"`
	Patch      *wire.NamedSchedulePatch `json:"patch,omitempty" jsonschema:"fields to change for update; omitted fields stay unchanged"`
}

func (s *Tools) namedSchedules(ctx context.Context, req *mcp.CallToolRequest, in NamedSchedulesInput) (*mcp.CallToolResult, map[string]any, error) {
	if in.Machine == "" || in.Session == "" {
		return nil, nil, errors.New("pass the home machine and permanent session")
	}
	method := "agents.listSchedules"
	var params any = wire.SessionIDParams{SessionID: in.Session}
	if in.Action != "list" && in.Action != "get" {
		if in.RequestID == "" {
			return nil, nil, errors.New("pass request_id and reuse it for retries")
		}
		if in.Action != "create" && (in.ScheduleID == "" || in.Revision == "") {
			return nil, nil, errors.New("pass schedule_id and the revision returned by list")
		}
		p := wire.ScheduleMutationParams{SessionID: in.Session, ID: wire.Opt(in.ScheduleID), Revision: wire.Opt(in.Revision), RequestID: in.RequestID, Spec: in.Spec, Patch: in.Patch}
		switch in.Action {
		case "create":
			method = "agents.createSchedule"
		case "update":
			method = "agents.updateSchedule"
		case "pause", "resume":
			method = "agents.updateSchedule"
			p.Patch = &wire.NamedSchedulePatch{Paused: wire.Ptr(in.Action == "pause")}
		case "remove":
			method = "agents.deleteSchedule"
		default:
			return nil, nil, errors.New("choose list, get, create, update, pause, resume or remove")
		}
		params = p
	} else if in.Action == "get" && in.ScheduleID == "" {
		return nil, nil, errors.New("pass schedule_id")
	}
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, perHost+15*time.Second)
	defer cancel()
	c, h, early, err := s.reach(ctx, u, in.Machine, true)
	if c == nil {
		return nil, map[string]any{"access": early.Access, "error": early.Error}, err
	}
	defer c.Close()
	var result map[string]any
	err = c.Call(ctx, method, params, &result)
	if needsSteer(err) {
		return nil, nil, readOnlyOn(h)
	}
	if err == nil && in.Action == "get" {
		list, _ := result["schedules"].([]any)
		for _, v := range list {
			a, ok := v.(map[string]any)
			if ok && a["id"] == in.ScheduleID {
				return nil, a, nil
			}
		}
		return nil, nil, errors.New("schedule not found")
	}
	return nil, result, err
}

type ScheduleRunsInput struct {
	Machine    string `json:"machine" jsonschema:"home machine ID or name"`
	Session    string `json:"session" jsonschema:"permanent named-agent session ID"`
	Action     string `json:"action" jsonschema:"list, get, cancel-queued; cancellation never interrupts active work"`
	ScheduleID string `json:"schedule_id,omitempty"`
	RunID      string `json:"run_id,omitempty"`
	Revision   string `json:"revision,omitempty" jsonschema:"run revision required for cancel-queued"`
	Before     int64  `json:"before,omitempty" jsonschema:"pagination cursor returned by list"`
	Limit      int64  `json:"limit,omitempty" jsonschema:"1–100, default 50"`
}

func (s *Tools) scheduleRuns(ctx context.Context, req *mcp.CallToolRequest, in ScheduleRunsInput) (*mcp.CallToolResult, map[string]any, error) {
	if in.Machine == "" || in.Session == "" {
		return nil, nil, errors.New("pass machine and session")
	}
	method := "agents.listScheduleRuns"
	switch in.Action {
	case "list":
	case "get":
		method = "agents.getScheduleRun"
		if in.RunID == "" {
			return nil, nil, errors.New("pass run_id")
		}
	case "cancel-queued":
		method = "agents.cancelScheduleRun"
		if in.RunID == "" || in.Revision == "" {
			return nil, nil, errors.New("pass run_id and revision")
		}
	default:
		return nil, nil, errors.New("choose list, get or cancel-queued")
	}
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, perHost+15*time.Second)
	defer cancel()
	c, h, early, err := s.reach(ctx, u, in.Machine, true)
	if c == nil {
		return nil, map[string]any{"access": early.Access, "error": early.Error}, err
	}
	defer c.Close()
	var result map[string]any
	err = c.Call(ctx, method, wire.ScheduleRunsParams{SessionID: in.Session, ScheduleID: wire.Opt(in.ScheduleID), ID: wire.Opt(in.RunID), Revision: wire.Opt(in.Revision), Before: wire.Opt(in.Before), Limit: wire.Opt(in.Limit)}, &result)
	if needsSteer(err) {
		return nil, nil, readOnlyOn(h)
	}
	return nil, result, err
}
