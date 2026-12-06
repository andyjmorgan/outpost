package session

import (
	"context"
	"time"
)

// Details is what a session is running with right now, asked of its harness on demand: what
// fills the context window, and which tool servers are connected. It is read for a person to
// look at; nothing in the session depends on it.
type Details struct {
	FetchedAt  time.Time      `json:"fetchedAt"`
	Context    *ContextDetail `json:"context"`
	MCPServers []MCPServer    `json:"mcpServers"`
	// Tokens across the session's turns, and in the latest one.
	Total    *Usage `json:"total"`
	LastTurn *Usage `json:"lastTurn"`
	// Dormant says the harness was not running and, as asked, was not started to be inspected:
	// what is here is only what the store knows.
	Dormant bool `json:"dormant,omitempty"`
}

// ContextDetail is the context window and what is in it.
type ContextDetail struct {
	Used   int64 `json:"used"`
	Window int64 `json:"window"`
	// AutoCompactAt is where the harness will summarise the conversation by itself (0: never).
	AutoCompactAt int64         `json:"autoCompactAt,omitempty"`
	Parts         []ContextPart `json:"parts"`
	MemoryFiles   []ContextFile `json:"memoryFiles"`
	// Counts of what is on offer, whether or not it is loaded into the window.
	MCPTools int `json:"mcpTools"`
	Skills   int `json:"skills"`
	Commands int `json:"commands"`
}

// ContextPart is one slice of the window. Kind says whether it counts against it: "used" does;
// "deferred" is on offer and loaded only when needed; "reserved" is held back by the harness.
type ContextPart struct {
	Name   string `json:"name"`
	Tokens int64  `json:"tokens"`
	Kind   string `json:"kind"`
}

type ContextFile struct {
	Path   string `json:"path"`
	Tokens int64  `json:"tokens"`
}

// MCPServer is a tool server the harness knows about. Status is connected | connecting |
// needs_auth | failed | disabled, or whatever else the harness says.
type MCPServer struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Tools  int    `json:"tools"`
	Scope  string `json:"scope,omitempty"`
	Error  string `json:"error,omitempty"`
	// SignIn says the server can be signed in from here (session.mcpSignIn): it is reached over
	// the network, not a process on the machine.
	SignIn bool `json:"signIn,omitempty"`
}

// Inspector is a runtime that can say what it is running with.
type Inspector interface {
	Inspect(ctx context.Context) (*Details, error)
}

// Inspect asks a session's harness for its details, starting its process if it is not running
// (which sends nothing to the model), and adds the token counts the store already has. It never
// replaces a running process, even one started with an effort that has since changed: looking
// at a session must not end a turn in it.
func (s *Service) Inspect(ctx context.Context, sessionID string) (*Details, error) {
	return s.InspectIf(ctx, sessionID, false)
}

// InspectIf is Inspect, but with ifRunning it starts nothing: a session whose harness is not
// running is answered from the store and marked Dormant. A page that shows details by itself,
// unasked, uses it, so that looking through old sessions does not leave their harnesses running.
// Completed sessions always return stored details without starting a process.
func (s *Service) InspectIf(ctx context.Context, sessionID string, ifRunning bool) (*Details, error) {
	l := s.session(sessionID)
	l.mu.Lock()
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		l.mu.Unlock()
		return nil, err
	}
	if sess == nil {
		l.mu.Unlock()
		return nil, errf("not_found", "no such session")
	}
	var rt Runtime
	dormant := sess.ArchivedAt != nil || ifRunning && l.rt == nil
	if !dormant {
		rt, err = s.runtime(ctx, l, sessionID, "")
	}
	l.mu.Unlock()
	d := &Details{}
	if dormant {
		d.Dormant = true
	} else if err == nil {
		if insp, ok := rt.(Inspector); ok {
			if got, ierr := insp.Inspect(ctx); ierr == nil && got != nil {
				d = got
			} else if ierr != nil {
				s.Logf("session %s: inspecting: %v", sessionID, ierr)
			}
		}
	} else {
		// The harness would not start; what the store knows is still worth showing.
		s.Logf("session %s: inspecting: %v", sessionID, err)
	}
	if d.Context == nil && sess.ContextUsage != nil {
		d.Context = &ContextDetail{Used: sess.ContextUsage.Used, Window: sess.ContextUsage.Window}
	}
	if d.Context != nil {
		if d.Context.Parts == nil {
			d.Context.Parts = []ContextPart{}
		}
		if d.Context.MemoryFiles == nil {
			d.Context.MemoryFiles = []ContextFile{}
		}
	}
	if d.MCPServers == nil {
		d.MCPServers = []MCPServer{}
	}
	turns, err := s.store.Turns(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	for _, t := range turns {
		if t.Usage == nil {
			continue
		}
		if d.Total == nil {
			d.Total = &Usage{}
		}
		d.Total.Input += t.Usage.Input
		d.Total.Output += t.Usage.Output
		d.Total.CacheRead += t.Usage.CacheRead
		d.Total.CacheWrite += t.Usage.CacheWrite
		d.Total.Reasoning += t.Usage.Reasoning
		d.LastTurn = t.Usage
	}
	d.FetchedAt = time.Now().UTC()
	return d, nil
}
