package mcptools

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func TestReplyJudgeReportsDoneOnceTheTurnEnds(t *testing.T) {
	st := replyState{sent: map[string]bool{}, markedAt: time.Now()}
	now := time.Now()
	if out, _, end := st.judge(observation{status: "running", progress: "a"}, now, time.Hour); out != "" || end {
		t.Fatalf("a running session reported %q end=%v", out, end)
	}
	out, text, end := st.judge(observation{status: "idle", progress: "b", finalText: "Opened the PR.", prs: []string{"https://github.com/o/r/pull/7"}}, now, time.Hour)
	if out != OutcomeDone || !end {
		t.Fatalf("idle after running: %q end=%v", out, end)
	}
	if !strings.Contains(text, "Opened the PR.") || !strings.Contains(text, "https://github.com/o/r/pull/7") {
		t.Fatalf("done text: %s", text)
	}
}

func TestReplyJudgeWaitsForTheTurnToBegin(t *testing.T) {
	st := replyState{sent: map[string]bool{}, markedAt: time.Now()}
	if out, _, _ := st.judge(observation{status: "idle", progress: "a"}, time.Now(), time.Hour); out != "" {
		t.Fatalf("an idle session that never ran or answered reported %q", out)
	}
}

func TestReplyJudgeReportsFailures(t *testing.T) {
	for _, o := range []observation{
		{status: "failed", lastError: "usage limit"},
		{status: "idle", lastError: "provider error"},
		{gone: true},
	} {
		st := replyState{sent: map[string]bool{}, markedAt: time.Now()}
		out, text, end := st.judge(o, time.Now(), time.Hour)
		if out != OutcomeFailed || !end || text == "" {
			t.Fatalf("%+v: %q %q end=%v", o, out, text, end)
		}
	}
}

func TestReplyJudgeStallsWithoutProgressAndKeepsWatching(t *testing.T) {
	start := time.Now()
	st := replyState{sent: map[string]bool{}, markedAt: start}
	busy := observation{status: "running", progress: "same"}
	st.judge(busy, start, 30*time.Minute)
	if out, _, _ := st.judge(busy, start.Add(10*time.Minute), 30*time.Minute); out != "" {
		t.Fatalf("stalled early: %q", out)
	}
	out, text, end := st.judge(busy, start.Add(31*time.Minute), 30*time.Minute)
	if out != OutcomeStalled || end || !strings.Contains(text, "no visible progress") {
		t.Fatalf("stall: %q %q end=%v", out, text, end)
	}
	// Progress resets the clock.
	if out, _, _ := st.judge(observation{status: "running", progress: "moved"}, start.Add(32*time.Minute), 30*time.Minute); out != "" {
		t.Fatalf("progress still stalled: %q", out)
	}
	waiting := observation{status: "waiting", progress: "w", waitingOn: "Run make deploy?"}
	st = replyState{sent: map[string]bool{}, markedAt: start}
	st.judge(waiting, start, 30*time.Minute)
	if out, text, _ := st.judge(waiting, start.Add(time.Hour), 30*time.Minute); out != OutcomeStalled || !strings.Contains(text, "Run make deploy?") {
		t.Fatalf("waiting stall: %q %q", out, text)
	}
}

func TestObservationOfReadsFinalTextAndPullRequests(t *testing.T) {
	res := wire.SessionRecent{Session: wire.Session{Status: wire.SessionStatusIdle, Title: wire.Ptr("Fix CI"), UpdatedAt: "2026-12-18T10:00:00Z",
		PullRequests: []wire.SessionPullRequest{{Repo: "o/r", Number: 12}}},
		Entries: []wire.SessionRecentEntry{
			{Kind: "user", At: "2026-12-18T09:00:00Z", Text: "fix it"},
			{Kind: "assistant", At: "2026-12-18T10:00:00Z", Text: "  Done. See https://github.com/o/r/pull/12 and https://github.com/o/other/pull/3  "},
		}}
	o := observationOf(res)
	if o.title != "Fix CI" || !strings.HasPrefix(o.finalText, "Done.") || strings.HasSuffix(o.finalText, " ") {
		t.Fatalf("observation: %+v", o)
	}
	want := []string{"https://github.com/o/other/pull/3", "https://github.com/o/r/pull/12"}
	if strings.Join(o.prs, " ") != strings.Join(want, " ") {
		t.Fatalf("prs: %v", o.prs)
	}
	res.Entries = append(res.Entries, wire.SessionRecentEntry{Kind: "user", At: "2026-12-18T11:00:00Z", Text: "and another"})
	if o := observationOf(res); o.finalText != "" {
		t.Fatalf("an answer before a later message was final: %q", o.finalText)
	}
}

func TestObservationOfTreatsAFailedWorktreeAsFailed(t *testing.T) {
	o := observationOf(wire.SessionRecent{Session: wire.Session{Status: wire.SessionStatusIdle,
		Preparation: &wire.SessionPreparation{Phase: wire.PreparationPhaseFailed, Error: wire.Ptr("branch exists")}}})
	if o.status != "failed" || !strings.Contains(o.lastError, "branch exists") {
		t.Fatalf("observation: %+v", o)
	}
	o = observationOf(wire.SessionRecent{Session: wire.Session{Status: wire.SessionStatusIdle,
		Preparation: &wire.SessionPreparation{Phase: wire.PreparationPhaseClone}}})
	if o.status != "starting" {
		t.Fatalf("a preparing session read as %q", o.status)
	}
}

func TestTrimTextCaps(t *testing.T) {
	if got := trimText(strings.Repeat("x", replyMaxText+50)); len([]rune(got)) != replyMaxText+1 {
		t.Fatalf("capped to %d runes", len([]rune(got)))
	}
}

// replyWorld is two machines: the caller's (m1) and the started session's (m2).
type replyWorld struct {
	mu       sync.Mutex
	statuses []wire.SessionStatus // what the started session shows, one per read
	reads    int
	sends    []string // turn.send texts delivered to the caller
	callerOK bool     // the calling session still exists
	started  bool
}

func (w *replyWorld) Caller(*mcp.CallToolRequest) (Caller, error) { return struct{}{}, nil }
func (w *replyWorld) Access(context.Context, Caller) (Access, error) {
	return Access{Enabled: true, Steer: true}, nil
}
func (w *replyWorld) Hosts(context.Context, Caller) ([]Host, error) {
	return []Host{{ID: "m1", Name: "home", Online: true}, {ID: "m2", Name: "minigpu", Online: true}}, nil
}
func (w *replyWorld) Dial(_ context.Context, _ Caller, h Host) (Conn, string, error) {
	return &replyConn{w: w, machine: h.ID}, AccessGranted, nil
}
func (w *replyWorld) KeyID(Caller) (string, error)                         { return "local", nil }
func (w *replyWorld) Identity(Caller) WhoAmI                               { return WhoAmI{} }
func (w *replyWorld) GitHubGet(context.Context, Caller, string, any) error { return nil }
func (w *replyWorld) GroupsList(context.Context, Caller) (wire.GroupsListResult, error) {
	return wire.GroupsListResult{}, nil
}
func (w *replyWorld) GroupCreate(context.Context, Caller, string, string) (wire.ActivityGroup, error) {
	return wire.ActivityGroup{}, errUnsupported
}
func (w *replyWorld) GroupRename(context.Context, Caller, string, string, string) (wire.ActivityGroup, error) {
	return wire.ActivityGroup{}, errUnsupported
}
func (w *replyWorld) GroupMember(context.Context, Caller, string, string, string) error { return nil }

func (w *replyWorld) sent() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.sends...)
}

type replyConn struct {
	w       *replyWorld
	machine string
}

func (c *replyConn) Close() {}

func (c *replyConn) Call(_ context.Context, method string, params, result any) error {
	w := c.w
	w.mu.Lock()
	defer w.mu.Unlock()
	switch method {
	case wire.MethodHostInfo:
		return nil
	case wire.MethodCommand:
		cmd := params.(wire.Command)
		switch {
		case cmd.Op == "session.start" && c.machine == "m2":
			w.started = true
			return nil
		case cmd.Op == "turn.send" && c.machine == "m1" && cmd.SessionID != nil && *cmd.SessionID == "caller":
			var args struct{ Text string }
			_ = json.Unmarshal(cmd.Args, &args)
			w.sends = append(w.sends, args.Text)
			return nil
		}
		return &wire.Error{Code: wire.CodeBadParams, Message: "unexpected " + cmd.Op}
	case wire.MethodSessionRecent, wire.MethodSessionRead:
		p := params.(wire.SessionRecentParams)
		out := result.(*wire.SessionRecent)
		if c.machine == "m1" && p.SessionID == "caller" {
			if !w.callerOK {
				return &wire.Error{Code: wire.CodeNotFound, Message: "no such session"}
			}
			out.Session = wire.Session{ID: "caller", Status: wire.SessionStatusRunning}
			return nil
		}
		if c.machine != "m2" {
			return &wire.Error{Code: wire.CodeNotFound, Message: "no such session"}
		}
		status := wire.SessionStatusRunning
		if w.reads < len(w.statuses) {
			status = w.statuses[w.reads]
		} else if len(w.statuses) > 0 {
			status = w.statuses[len(w.statuses)-1]
		}
		w.reads++
		out.Session = wire.Session{ID: p.SessionID, Title: wire.Ptr("Worker"), Status: status, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
			PullRequests: []wire.SessionPullRequest{{Repo: "o/r", Number: 9}}}
		out.Entries = []wire.SessionRecentEntry{{Kind: "user", At: "2026-12-18T09:00:00Z", Text: "go"}}
		if status == wire.SessionStatusIdle {
			out.Entries = append(out.Entries, wire.SessionRecentEntry{Kind: "assistant", At: "2026-12-18T10:00:00Z", Text: "All green."})
		}
		return nil
	}
	return &wire.Error{Code: wire.CodeMethodNotFound, Message: method}
}

func replyTools(w *replyWorld, on bool) (*Tools, *sync.WaitGroup) {
	s := New(w, "", "", LocalName)
	s.LocalTarget = func() (string, string, bool) { return "m1", "caller", true }
	var wg sync.WaitGroup
	s.Reply = &ReplyWatch{Enabled: func() bool { return on }, Poll: 5 * time.Millisecond, Stall: time.Hour, Limit: 5 * time.Second,
		Go: func(run func(context.Context)) {
			wg.Add(1)
			go func() { defer wg.Done(); run(context.Background()) }()
		}}
	return s, &wg
}

func startWithReply(t *testing.T, s *Tools) error {
	t.Helper()
	_, _, err := s.deviceSessionStart(context.Background(), &mcp.CallToolRequest{}, deviceSessionStartInput{
		SessionStartInput: SessionStartInput{Machine: "minigpu", Agent: "claude", Folder: "/work", Prompt: "go"}, Reply: true})
	return err
}

func TestSessionStartReplyTellsTheCallerOnceAcrossMachines(t *testing.T) {
	w := &replyWorld{callerOK: true, statuses: []wire.SessionStatus{wire.SessionStatusRunning, wire.SessionStatusRunning, wire.SessionStatusIdle}}
	s, wg := replyTools(w, true)
	if err := startWithReply(t, s); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	sends := w.sent()
	if len(sends) != 1 {
		t.Fatalf("caller heard %d times: %q", len(sends), sends)
	}
	got := sends[0]
	for _, want := range []string{`<agent-message from="Worker" session="ses_mcp-`, `machine="minigpu"`, `outcome="done"`, "All green.", "https://github.com/o/r/pull/9"} {
		if !strings.Contains(got, want) {
			t.Fatalf("reply lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `reply="yes"`) {
		t.Fatalf("an outcome asked for a reply:\n%s", got)
	}
}

func TestSessionStartReplyReportsAFailure(t *testing.T) {
	w := &replyWorld{callerOK: true, statuses: []wire.SessionStatus{wire.SessionStatusFailed}}
	s, wg := replyTools(w, true)
	if err := startWithReply(t, s); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if sends := w.sent(); len(sends) != 1 || !strings.Contains(sends[0], `outcome="failed"`) {
		t.Fatalf("sends: %q", sends)
	}
}

func TestSessionStartReplyWakesNobodyWhenTheCallerIsGone(t *testing.T) {
	w := &replyWorld{callerOK: false, statuses: []wire.SessionStatus{wire.SessionStatusRunning, wire.SessionStatusIdle}}
	s, wg := replyTools(w, true)
	if err := startWithReply(t, s); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if sends := w.sent(); len(sends) != 0 {
		t.Fatalf("a missing caller was sent %q", sends)
	}
}

func TestSessionStartReplyIsRefusedWhileOff(t *testing.T) {
	w := &replyWorld{callerOK: true}
	s, _ := replyTools(w, false)
	if err := startWithReply(t, s); err == nil || !strings.Contains(err.Error(), "Labs") {
		t.Fatalf("reply while off: %v", err)
	}
	if w.started {
		t.Fatal("a refused reply still started the session")
	}
	// Without reply, a start behaves as before.
	if _, _, err := s.deviceSessionStart(context.Background(), &mcp.CallToolRequest{}, deviceSessionStartInput{
		SessionStartInput: SessionStartInput{Machine: "minigpu", Agent: "claude", Folder: "/work", Prompt: "go"}}); err != nil || !w.started {
		t.Fatalf("plain start: %v started=%v", err, w.started)
	}
}

func TestSessionStartSchemaOffersReplyOnlyOnDevice(t *testing.T) {
	public := toolSchema(t, Public, "session_start")
	device := toolSchema(t, Device, "session_start")
	if strings.Contains(public, `"reply"`) {
		t.Fatalf("public session_start offers reply: %s", public)
	}
	if !strings.Contains(device, `"reply"`) || !strings.Contains(device, `"prompt"`) || !strings.Contains(device, `"machine"`) {
		t.Fatalf("local session_start: %s", device)
	}
}

func toolSchema(t *testing.T, place Place, name string) string {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := (&Tools{}).Server(place, nil).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range res.Tools {
		if tl.Name == name {
			raw, _ := json.Marshal(tl.InputSchema)
			return string(raw)
		}
	}
	t.Fatalf("%s was not listed", name)
	return ""
}
