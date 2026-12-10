package grok

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

func (a *Adapter) Open(ctx context.Context, s session.Session) (session.Runtime, error) {
	// /context prints nothing over ACP. /always-approve is how full access is switched: only the
	// mode picker sends it, so that the session's mode and Grok's cannot disagree, and so that
	// a message cannot take full access without the right to set it.
	cfg := acp.Config{Name: "Grok", CLI: "Grok CLI", Report: "grok", OnWire: a.OnWire, OnUnknown: a.OnUnknown, Spawn: a.Spawn,
		SkipCommands: []string{"context", "always-approve"}, RefuseCommands: map[string]string{
			"always-approve": "Full access is set with the permission mode, not with /always-approve",
		}}
	rt, err := acp.Open(ctx, cfg, newFlavour(a), s)
	if err != nil {
		return nil, err
	}
	return rt, nil
}

// flavour is one Grok session. Three things make up Outpost's permission mode here, each
// changed its own way:
//
//   - launch: --permission-mode acceptEdits or auto, fixed for the life of the process;
//   - yolo: no approvals at all (full access), set when the session opens and switched with
//     the /always-approve command;
//   - mode: Grok's own session mode, "default" or "plan", switched with session/set_mode.
type flavour struct {
	acp.Standard
	a      *Adapter
	launch string // "", "acceptEdits" or "auto"

	mu        sync.Mutex // Apply on the caller's goroutine, the hooks on the reader's
	mode      string
	yolo      bool
	yoloKnown bool             // false after a resume: Grok does not say what the session was left in
	windows   map[string]int64 // model id -> context window, in tokens

	// What is kept with the runtime locked: by the reader's goroutine, and by Steer inside
	// Runtime.Do.
	calls   map[string]*call  // this turn's tool calls, by Grok's id
	steers  []*steer          // steered messages Grok has not been seen to deal with, oldest first
	queue   []string          // the turns of its own in Grok's queue, as it last listed them
	running string            // the turn of its own Grok last said it was running
	remote  string            // the turn of Grok's own that is open here, when one is
	inside  map[string]bool   // turns of Grok's own running inside a turn that was open already
	over    []string          // the turns of its own Grok last said were over
	woke    map[string]string // those of them no message started: "work" a background task or a sub-agent woke, "goal" its goal

	// What runs beside the conversation (background.go), and the notices open in the turn.
	tasks      map[string]*command // background commands, by Grok's task id
	taskOrder  []string
	listed     string            // the background tasks as last reported
	agents     map[string]*agent // sub-agents, by the id of the call that spawned each
	children   map[string]*agent // and by their own session's id
	spawns     map[string]spawned
	compacting string // the item of the compaction under way
	retrying   string // the notice of the model call being tried again
	attempts   int
	extra      *session.Usage // what those used, to count with the turn they ran in

	// The session's goal (goal.go).
	goal     *goal
	goals    map[string]int // how many goals each objective has been
	goalEnds []object       // the ends of it not yet reported
}

func newFlavour(a *Adapter) *flavour {
	return &flavour{a: a, calls: map[string]*call{}, inside: map[string]bool{}, woke: map[string]string{}, goals: map[string]int{},
		tasks: map[string]*command{}, agents: map[string]*agent{}, children: map[string]*agent{}, spawns: map[string]spawned{}}
}

// launchMode is the --permission-mode a session in mode has to be started with.
func launchMode(mode string) string {
	switch mode {
	case session.ModeAcceptEdits:
		return "acceptEdits"
	case session.ModeAuto:
		return "auto"
	}
	return ""
}

func (f *flavour) Command(ctx context.Context, s session.Session) (*exec.Cmd, error) {
	var args []string
	if f.launch = launchMode(s.Mode); f.launch != "" {
		args = append(args, "--permission-mode", f.launch)
	}
	return f.a.command(ctx, append(args, "agent", "stdio")...)
}

// models is the model list as initialize, session/new and _x.ai/models/list all carry it.
type models struct {
	CurrentModelID  string `json:"currentModelId"`
	AvailableModels []struct {
		ModelID     string `json:"modelId"`
		Name        string
		Description string
		Meta        struct {
			TotalContextTokens      int64 `json:"totalContextTokens"`
			SupportsReasoningEffort bool  `json:"supportsReasoningEffort"`
			ReasoningEfforts        []struct{ Value string }
		} `json:"_meta"`
	} `json:"availableModels"`
}

type hello struct {
	ProtocolVersion int
	AuthMethods     []struct{ ID string }
	Meta            struct {
		AgentVersion string `json:"agentVersion"`
	} `json:"_meta"`
}

// check refuses a CLI this adapter cannot drive, or one that is signed out. Signed in, Grok
// lists the cached token as a way to authenticate and needs no authenticate call.
func (h hello) check() error {
	if h.ProtocolVersion != 1 || !SupportsACP(h.Meta.AgentVersion) {
		return errors.New("Grok requires Grok CLI " + MinVersion + " or later with ACP v1")
	}
	for _, m := range h.AuthMethods {
		if m.ID == "cached_token" {
			return nil
		}
	}
	return signedOut()
}

func (f *flavour) Open(ctx context.Context, rt *acp.Runtime, s session.Session) (acp.Setup, error) {
	var result acp.Setup
	var h hello
	if err := rt.Initialize(ctx, &h); err != nil {
		return result, err
	}
	if err := h.check(); err != nil {
		return result, err
	}
	servers, configured := acp.MCPServersNamed(s, localServer, hostedServer)
	yolo := s.Mode == session.ModeFullAccess
	params := object{"cwd": s.Cwd, "mcpServers": servers, "_meta": object{
		// rules is added to Grok's system prompt. systemPromptOverride is not used: some models
		// ignore it without a word.
		"rules":    cmp.Or(s.Instructions, session.ClientNotes),
		"yoloMode": yolo,
		"autoMode": s.Mode == session.ModeAuto,
	}}
	var opened struct {
		acp.Setup
		Modes struct {
			CurrentModeID string `json:"currentModeId"`
		}
		Models models
		// session/resume answers with the id here, and none beside the options.
		Meta struct {
			SessionID string `json:"sessionId"`
		} `json:"_meta"`
	}
	native := ""
	if s.NativeID != nil {
		native = *s.NativeID
	}
	// A fork not yet made is a copy of the source's conversation under a new id, resumed like any
	// other. Nothing can be made in its place if that fails.
	forked := native == "" && s.ForkedFrom != nil
	if forked {
		var err error
		if native, err = f.fork(ctx, rt, s); err != nil {
			return result, err
		}
	}
	resume := native != ""
	if !resume && s.RequireResume {
		return result, errors.New("Grok conversation ID is missing")
	}
	if resume {
		params["sessionId"] = native
		err := rt.Call(ctx, "session/resume", params, &opened)
		switch {
		case err == nil:
			opened.ID = cmp.Or(opened.ID, opened.Meta.SessionID, native)
			if opened.ID != native {
				return result, errors.New("Grok returned an invalid session identity")
			}
		case forked || s.RequireResume || ctx.Err() != nil:
			return result, explain(err)
		default:
			// Nothing was said in it yet, so a conversation Grok no longer has can be made again.
			resume = false
			delete(params, "sessionId")
		}
	}
	if !resume {
		if err := rt.Call(ctx, "session/new", params, &opened); err != nil {
			return result, explain(err)
		}
		if opened.ID == "" {
			return result, errors.New("Grok returned an invalid session identity")
		}
	}
	f.mu.Lock()
	f.mode = cmp.Or(opened.Modes.CurrentModeID, "default")
	// A new session is as it was asked for. A resumed one may have been left in full access by
	// /always-approve, and Grok does not say: the first Apply sets it either way.
	f.yolo, f.yoloKnown = yolo, !resume
	f.windows = map[string]int64{}
	for _, m := range opened.Models.AvailableModels {
		f.windows[m.ModelID] = m.Meta.TotalContextTokens
	}
	f.mu.Unlock()
	result = opened.Setup
	result.Servers = configured
	return result, nil
}

// fork copies the source's conversation as it stands with _x.ai/session/fork, and returns the
// copy's id. Grok can also cut the copy off after a given prompt, but counts prompts its own
// way (its own turns and commands among them), so only the whole conversation is forked.
func (f *flavour) fork(ctx context.Context, rt *acp.Runtime, s session.Session) (string, error) {
	from := s.ForkedFrom
	if from.NativeID == "" || from.NativeTurnID != "" {
		return "", errors.New("Grok can only fork a whole conversation")
	}
	var made struct {
		ID string `json:"newSessionId"`
	}
	// The source may be open in another process: Grok copies it all the same.
	if err := rt.Call(ctx, "_x.ai/session/fork", object{"sourceSessionId": from.NativeID, "sourceCwd": s.Cwd, "newCwd": s.Cwd}, &made); err != nil {
		return "", explain(err)
	}
	if made.ID == "" || made.ID == from.NativeID {
		return "", errors.New("Grok returned an invalid session identity")
	}
	return made.ID, nil
}

// explain puts what Grok said went wrong in place of the bare JSON-RPC message ("Internal
// error"), and names a sign-in that has lapsed.
func explain(err error) error {
	var call *acp.CallError
	if !errors.As(err, &call) {
		return err
	}
	if call.Code == -32000 {
		return signedOut()
	}
	if strings.Contains(call.Message+string(call.Data), "held_by_other_process") {
		return errors.New("This conversation is open in another Grok process.")
	}
	if msg := message(&call.RPCError); msg != call.Message {
		return fmt.Errorf("%s: %s", call.Method, msg)
	}
	return err
}

// message is what a JSON-RPC error from Grok says: its data's message, when that has one.
func message(e *acp.RPCError) string {
	var text string
	var data struct{ Message string }
	switch {
	case json.Unmarshal(e.Data, &data) == nil && data.Message != "":
		return data.Message
	case json.Unmarshal(e.Data, &text) == nil && text != "" && !strings.Contains(e.Message, text):
		return e.Message + ": " + text
	}
	return e.Message
}

func (f *flavour) Apply(ctx context.Context, rt *acp.Runtime, c session.Config) error {
	// The service replaces the process before a turn in another launch mode. If it could not
	// (work in the background kept the old one), a process started to approve by itself must
	// not go on doing so in a mode that asks. The other way round only asks more than it need.
	if want := launchMode(c.Mode); f.launch != "" && want != f.launch {
		return errors.New("Grok was started in another permission mode and has not been restarted yet; try again once it is idle")
	}
	f.mu.Lock()
	mode, yolo, known := f.mode, f.yolo, f.yoloKnown
	f.mu.Unlock()
	wantMode := "default"
	if c.Plan {
		wantMode = "plan"
	}
	if mode != wantMode {
		if err := rt.Call(ctx, "session/set_mode", object{"sessionId": rt.SessionID(), "modeId": wantMode}, nil); err != nil {
			return explain(err)
		}
		f.mu.Lock()
		f.mode = wantMode
		f.mu.Unlock()
	}
	if want := c.Mode == session.ModeFullAccess; !known || yolo != want {
		if err := f.alwaysApprove(ctx, rt, want); err != nil {
			return err
		}
	}
	if c.Model != nil {
		if err := rt.SetOption(ctx, "model", *c.Model); err != nil {
			return explain(err)
		}
	}
	// The effort list is the model's, and a model without one has no such option: an effort
	// chosen for another model is then left unset, not refused.
	if c.Effort != nil && rt.Option("reasoning_effort") != "" {
		if err := rt.SetOption(ctx, "reasoning_effort", *c.Effort); err != nil {
			return explain(err)
		}
	}
	return nil
}

// alwaysApprove switches full access with Grok's own slash command, the only way to change it
// on an open session. Grok handles the command itself, in milliseconds and with no model call,
// and answers it as a prompt. It is sent as a plain call between turns, so the runtime never
// takes it for a turn and nothing of it is shown.
func (f *flavour) alwaysApprove(ctx context.Context, rt *acp.Runtime, on bool) error {
	word := "off"
	if on {
		word = "on"
	}
	var reply struct{ StopReason string }
	err := rt.Call(ctx, "session/prompt", object{"sessionId": rt.SessionID(), "prompt": []object{{"type": "text", "text": "/always-approve " + word}}}, &reply)
	if err != nil {
		return explain(err)
	}
	if reply.StopReason != "end_turn" {
		return errors.New("Grok did not switch full access " + word)
	}
	f.mu.Lock()
	f.yolo, f.yoloKnown = on, true
	f.mu.Unlock()
	return nil
}
