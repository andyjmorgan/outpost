package agent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/andyjmorgan/outpost/internal/agentprompt"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

var definitionID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

var rgbColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

const promptDivider = agentprompt.Divider

type definitionRequest struct {
	ID     string
	Prompt string
}

func definitionPath(root, id string) (string, error) {
	if !definitionID.MatchString(id) {
		return "", wire.Errorf(wire.CodeBadParams, "invalid agent id")
	}
	return filepath.Join(root, "agents", id, "AGENT.md"), nil
}

// profileRequest is an agents.create, agents.saveProfile or agents.saveDefinition as the
// handlers work with it.
type profileRequest struct {
	definitionRequest
	session.AgentSettings
	// RequestKey scopes a create retry to the authenticated caller on this machine.
	RequestKey string
}

func profileFromWire(p *wire.AgentProfile) *profileRequest {
	return &profileRequest{
		definitionRequest: definitionRequest{ID: wire.Val(p.ID, ""), Prompt: p.Prompt},
		AgentSettings: session.AgentSettings{Cwd: p.Cwd, Name: wire.Val(p.Name, ""), Job: wire.Val(p.Job, ""), IconURL: wire.Val(p.IconURL, ""), IconColor: p.IconColor,
			Harness: string(wire.Val(p.Harness, "")), Revision: wire.Val(p.Revision, ""), Mode: string(wire.Val(p.Mode, "")), Plan: p.Plan, Model: p.Model},
		RequestKey: wire.Val(p.RequestKey, ""),
	}
}

// Prepare the complete file next to its destination. Publishing is one rename.
func stageDocument(path, doc string) (string, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".prompt-*")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(doc)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func restoreDocument(root, id, doc string) error {
	path, err := definitionPath(root, id)
	if err != nil {
		return err
	}
	if data, err := os.ReadFile(path); err == nil && string(data) == doc {
		return nil
	}
	tmp, err := stageDocument(path, doc)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, path)
}

// scopeAdmin is peer.ScopeAdmin: a caller holding it edits every part of a profile.
const scopeAdmin = "admin"

// promptOnly holds an agents.saveProfile from a caller without the admin scope (the Outpost MCP
// key) to the standing prompt and name of an existing named agent, at the revision it read. A
// rename keeps the agent's id, permanent chat, schedule and wakes. The profile's job, icon,
// harness and run settings stay as stored: run settings decide what the agent may do on the
// machine, which is the owner's call. Fields it leaves out are taken from the stored profile;
// any it sends must match it.
func promptOnly(ctx context.Context, svc *session.Service, p *profileRequest) error {
	if p.Revision == "" {
		return wire.Errorf(wire.CodeBadParams, "send the revision you read; only an existing named agent's standing prompt can change")
	}
	sess, _, err := svc.ReadAgent(ctx, p.ID)
	if err != nil {
		return err
	}
	if sess == nil {
		return wire.Errorf(wire.CodeNotFound, "this agent no longer exists")
	}
	model := wire.Val(sess.Model, "")
	keep := func(field *string, stored string) bool {
		if *field == "" {
			*field = stored
		}
		return *field == stored
	}
	if p.Name = strings.TrimSpace(p.Name); p.Name == "" {
		p.Name = *sess.Title
	}
	if (p.Cwd != nil && *p.Cwd != sess.Cwd) || !keep(&p.Job, sess.Agent.Job) || !keep(&p.IconURL, sess.Agent.IconURL) || !keep(&p.Harness, sess.Harness) ||
		(p.IconColor != nil && *p.IconColor != sess.Agent.IconColor) || !keep(&p.Mode, sess.Mode) || (p.Plan != nil && *p.Plan != sess.Plan) || (p.Model != nil && *p.Model != model) {
		return wire.Errorf(403, "only the standing prompt and name can change without the admin scope; edit the rest of the profile in the Outpost web app")
	}
	return nil
}

// agentStartMode is the mode a new named agent starts in when its creator names none: the most
// permissive the machine offers for its harness and the caller may give, full access where it
// can. An agent runs unattended, so one that asks stalls at its first prompt with nobody there.
func agentStartMode(offered []wire.SessionMode, fullAccess bool) string {
	for _, m := range offered {
		if m != wire.SessionModeFullAccess || fullAccess {
			return string(m)
		}
	}
	return session.ModeAsk
}

func (p *profileRequest) validate(profile bool) error {
	if strings.TrimSpace(p.Prompt) == "" {
		return wire.Errorf(wire.CodeBadParams, "standing prompt is required")
	}
	if profile {
		p.Name, p.Job = strings.TrimSpace(p.Name), strings.TrimSpace(p.Job)
		if p.Name == "" || p.Job == "" {
			return wire.Errorf(wire.CodeBadParams, "name and job are required")
		}
		if p.IconColor != nil && *p.IconColor != "" && !rgbColor.MatchString(*p.IconColor) {
			return wire.Errorf(wire.CodeBadParams, "use a six-digit hex icon color, such as #4f735d")
		}
		if p.IconURL != "" {
			u, err := url.Parse(p.IconURL)
			if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
				return wire.Errorf(wire.CodeBadParams, "use an HTTP or HTTPS icon URL")
			}
		}
	}
	return nil
}

func registerDefinitions(router *rpc.Router, root, home string, svc *session.Service, host *Agent) {
	// Serialize file publication with the corresponding database commit. Edits carry the
	// revision the user actually opened.
	var mu sync.Mutex
	save := func(c *rpc.Call, p *profileRequest, profile bool) (any, error) {
		path, err := definitionPath(root, p.ID)
		if err != nil {
			return nil, err
		}
		if err := p.validate(profile); err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		// The shared part is this build's own: never text the control plane sent, which would
		// let the relay write instructions into every named agent.
		doc := agentprompt.Stable + promptDivider + p.Prompt
		if c.Method == wire.MethodAgentsCreate {
			existing, saved, err := svc.ReadAgent(c.Ctx, p.ID)
			if err != nil {
				return nil, err
			}
			if existing != nil {
				_, prompt, _ := strings.Cut(saved, promptDivider)
				if *existing.Title != p.Name || existing.Harness != p.Harness || existing.Agent.Job != p.Job || existing.Agent.IconURL != p.IconURL || existing.Agent.IconColor != wire.Val(p.IconColor, "") || prompt != p.Prompt {
					return nil, wire.Errorf(wire.CodeConflict, "this creation key already has an agent; open its chat or choose a new requestKey")
				}
				if err := restoreDocument(root, p.ID, saved); err != nil {
					return nil, err
				}
				return existing.Wire(), nil
			}
			// A standalone definition can predate the profile with this ID.
			if _, err := os.Lstat(path); err == nil {
				return nil, wire.Errorf(wire.CodeConflict, "this creation key is in use; choose another requestKey")
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		tmp, err := stageDocument(path, doc)
		if err != nil {
			return nil, err
		}
		defer os.Remove(tmp)
		var result any = wire.EmptyResult{}
		if profile {
			var sess *session.Session
			if sess, err = svc.SaveAgent(c.Ctx, p.ID, home, p.AgentSettings, doc); err == nil {
				result = sess.Wire()
			}
		} else if svc != nil {
			sess, _, readErr := svc.ReadAgent(c.Ctx, p.ID)
			if readErr != nil {
				return nil, readErr
			}
			if sess != nil {
				return nil, wire.Errorf(wire.CodeConflict, "use the profile editor to update a named agent")
			}
		}
		if err != nil {
			return nil, session.WireError(err)
		}
		// If the device stops here, startup restores AGENT.md from this revision.
		if err := os.Rename(tmp, path); err != nil {
			return nil, err
		}
		return result, nil
	}
	router.Handle(wire.MethodAgentsSaveDefinition, rpc.Typed(func(c *rpc.Call, p *wire.AgentProfile) (any, error) {
		return save(c, profileFromWire(p), false)
	}), false)
	if svc != nil {
		registerAgentTransfers(router, root, home, svc, host, &mu)
		router.Handle(wire.MethodAgentsCreate, rpc.Typed(func(c *rpc.Call, in *wire.AgentProfile) (any, error) {
			p := profileFromWire(in)
			if p.Model != nil || p.Plan != nil || p.Cwd != nil {
				return nil, wire.Errorf(wire.CodeBadParams, "agent run settings belong to the profile editor")
			}
			// The caller may pick the starting mode, as a session start does. Full access runs
			// commands without asking, so it needs the terminal scope.
			if p.Mode == "" && host != nil {
				// Only a new agent takes it: a retry finds the agent as it is now.
				p.StartMode = agentStartMode(host.harnessModes(p.Harness), c.Caller.Has(session.ScopeTerminal))
			}
			if p.Mode == session.ModeFullAccess && !c.Caller.Has(session.ScopeTerminal) {
				return nil, wire.Errorf(403, "full-access mode runs commands without asking, which needs the terminal scope this key lacks")
			}
			if p.ID != "" || p.Revision != "" {
				return nil, wire.Errorf(wire.CodeBadParams, "agents.create cannot target an existing profile")
			}
			if c.Caller.ClientID == "" || strings.TrimSpace(p.RequestKey) == "" {
				return nil, wire.Errorf(wire.CodeBadParams, "an authenticated caller and a creation key are required")
			}
			// A delegated key cannot choose the ID of an owner's profile or a different grant's agent.
			p.ID = fmt.Sprintf("agent_%x", sha256.Sum256([]byte(c.Caller.ClientID+"\x00"+p.RequestKey)))
			return save(c, p, true)
		}), false)
		router.Handle(wire.MethodAgentsSaveProfile, rpc.Typed(func(c *rpc.Call, in *wire.AgentProfile) (any, error) {
			p := profileFromWire(in)
			if p.Cwd != nil && !svc.MigrationEnabled() {
				return nil, migrationOff()
			}
			if !c.Caller.Has(scopeAdmin) {
				if err := promptOnly(c.Ctx, svc, p); err != nil {
					return nil, err
				}
			}
			return save(c, p, true)
		}), false)
		router.Handle(wire.MethodAgentsDelete, rpc.Typed(func(c *rpc.Call, p *wire.AgentIDParams) (any, error) {
			path, err := definitionPath(root, p.ID)
			if err != nil {
				return nil, err
			}
			// Without admin (the Outpost MCP key), only the named agent at the revision the
			// caller read: it confirmed that agent, and a rename or edit since needs a fresh look.
			revision := wire.Val(p.Revision, "")
			if !c.Caller.Has(scopeAdmin) && revision == "" {
				return nil, wire.Errorf(wire.CodeBadParams, "send the revision you read to delete this named agent")
			}
			mu.Lock()
			defer mu.Unlock()
			unpublish := func() error { return os.RemoveAll(filepath.Dir(path)) }
			restore := func(doc string) error { return restoreDocument(root, p.ID, doc) }
			if err := svc.DeleteAgent(c.Ctx, p.ID, revision, unpublish, restore); err != nil {
				return nil, session.WireError(err)
			}
			return wire.EmptyResult{}, nil
		}), false)
	}
	router.Handle(wire.MethodAgentsReadDefinition, rpc.Typed(func(c *rpc.Call, p *wire.AgentIDParams) (any, error) {
		path, err := definitionPath(root, p.ID)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		if svc != nil {
			sess, doc, err := svc.ReadAgent(c.Ctx, p.ID)
			if err != nil {
				return nil, err
			}
			if sess != nil {
				_, prompt, _ := strings.Cut(doc, promptDivider)
				var cwd *string
				if svc.MigrationEnabled() {
					cwd = &sess.Cwd
				}
				return wire.AgentProfile{ID: &p.ID, Prompt: prompt, Cwd: cwd, Name: sess.Title, Job: &sess.Agent.Job, IconURL: &sess.Agent.IconURL, IconColor: wire.Opt(sess.Agent.IconColor),
					Harness: wire.Ptr(wire.Harness(sess.Harness)), Revision: &sess.Agent.Revision, Mode: wire.Opt(wire.SessionMode(sess.Mode)), Plan: &sess.Plan, Model: sess.Model}, nil
			}
		}
		if !c.Caller.Has(scopeAdmin) {
			// Without admin, a caller (the Outpost MCP key) reads named agents only.
			return nil, wire.Errorf(wire.CodeNotFound, "this agent no longer exists")
		}
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, wire.Errorf(wire.CodeNotFound, "agent definition does not exist")
		}
		if err != nil {
			return nil, err
		}
		_, prompt, ok := strings.Cut(string(data), promptDivider)
		if !ok {
			return nil, errors.New("agent definition is missing its standing prompt heading")
		}
		return wire.AgentProfile{ID: &p.ID, Prompt: prompt}, nil
	}), false)
}
