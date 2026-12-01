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
	Machine  string              `json:"machine" jsonschema:"home machine ID or name"`
	Session  string              `json:"session" jsonschema:"permanent named-agent session ID"`
	Action   string              `json:"action" jsonschema:"get to read the schedule and temporary wake; set to save a schedule; cancel to remove the schedule"`
	Schedule *wire.AgentSchedule `json:"schedule,omitempty" jsonschema:"for set: kind once with RFC3339 at, or daily with time HH:MM and IANA zone; optional task is the assignment to run"`
	Revision *string             `json:"revision,omitempty" jsonschema:"revision returned by get; send on edits to detect intervening changes"`
}

type AgentScheduleResult struct {
	wire.ScheduleState
	Access     string `json:"access,omitempty"`
	ApproveURL string `json:"approveUrl,omitempty"`
	Error      string `json:"error,omitempty"`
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
	c, h, ask, early, err := s.reach(ctx, req, u, in.Machine, peer.ScopeSteer)
	if c == nil {
		result.Access, result.ApproveURL, result.Error = early.Access, early.ApproveURL, early.Error
		return ask, result, err
	}
	defer c.Close()
	method := "agents.getSchedule"
	args := map[string]any{"sessionId": in.Session}
	if in.Action != "get" {
		method = "agents.setSchedule"
		args["schedule"] = in.Schedule
		args["cancel"] = in.Action == "cancel"
		args["revision"] = in.Revision
	}
	err = c.Call(ctx, method, args, &result.ScheduleState)
	if needsSteer(err) {
		ask, a, err := s.askSteer(ctx, c, u, req, h)
		return ask, AgentScheduleResult{Access: a.Access, ApproveURL: a.ApproveURL, Error: "Choose View and steer sessions for this machine to manage schedules."}, err
	}
	var rpcErr *wire.Error
	if errors.As(err, &rpcErr) && (rpcErr.Code == wire.CodeMethodNotFound || (rpcErr.Code == peer.CodeForbidden && (strings.Contains(rpcErr.Message, `"admin" scope`) || strings.Contains(rpcErr.Message, "may only reach sessions")))) {
		return nil, result, fmt.Errorf("update Outpost on %s to manage agent schedules", h.Name)
	}
	return nil, result, err
}
