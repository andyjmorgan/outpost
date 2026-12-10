package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/client"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/wire.golden from this run")

// golden records what the host sends for each method of the client contract, and every
// notification it pushes, so a change to how the host builds its answers shows up as a diff of
// testdata/wire.golden. Answers are kept as the host wrote them; only what differs from run to
// run (times, ids, the temporary home, the machine's name) is replaced with a placeholder.
type golden struct {
	t    *testing.T
	r    *rig
	norm *strings.Replacer
	out  bytes.Buffer

	mu     sync.Mutex
	notes  []*wire.Message
	update chan struct{}
	// subs are the open subscriptions and the notification each sends.
	subs map[string]string
}

func newGolden(t *testing.T, r *rig) *golden {
	pairs := []string{r.home, "<home>", r.url, "<server>",
		`"os":"` + runtime.GOOS + `"`, `"os":"<os>"`, `"arch":"` + runtime.GOARCH + `"`, `"arch":"<arch>"`}
	return &golden{t: t, r: r, norm: strings.NewReplacer(pairs...), update: make(chan struct{}, 1), subs: map[string]string{}}
}

var (
	goldenTime = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)`)
	goldenUUID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	// Ids made of a prefix and random hex: ses_…, msg_…, toolu_…, cli-…, agent_….
	goldenID = regexp.MustCompile(`\b([a-z]+)([_-])[0-9a-f]{6,}\b`)
	// Values that count what happened on this run: sequence numbers and clocks.
	goldenCount = regexp.MustCompile(`"(seq|after|first|last)":\d+|"(revision)":"[^"]*"`)
	goldenKey   = regexp.MustCompile(`"(clientId|publicKey|hostKey|hostname|user)":"[^"]*"`)
)

// normalize replaces what changes from run to run. A time keeps whether it is in UTC, so a
// change of zone or format still shows.
func (g *golden) normalize(raw []byte) string {
	s := g.norm.Replace(string(raw))
	s = goldenTime.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasSuffix(m, "Z") {
			return "<time>Z"
		}
		return "<time>" + m[len(m)-6:]
	})
	s = goldenUUID.ReplaceAllString(s, "<uuid>")
	s = goldenID.ReplaceAllString(s, "<$1$2id>")
	s = goldenCount.ReplaceAllString(s, `"$1$2":<n>`)
	s = goldenKey.ReplaceAllString(s, `"$1":"<$1>"`)
	return s
}

// listen keeps every notification a connection receives.
func (g *golden) listen(c *client.Conn) {
	go func() {
		for {
			select {
			case msg := <-c.Notifications:
				g.mu.Lock()
				g.notes = append(g.notes, msg)
				g.mu.Unlock()
				select {
				case g.update <- struct{}{}:
				default:
				}
			case <-c.Done():
				return
			}
		}
	}()
}

// call makes one call and records the params it sent and the host's answer or error.
func (g *golden) call(c *client.Conn, label, method string, params any) json.RawMessage {
	g.t.Helper()
	var res json.RawMessage
	err := c.Call(g.r.ctx, method, params, &res)
	req, _ := json.Marshal(params)
	fmt.Fprintf(&g.out, "== %s (%s)\n-> %s\n", method, label, g.normalize(req))
	var we *wire.Error
	switch {
	case errors.As(err, &we):
		raw, _ := json.Marshal(we)
		fmt.Fprintf(&g.out, "<- error %s\n", g.normalize(raw))
	case err != nil:
		g.t.Fatalf("%s (%s): %v", method, label, err)
	default:
		fmt.Fprintf(&g.out, "<- %s\n", g.normalize(res))
	}
	var sub struct{ Sub string }
	_ = json.Unmarshal(res, &sub)
	switch method {
	case wire.MethodSessionsWatch:
		g.subs[sub.Sub] = wire.MethodSessionsEvents
	case wire.MethodSessionSubscribe:
		g.subs[sub.Sub] = wire.MethodSessionEvents
	case wire.MethodSubscriptionCancel:
		_ = json.Unmarshal(req, &sub)
		delete(g.subs, sub.Sub)
	}
	return res
}

// waitFor waits for a notification that satisfies ok, among those that arrived after from.
func (g *golden) waitFor(from int, what string, ok func(method string, params json.RawMessage) bool) int {
	g.t.Helper()
	for {
		g.mu.Lock()
		notes := g.notes[from:]
		g.mu.Unlock()
		for i, n := range notes {
			if ok(n.Method, n.Params) {
				return from + i + 1
			}
		}
		select {
		case <-g.update:
		case <-time.After(20 * time.Second):
			g.t.Fatalf("no notification: %s", what)
		}
	}
}

func (g *golden) mark() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.notes)
}

// sessionAt reports whether a notification carries the session with this status, and with
// its context measured when measured is set.
func sessionAt(id, status string, measured bool) func(string, json.RawMessage) bool {
	return func(method string, params json.RawMessage) bool {
		var p struct {
			Events []struct {
				Type   string
				Entity struct {
					ID, Status   string
					ContextUsage *struct{ Used int64 }
				}
			}
		}
		_ = json.Unmarshal(params, &p)
		for _, e := range p.Events {
			if e.Type == "session.updated" && e.Entity.ID == id && e.Entity.Status == status && (!measured || e.Entity.ContextUsage != nil) {
				return true
			}
		}
		return false
	}
}

// notifications writes each kind of notification once per distinct shape: how many events a
// batch carries, and in what order they interleave, depend on timing; each one does not.
func (g *golden) notifications() {
	g.mu.Lock()
	defer g.mu.Unlock()
	seen := map[string]map[string]bool{}
	for _, n := range g.notes {
		if seen[n.Method] == nil {
			seen[n.Method] = map[string]bool{}
		}
		var p map[string]json.RawMessage
		if json.Unmarshal(n.Params, &p) == nil && p["events"] != nil {
			var events []json.RawMessage
			_ = json.Unmarshal(p["events"], &events)
			for _, e := range events {
				seen[n.Method]["event "+g.normalize(e)] = true
			}
			delete(p, "events")
			keys := make([]string, 0, len(p))
			for k := range p {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			seen[n.Method]["params "+strings.Join(keys, ",")+",events"] = true
			continue
		}
		seen[n.Method]["params "+g.normalize(n.Params)] = true
	}
	methods := make([]string, 0, len(seen))
	for m := range seen {
		methods = append(methods, m)
	}
	slices.Sort(methods)
	for _, m := range methods {
		lines := make([]string, 0, len(seen[m]))
		for l := range seen[m] {
			lines = append(lines, l)
		}
		slices.Sort(lines)
		fmt.Fprintf(&g.out, "== notification %s\n", m)
		for _, l := range lines {
			fmt.Fprintf(&g.out, "%s\n", l)
		}
	}
}

// check compares what was recorded with testdata/<file>, or rewrites it with -update.
func (g *golden) check(file string) {
	g.t.Helper()
	path := filepath.Join("testdata", file)
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			g.t.Fatal(err)
		}
		if err := os.WriteFile(path, g.out.Bytes(), 0o644); err != nil {
			g.t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		g.t.Fatal(err)
	}
	if !bytes.Equal(want, g.out.Bytes()) {
		got := strings.Split(g.out.String(), "\n")
		exp := strings.Split(string(want), "\n")
		for i := 0; i < len(got) || i < len(exp); i++ {
			var a, b string
			if i < len(got) {
				a = got[i]
			}
			if i < len(exp) {
				b = exp[i]
			}
			if a != b {
				g.t.Fatalf("the output changed at line %d of %s (go test ./internal/e2e -run %s -update rewrites it):\nwant %s\ngot  %s", i+1, path, g.t.Name(), b, a)
			}
		}
	}
}

// goldenBin points the host at stand-in CLIs that answer the same way every run: a claude that
// speaks stream-json and whose updater says it is up to date, a codex that only tells its
// version (so one installed on the machine does not show), and a registry that always names the
// same latest versions.
func goldenBin(t *testing.T) {
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "9.9.9"})
	}))
	t.Cleanup(registry.Close)
	t.Setenv("OUTPOST_TOOLS_REGISTRY", registry.URL)
	bin := t.TempDir()
	fakeCLI, err := filepath.Abs("../host/harness/claudecode/testdata/fakecli/claude")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nif [ \"$1\" = update ]; then echo 'Claude is up to date'; exit 0; fi\nexec '"+strings.ReplaceAll(fakeCLI, "'", `'\''`)+"' \"$@\"\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\ncase \"$1\" in --version) echo 'codex-cli 0.50.0';; *) exit 1;; esac\n"), 0o755))
	fakeBin = bin
	t.Cleanup(func() { fakeBin = "../host/agent/testdata/fakebin" })
}

// TestWireGolden drives every method of the client contract (sessions, named agents, models,
// usage, tools, grants) through the relay against a real host and compares what the host sent
// with testdata/wire.golden.
func TestWireGolden(t *testing.T) {
	needsUnixCLIs(t)
	goldenBin(t)
	r := start(t)
	g := newGolden(t, r)
	key := r.signIn()
	c, err := r.dial(key, "KK")
	must(t, err)
	g.listen(c)

	// Who the client is talking to, and its access.
	g.call(c, "trusted", wire.MethodAuthToken, map[string]string{"idToken": "ignored"})
	g.call(c, "full", wire.MethodHostInfo, nil)
	g.call(c, "empty child transcript", wire.MethodClaudeSessionsAgentHistory, map[string]string{"sessionId": "golden-session", "agentId": "golden-child"})
	g.call(c, "none", wire.MethodGrantsList, nil)
	g.call(c, "no MCP service", wire.MethodMcpSet, map[string]any{"enabled": true, "steer": false})

	// A new machine.
	g.call(c, "empty", wire.MethodSessionsWatch, nil)
	g.call(c, "empty", wire.MethodSessionsFolders, map[string]any{})
	g.call(c, "claude", wire.MethodModelsList, map[string]string{"harness": "claude"})
	g.call(c, "unknown harness", wire.MethodModelsList, map[string]string{"harness": "nope"})
	g.call(c, "claude", wire.MethodUsageRead, map[string]string{"harness": "claude"})
	g.call(c, "unknown harness", wire.MethodUsageRead, map[string]string{"harness": "nope"})
	g.call(c, "registry", wire.MethodToolsCheck, nil)
	g.call(c, "claude", wire.MethodToolsUpdate, map[string]string{"tool": "claude"})
	g.call(c, "no updater", wire.MethodToolsUpdate, map[string]string{"tool": "nope"})
	g.call(c, "none", wire.MethodShapesList, nil)
	g.call(c, "new file", wire.MethodFilesWrite, map[string]any{"path": "golden/a.txt", "data": "aGVsbG8=", "mkdirs": true})
	g.call(c, "", wire.MethodFilesWrite, map[string]any{"path": "golden/b.txt", "data": ""})
	g.call(c, "", wire.MethodFilesList, map[string]any{"path": "golden"})
	g.call(c, "new name", wire.MethodFilesRename, map[string]any{"path": "golden/a.txt", "name": "c.txt"})
	g.call(c, "name taken", wire.MethodFilesRename, map[string]any{"path": "golden/c.txt", "name": "b.txt"})
	g.call(c, "not one name", wire.MethodFilesRename, map[string]any{"path": "golden/c.txt", "name": "../c.txt"})
	g.call(c, "folder not empty", wire.MethodFilesRemove, map[string]any{"path": "golden"})
	g.call(c, "file", wire.MethodFilesRemove, map[string]any{"path": "golden/c.txt"})
	g.call(c, "folder", wire.MethodFilesRemove, map[string]any{"path": "golden", "recursive": true})
	g.call(c, "gone", wire.MethodFilesRemove, map[string]any{"path": "golden"})

	// A Claude session: a reply, a command to approve, and the end of the turn.
	sid := "ses_golden"
	work := filepath.Join(r.home, "work")
	from := g.mark()
	g.call(c, "session.start", wire.MethodCommand, map[string]any{"id": "golden-start", "op": "session.start",
		"args": map[string]any{"sessionId": sid, "harness": "claude", "cwd": work, "mode": "ask", "prompt": "hello"}})
	from = g.waitFor(from, "the session waits on an approval", sessionAt(sid, "waiting", false))
	g.call(c, "watching", wire.MethodSessionsWatch, nil)
	snap := g.call(c, "snapshot while waiting", wire.MethodSessionSubscribe, map[string]any{"sessionId": sid})
	var sub struct {
		Sub      string
		Snapshot struct {
			Seq      int64
			Requests []struct{ ID string }
		}
	}
	must(t, json.Unmarshal(snap, &sub))
	if len(sub.Snapshot.Requests) != 1 {
		t.Fatalf("the snapshot has %d requests", len(sub.Snapshot.Requests))
	}
	g.call(c, "waiting", wire.MethodSessionRecent, map[string]any{"sessionId": sid, "limit": 10})
	g.call(c, "waiting", wire.MethodSessionRead, map[string]any{"sessionId": sid, "limit": 10})
	g.call(c, "request.answer", wire.MethodCommand, map[string]any{"id": "golden-answer", "sessionId": sid, "op": "request.answer",
		"args": map[string]any{"requestId": sub.Snapshot.Requests[0].ID, "decision": "accept"}})
	// The context measured after the turn is the last thing it changes.
	from = g.waitFor(from, "the turn ends", sessionAt(sid, "idle", true))
	g.call(c, "answered twice", wire.MethodCommand, map[string]any{"id": "golden-answer-2", "sessionId": sid, "op": "request.answer",
		"args": map[string]any{"requestId": sub.Snapshot.Requests[0].ID, "decision": "decline"}})
	g.call(c, "replay", wire.MethodSessionSubscribe, map[string]any{"sessionId": sid, "after": sub.Snapshot.Seq})
	var newest struct{ Sub string }
	must(t, json.Unmarshal(g.call(c, "nothing newer", wire.MethodSessionSubscribe, map[string]any{"sessionId": sid, "after": 1 << 40}), &newest))
	g.call(c, "", wire.MethodSubscriptionCancel, map[string]any{"sub": newest.Sub})
	g.call(c, "first page", wire.MethodSessionPage, map[string]any{"sessionId": sid, "before": 1 << 30, "limit": 2})
	g.call(c, "idle", wire.MethodSessionRecent, map[string]any{"sessionId": sid, "limit": 10})
	g.call(c, "idle", wire.MethodSessionRead, map[string]any{"sessionId": sid})
	g.call(c, "unknown session", wire.MethodSessionRead, map[string]any{"sessionId": "ses_nope"})
	g.call(c, "running only", wire.MethodSessionInspect, map[string]any{"sessionId": sid, "ifRunning": true})
	g.call(c, "", wire.MethodSessionInspect, map[string]any{"sessionId": sid})
	g.call(c, "", wire.MethodSessionMcpSignIn, map[string]any{"sessionId": sid, "server": "drive"})
	g.call(c, "", wire.MethodSessionMcpReconnect, map[string]any{"sessionId": sid, "server": "github"})
	g.call(c, "open", wire.MethodSessionDebug, map[string]any{"sessionId": sid, "action": "open"})
	g.call(c, "nothing yet", wire.MethodSessionDebug, map[string]any{"sessionId": sid, "action": "read"})
	g.call(c, "bad action", wire.MethodSessionDebug, map[string]any{"sessionId": sid, "action": "nope"})
	g.call(c, "close", wire.MethodSessionDebug, map[string]any{"sessionId": sid, "action": "close"})
	g.call(c, "no draft", wire.MethodSessionWorktreeDraft, map[string]any{"sessionId": sid})
	g.call(c, "with a folder", wire.MethodSessionsFolders, map[string]any{"limit": 5})
	g.call(c, "session.rename", wire.MethodCommand, map[string]any{"id": "golden-rename", "sessionId": sid, "op": "session.rename",
		"args": map[string]any{"title": "Golden"}})
	g.call(c, "session.configure", wire.MethodCommand, map[string]any{"id": "golden-configure", "sessionId": sid, "op": "session.configure",
		"args": map[string]any{"mode": "accept-edits"}})
	g.call(c, "unknown op", wire.MethodCommand, map[string]any{"id": "golden-nope", "sessionId": sid, "op": "nope"})
	g.call(c, "session.archive", wire.MethodCommand, map[string]any{"id": "golden-archive", "sessionId": sid, "op": "session.archive",
		"args": map[string]any{"archived": true}})
	g.call(c, "archived", wire.MethodSessionsWatch, nil)

	// Named agents.
	g.call(c, "definition", wire.MethodAgentsSaveDefinition, map[string]any{"id": "golden-def", "prompt": "Watch the release."})
	g.call(c, "definition", wire.MethodAgentsReadDefinition, map[string]any{"id": "golden-def"})
	g.call(c, "missing", wire.MethodAgentsReadDefinition, map[string]any{"id": "golden-none"})
	g.call(c, "bad id", wire.MethodAgentsReadDefinition, map[string]any{"id": "../x"})
	created := g.call(c, "", wire.MethodAgentsCreate, map[string]any{"name": "Navi", "job": "Release coordinator", "harness": "claude",
		"prompt": "Coordinate releases.", "iconUrl": "https://example.com/navi.png", "requestKey": "navi"})
	g.call(c, "retried", wire.MethodAgentsCreate, map[string]any{"name": "Navi", "job": "Release coordinator", "harness": "claude",
		"prompt": "Coordinate releases.", "iconUrl": "https://example.com/navi.png", "requestKey": "navi"})
	g.call(c, "run settings", wire.MethodAgentsCreate, map[string]any{"name": "Navi", "job": "x", "harness": "claude", "prompt": "x",
		"requestKey": "other", "plan": true})
	var agent struct {
		ID    string
		Agent struct{ Revision string }
	}
	must(t, json.Unmarshal(created, &agent))
	g.call(c, "profile", wire.MethodAgentsReadDefinition, map[string]any{"id": agent.ID})
	g.call(c, "", wire.MethodAgentsSaveProfile, map[string]any{"id": agent.ID, "name": "Navi", "job": "Releases", "harness": "claude",
		"prompt": "Coordinate releases.", "revision": agent.Agent.Revision, "mode": "auto", "plan": true, "model": "m-1"})
	g.call(c, "stale", wire.MethodAgentsSaveProfile, map[string]any{"id": agent.ID, "name": "Navi", "job": "Releases", "harness": "claude",
		"prompt": "Coordinate releases.", "revision": "stale"})
	g.call(c, "edited", wire.MethodAgentsReadDefinition, map[string]any{"id": agent.ID})
	g.call(c, "star", wire.MethodAgentsSetFavorite, wire.AgentsSetFavoriteParams{SessionID: agent.ID, Action: "add"})
	g.call(c, "ordinary session", wire.MethodAgentsSetFavorite, wire.AgentsSetFavoriteParams{SessionID: sid, Action: "add"})
	g.call(c, "none", wire.MethodAgentsGetSchedule, map[string]any{"sessionId": agent.ID})
	g.call(c, "not an agent", wire.MethodAgentsGetSchedule, map[string]any{"sessionId": sid})
	g.call(c, "daily", wire.MethodAgentsSetSchedule, map[string]any{"sessionId": agent.ID,
		"schedule": map[string]any{"kind": "daily", "time": "09:30", "zone": "Europe/Dublin", "task": "Check the release."}})
	g.call(c, "daily", wire.MethodAgentsGetSchedule, map[string]any{"sessionId": agent.ID})
	g.call(c, "cancel", wire.MethodAgentsSetSchedule, map[string]any{"sessionId": agent.ID, "cancel": true})
	g.call(c, "neither", wire.MethodAgentsSetSchedule, map[string]any{"sessionId": agent.ID})
	g.call(c, "set", wire.MethodAgentsSetWake, map[string]any{"sessionId": agent.ID, "at": "2099-01-02T03:04:05+01:00"})
	var second struct{ ID string }
	_ = json.Unmarshal(g.call(c, "with a message", wire.MethodAgentsSetWake, map[string]any{"sessionId": agent.ID, "at": "2099-01-03T03:04:05Z", "message": "Check the release."}), &second)
	g.call(c, "message with cancel", wire.MethodAgentsSetWake, map[string]any{"sessionId": agent.ID, "cancel": true, "message": "no"})
	g.call(c, "two wakes", wire.MethodAgentsGetSchedule, map[string]any{"sessionId": agent.ID})
	g.call(c, "cancel one", wire.MethodAgentsSetWake, map[string]any{"sessionId": agent.ID, "cancel": true, "id": second.ID})
	g.call(c, "cancel one again", wire.MethodAgentsSetWake, map[string]any{"sessionId": agent.ID, "cancel": true, "id": second.ID})
	g.call(c, "once is a wake now", wire.MethodAgentsSetSchedule, map[string]any{"sessionId": agent.ID,
		"schedule": map[string]any{"kind": "once", "at": "2099-01-02T03:04:05Z"}})
	g.call(c, "cancel all", wire.MethodAgentsSetWake, map[string]any{"sessionId": agent.ID, "cancel": true})
	g.call(c, "neither", wire.MethodAgentsSetWake, map[string]any{"sessionId": agent.ID})
	g.call(c, "", wire.MethodAgentsDelete, map[string]any{"id": agent.ID})
	g.call(c, "deleted", wire.MethodAgentsReadDefinition, map[string]any{"id": agent.ID})

	// The last of the session.
	g.call(c, "session.delete", wire.MethodCommand, map[string]any{"id": "golden-delete", "sessionId": sid, "op": "session.delete"})
	// Each subscription sends its events in order, so once every open one has sent the removal,
	// every notification before it has arrived.
	for id, method := range g.subs {
		g.waitFor(0, method+" removes the session", func(m string, params json.RawMessage) bool {
			var p struct{ Sub string }
			_ = json.Unmarshal(params, &p)
			return m == method && p.Sub == id && bytes.Contains(params, []byte(`"commandId":"golden-delete","type":"session.removed"`))
		})
	}
	g.call(c, "after delete", wire.MethodSessionsWatch, nil)
	g.notifications()
	g.check("wire.golden")
}
