package acp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Sessions finds the conversations an agent keeps on this machine, for session.Importer, with
// a short-lived process of the agent's own that makes no session: session/list to list them,
// and session/load to read one back. An adapter gives its own process, handshake and liveness.
type Sessions struct {
	CLI string // what the program is called, as in Config
	// Command is the process to ask, not yet started.
	Command func(ctx context.Context) (*exec.Cmd, error)
	// Hello checks the agent's answer to initialize: an error refuses to ask it anything.
	Hello func(raw json.RawMessage) error
	// BeforeLoad, when set, runs before session/load: a sign-in, say.
	BeforeLoad func(ctx context.Context, p *Probe) error
	// Entry, when set, completes a listed conversation from what the agent said of it (raw),
	// or leaves it out by returning false.
	Entry func(imp *session.Importable, raw json.RawMessage) bool
	// Live reports whether the conversation with this (checked) id is open in another process.
	Live func(id string) bool
}

const (
	listTimeout = 30 * time.Second
	loadTimeout = 90 * time.Second
	listPages   = 50 // the most pages of session/list followed
)

// Importable lists the conversations, newest first: those whose title has q.Search in it, and
// at most q.Limit of them when that is above 0.
func (s *Sessions) Importable(ctx context.Context, q session.ImportQuery) ([]session.Importable, error) {
	all, err := s.list(ctx)
	if err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(q.Search))
	var out []session.Importable
	for _, imp := range all {
		if search != "" && !strings.Contains(strings.ToLower(imp.Title), search) {
			continue
		}
		out = append(out, imp)
	}
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

// ImportLookup is the listed conversation with this id, or nil.
func (s *Sessions) ImportLookup(ctx context.Context, nativeID string) (*session.Importable, error) {
	if !ValidSessionID(nativeID) {
		return nil, nil
	}
	all, err := s.list(ctx)
	if err != nil {
		return nil, err
	}
	for _, imp := range all {
		if imp.NativeID == nativeID {
			return &imp, nil
		}
	}
	return nil, nil
}

// ImportHistory loads a closed conversation into a process of its own, which replays it, and
// keeps the last limit messages of what was said (not the reasoning or the tool calls), oldest
// first. The process closes the conversation and ends: nothing is sent to the model.
func (s *Sessions) ImportHistory(ctx context.Context, imp session.Importable, limit int) ([]session.ImportedMessage, error) {
	if !ValidSessionID(imp.NativeID) {
		return nil, errors.New("not a conversation id")
	}
	if s.Live != nil && s.Live(imp.NativeID) {
		return nil, session.ErrImportLive
	}
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	p, err := s.start(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	if s.BeforeLoad != nil {
		if err := s.BeforeLoad(ctx, p); err != nil {
			return nil, err
		}
	}
	h := History{Keep: limit + importKeepSlack}
	err = p.Call("session/load", Object{"sessionId": imp.NativeID, "cwd": imp.Cwd, "mcpServers": []any{}}, nil, func(method string, params json.RawMessage) {
		if method == "session/update" {
			h.Update(imp.NativeID, params)
		}
	})
	if err != nil {
		var call *CallError
		if errors.As(err, &call) && strings.Contains(call.Message+string(call.Data), "held_by_other_process") {
			return nil, fmt.Errorf("%w: %s", session.ErrImportLive, call.Message)
		}
		return nil, err
	}
	_ = p.Call("session/close", Object{"sessionId": imp.NativeID}, nil, nil)
	return h.Last(limit), nil
}

// list is every conversation the agent lists, newest first.
func (s *Sessions) list(ctx context.Context) ([]session.Importable, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	p, err := s.start(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	var out []session.Importable
	seen := map[string]bool{}
	cursor := ""
	for range listPages {
		params := Object{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page struct {
			Sessions   []json.RawMessage
			NextCursor string `json:"nextCursor"`
		}
		if err := p.Call("session/list", params, &page, nil); err != nil {
			return nil, err
		}
		for _, raw := range page.Sessions {
			imp, ok := s.entry(raw)
			if !ok || seen[imp.NativeID] {
				continue
			}
			seen[imp.NativeID] = true
			out = append(out, imp)
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			break
		}
		cursor = page.NextCursor
	}
	// The agent's order is not to be relied on.
	slices.SortStableFunc(out, func(a, b session.Importable) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), strings.Compare(a.NativeID, b.NativeID))
	})
	return out, nil
}

// entry maps one listed conversation, standard fields first; false leaves it out.
func (s *Sessions) entry(raw json.RawMessage) (session.Importable, bool) {
	var e struct {
		SessionID string `json:"sessionId"`
		Cwd       string
		Title     *string
		UpdatedAt string `json:"updatedAt"`
	}
	if json.Unmarshal(raw, &e) != nil || !ValidSessionID(e.SessionID) {
		return session.Importable{}, false
	}
	imp := session.Importable{NativeID: e.SessionID, Cwd: e.Cwd}
	if e.Title != nil {
		imp.Title = strings.TrimSpace(*e.Title)
	}
	if t, err := time.Parse(time.RFC3339Nano, e.UpdatedAt); err == nil {
		imp.UpdatedAt = t.UTC()
	}
	if s.Entry != nil && !s.Entry(&imp, raw) {
		return session.Importable{}, false
	}
	if s.Live != nil {
		imp.Live = s.Live(imp.NativeID)
	}
	return imp, true
}

func (s *Sessions) start(ctx context.Context) (*Probe, error) {
	cmd, err := s.Command(ctx)
	if err != nil {
		return nil, err
	}
	p, err := StartProbe(ctx, s.CLI, cmd)
	if err != nil {
		return nil, err
	}
	var hello json.RawMessage
	if err := p.Call("initialize", initialize(Object{}), &hello, nil); err != nil {
		p.Close()
		return nil, err
	}
	if s.Hello != nil {
		if err := s.Hello(hello); err != nil {
			p.Close()
			return nil, err
		}
	}
	return p, nil
}

// ValidSessionID reports whether id is safe to put in a file name: letters, digits, '-', '_'
// and '.', not starting with a dot.
func ValidSessionID(id string) bool {
	if id == "" || len(id) > 128 || id[0] == '.' {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// History is a conversation as session/load replays it: one message per change of speaker.
type History struct {
	msgs []session.ImportedMessage
	// Keep bounds what is held while a long conversation replays: past twice this many
	// messages, all but the newest Keep (and the one being added to) are let go. 0 keeps all.
	Keep int
	// gap: something other than text came since the last chunk (a tool call, the reasoning), so
	// more text from the same speaker starts a new paragraph.
	gap bool
}

// Update takes in one session/update's params for the conversation sid.
func (h *History) Update(sid string, params json.RawMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind    string `json:"sessionUpdate"`
			Content struct{ Type, Text string }
		}
		// Grok says when each part was said.
		Meta struct {
			At int64 `json:"agentTimestampMs"`
		} `json:"_meta"`
	}
	if json.Unmarshal(params, &p) != nil || p.SessionID != sid {
		return
	}
	role := ""
	switch p.Update.Kind {
	case "user_message_chunk":
		role = "user"
	case "agent_message_chunk":
		role = "assistant"
	default:
		h.gap = true
		return
	}
	if p.Update.Content.Type != "text" || p.Update.Content.Text == "" {
		return
	}
	text := p.Update.Content.Text
	if n := len(h.msgs); n > 0 && h.msgs[n-1].Role == role {
		if h.gap && strings.TrimSpace(h.msgs[n-1].Text) != "" {
			text = "\n\n" + strings.TrimLeft(text, "\n")
			h.msgs[n-1].Text = strings.TrimRight(h.msgs[n-1].Text, "\n")
		}
		h.msgs[n-1].Text += text
	} else {
		m := session.ImportedMessage{Role: role, Text: text}
		if p.Meta.At > 0 {
			m.At = time.UnixMilli(p.Meta.At).UTC()
		}
		h.msgs = append(h.msgs, m)
		if h.Keep > 0 && len(h.msgs) > 2*h.Keep+2 {
			h.msgs = append(h.msgs[:0], h.msgs[len(h.msgs)-h.Keep-1:]...)
		}
	}
	h.gap = false
}

// Last is the last limit messages with something in them, oldest first; all of them when limit
// is not above 0.
// importKeepSlack allows for messages that turn out empty and are dropped by Last.
const importKeepSlack = 50

func (h *History) Last(limit int) []session.ImportedMessage {
	var out []session.ImportedMessage
	for _, m := range h.msgs {
		if m.Text = strings.TrimSpace(m.Text); m.Text != "" {
			out = append(out, m)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// Probe is a short-lived agent process spoken to one request at a time. What the agent asks
// meanwhile is left unanswered.
type Probe struct {
	ctx  context.Context
	cli  string
	cmd  *exec.Cmd
	in   io.WriteCloser
	read func() ([]byte, bool)
	seq  int
	done chan struct{}
}

// StartProbe starts cmd. Close ends it.
func StartProbe(ctx context.Context, cli string, cmd *exec.Cmd) (*Probe, error) {
	in, out, err := pipes(cmd)
	if err != nil {
		return nil, err
	}
	if err := procgroup.Start(cmd); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	lines := scanner(out)
	p := &Probe{ctx: ctx, cli: cli, cmd: cmd, in: in, done: make(chan struct{})}
	p.read = func() ([]byte, bool) {
		if !lines.Scan() {
			return nil, false
		}
		return lines.Bytes(), true
	}
	go func() { _ = cmd.Wait(); close(p.done) }()
	return p, nil
}

// Call sends a request and reads until its answer, decoded into result unless that is nil.
// notify, when set, is given every notification that comes first.
func (p *Probe) Call(method string, params Object, result any, notify func(method string, params json.RawMessage)) error {
	p.seq++
	id := p.seq
	line, err := json.Marshal(Object{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	if _, err := p.in.Write(append(line, '\n')); err != nil {
		return err
	}
	for {
		b, ok := p.read()
		if !ok {
			break
		}
		var f frame
		if json.Unmarshal(b, &f) != nil {
			continue
		}
		if f.Method != "" {
			if f.ID == nil && notify != nil {
				notify(f.Method, f.Params)
			}
			continue
		}
		if string(f.ID) != strconv.Itoa(id) {
			continue
		}
		if f.Error != nil {
			return &CallError{Method: method, RPCError: *f.Error}
		}
		if result != nil {
			return json.Unmarshal(f.Result, result)
		}
		return nil
	}
	if p.ctx.Err() != nil {
		return fmt.Errorf("%s did not answer %s in time: %w", p.cli, method, p.ctx.Err())
	}
	return errors.New(p.cli + " exited before answering " + method)
}

// Close ends the process: its stdin is closed, and it is given a moment to finish writing what
// it keeps before what is left of it (its process group) is killed.
func (p *Probe) Close() {
	_ = p.in.Close()
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
	}
	_ = procgroup.Kill(p.cmd.Process.Pid)
	<-p.done
}
