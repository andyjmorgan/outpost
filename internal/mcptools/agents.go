package mcptools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type AgentCreateInput struct {
	Machine     string  `json:"machine" jsonschema:"home machine ID or name from machines_list"`
	Name        string  `json:"name" jsonschema:"display name for the agent"`
	Job         string  `json:"job" jsonschema:"short description of the agent's job"`
	Harness     string  `json:"harness" jsonschema:"claude, codex, antigravity, grok, opencode or pi: one machines_list shows on the machine"`
	Prompt      string  `json:"prompt" jsonschema:"standing instructions for the agent, preserved verbatim"`
	IconURL     string  `json:"iconUrl,omitempty" jsonschema:"optional icon URL (HTTPS or a URL on the Outpost site)"`
	RequestKey  string  `json:"requestKey,omitempty" jsonschema:"stable creation key for this connection on this machine; defaults to the name. Reuse it for retries, or choose another to create a second agent with the same name"`
	Permissions string  `json:"permissions,omitempty" jsonschema:"full-access (the default), auto, accept-edits or ask; pass one only when the user chose it"`
	Folder      *string `json:"folder,omitempty" jsonschema:"actual working folder: an absolute path on the home machine; omitted or empty uses its user's home. Requires Agent migration"`
	Model       *string `json:"model,omitempty" jsonschema:"model for this harness; omitted or empty uses its default"`
}

type AgentCreated struct {
	MachineID   string `json:"machineId,omitempty"`
	SessionID   string `json:"sessionId,omitempty" jsonschema:"permanent chat and agent ID; pass it as session to session_send or session_read"`
	Name        string `json:"name,omitempty"`
	ChatURL     string `json:"chatUrl,omitempty"`
	Permissions string `json:"permissions,omitempty" jsonschema:"the agent's permission mode, which its scheduled and woken runs use: full-access unless another was asked for or the machine does not allow it"`
	Note        string `json:"note,omitempty" jsonschema:"why the agent did not get full access"`
	Access      string `json:"access,omitempty"`
	Error       string `json:"error,omitempty"`
}

// refusesMode reports a machine from before agents.create took a mode.
func refusesMode(err error) bool {
	var rpcErr *wire.Error
	return errors.As(err, &rpcErr) && rpcErr.Code == wire.CodeBadParams && strings.Contains(rpcErr.Message, "run settings belong to the profile editor")
}

func (s *Tools) agentCreate(ctx context.Context, req *mcp.CallToolRequest, in AgentCreateInput) (*mcp.CallToolResult, AgentCreated, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, AgentCreated{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if strings.TrimSpace(in.Machine) == "" || in.Name == "" || strings.TrimSpace(in.Job) == "" || strings.TrimSpace(in.Prompt) == "" {
		return nil, AgentCreated{}, errors.New("pass a home machine, name, job and standing prompt")
	}
	if in.RequestKey == "" {
		in.RequestKey = in.Name
	}
	if err := agentFolder(in.Folder); err != nil {
		return nil, AgentCreated{}, err
	}
	// An agent runs unattended, so unless told otherwise it starts in full access: one that asks
	// stalls at its first prompt with nobody there. Steering, which creating needs, allows it.
	explicit := in.Permissions != ""
	if !explicit {
		in.Permissions = "full-access"
	} else if !slices.Contains(startModes, in.Permissions) {
		return nil, AgentCreated{}, fmt.Errorf("permissions is one of %s", strings.Join(startModes, ", "))
	}
	// Creating also fetches the shared Outpost prompt, with its own 15-second deadline.
	ctx, cancel := context.WithTimeout(ctx, perHost+20*time.Second)
	defer cancel()
	a, err := s.Gate(ctx, u, true)
	if err != nil {
		return nil, AgentCreated{}, err
	}
	if err := a.harness(in.Harness); err != nil {
		return nil, AgentCreated{}, err
	}
	c, h, early, err := s.reachGated(ctx, u, in.Machine)
	if c == nil {
		return nil, AgentCreated{MachineID: h.ID, Access: early.Access, Error: early.Error}, err
	}
	defer c.Close()
	if in.Folder != nil || in.Model != nil {
		if err := agentSettingsSupported(ctx, c, h); err != nil {
			return nil, AgentCreated{}, err
		}
	}
	note := ""
	// The MCP service handles the private prompt, then sends it over the encrypted channel.
	// Machine selection is already complete and the host derives the permanent ID.
	var created wire.Session
	create := func(mode string) error {
		// A map rather than wire.AgentProfile: that writes its fields in the schema's order, and this
		// request has always gone with its keys sorted. The host reads either.
		args := map[string]string{"name": in.Name, "job": in.Job, "harness": in.Harness, "prompt": in.Prompt, "iconUrl": in.IconURL, "requestKey": in.RequestKey}
		if in.Folder != nil {
			args["cwd"] = *in.Folder
		}
		if in.Model != nil {
			args["model"] = *in.Model
		}
		if mode != "" {
			// Without a mode the machine chooses: the most permissive it allows this key, or Ask on
			// an Outpost from before that choice.
			args["mode"] = mode
		}
		return c.Call(ctx, wire.MethodAgentsCreate, args, &created)
	}
	err = create(in.Permissions)
	if err != nil {
		// Nothing was created. Either this key may not give full access on the machine, or the
		// machine's Outpost predates modes on agents.create.
		switch {
		case needsTerminal(err) && !explicit:
			note = "Outpost MCP cannot give full access on " + h.Name + ": its Outpost is out of date"
			err = create("")
		case needsTerminal(err):
			return nil, AgentCreated{}, noFullAccessOn(h)
		case refusesMode(err) && (!explicit || in.Permissions == "ask"):
			note = "update Outpost on " + h.Name + " to start agents in full access"
			err = create("")
		case refusesMode(err):
			return nil, AgentCreated{}, fmt.Errorf("update Outpost on %s to choose a new agent's permissions", h.Name)
		}
	}
	if err != nil {
		var rpcErr *wire.Error
		if errors.As(err, &rpcErr) {
			switch {
			case needsSteer(err):
				return nil, AgentCreated{}, readOnlyOn(h)
			case rpcErr.Code == wire.CodeMethodNotFound || (rpcErr.Code == peer.CodeForbidden && strings.Contains(rpcErr.Message, `"admin" scope`)):
				return nil, AgentCreated{}, fmt.Errorf("update Outpost on %s to a version that supports agent_create", h.Name)
			}
		}
		return nil, AgentCreated{}, err
	}
	if explicit || created.Mode == wire.SessionModeFullAccess {
		// Chosen, or full access after all: a retry can find the agent already made.
		note = ""
	} else if note != "" {
		note = "started in " + string(created.Mode) + ": " + note
	}
	return nil, AgentCreated{MachineID: h.ID, SessionID: created.ID, Name: in.Name, Permissions: string(created.Mode), Note: note,
		ChatURL: strings.TrimRight(s.WebURL, "/") + "/agents/" + url.PathEscape(h.ID) + "/" + url.PathEscape(created.ID)}, nil
}
