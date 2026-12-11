package pi

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/harness/feed"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// runtime is one open session on one `pi --mode rpc` process.
type runtime struct {
	a       *Adapter
	id      string // the Outpost session
	cwd     string
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	dir     string // the bridge and the prompt, removed when the process is gone
	stderr  tailBuffer
	out     *feed.Feed
	done    chan struct{}
	servers []session.MCPServer
	names   map[string]string // an MCP server's name in tool names -> its own

	writeMu sync.Mutex
	seq     atomic.Int64
	// control makes StartTurn, Steer, Interrupt and the end of a run one at a time: each sends
	// commands and waits for their answers, and their order is what Pi's queue goes by.
	control sync.Mutex

	mu       sync.Mutex // the reader and the callers share everything below
	calls    map[string]chan reply
	native   string
	model    string // provider/id
	effort   string // Pi's thinking level
	config   session.Config
	commands []session.ComposerCommand
	closed   bool
	exited   bool
	seen     map[string]bool // unknown shapes already reported
	requests map[string]*pending
	fresh    bool          // Pi had no conversation to resume and made a new one: said in the next turn
	early    chan struct{} // closed when a question opens the turn before Pi has taken its prompt
	turn
}

// turn is what the runtime knows of the turn it is in.
type turn struct {
	active      bool // the service has been told a turn started, and not that it ended
	prompting   bool // a prompt is waiting for Pi's answer
	running     bool // Pi is between agent_start and agent_settled
	settling    bool // the run is over and the steers it never took are being taken back
	interrupted bool // the person stopped it
	aborted     bool // Pi said the run was aborted
	ended       int
	stop        string // the last assistant message's stop reason
	problem     string // its error, or the last failed retry's
	usage       session.Usage
	counted     bool
	tools       map[string]*tool
	order       []string
	blocks      map[int]*text
	compacting  string
	retrying    string
	attempts    int
	held        []session.AdapterEvent // notices said while a prompt was being answered
	steers      []steer                // steered in, not yet seen taken
	missed      []steer                // taken back from Pi's queue: answered next
	clearing    bool                   // a clear_queue is on its way
}

// steer is a message steered into a run, kept until Pi takes it.
type steer struct {
	id     string
	text   string
	images []acp.Object
}

type reply struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
}

func newRuntime(a *Adapter, s session.Session, cmd *exec.Cmd, stdin io.WriteCloser, dir string, servers []session.MCPServer) *runtime {
	names := map[string]string{}
	for _, srv := range servers {
		names[mangle(srv.Name)] = srv.Name
	}
	return &runtime{a: a, id: s.ID, cwd: s.Cwd, cmd: cmd, stdin: stdin, dir: dir, servers: servers, names: names,
		out: feed.New(), done: make(chan struct{}), calls: map[string]chan reply{}, seen: map[string]bool{},
		requests: map[string]*pending{}, config: session.Config{Mode: s.Mode, Plan: s.Plan, Model: s.Model, Effort: s.Effort}}
}

// mangle is an MCP server's name as Pi puts it in its tools' names.
func mangle(name string) string {
	return strings.Map(func(r rune) rune {
		if r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, name)
}

// home is the home folder of Pi's process, where its ~ points.
func (rt *runtime) home() string { return hostenv.HomeOf(rt.cmd.Env) }

func (rt *runtime) Events() <-chan session.AdapterEvent { return rt.out.Events() }
func (rt *runtime) Done() <-chan struct{}               { return rt.done }

func (rt *runtime) Configure(c session.Config) error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.config = c
	return nil
}

// StopTask: Pi runs nothing in the background.
func (rt *runtime) StopTask(string) error {
	return errors.New("Pi has no background tasks to stop")
}

// Inspect reports the MCP servers the session was given. Pi does not say how they are doing.
func (rt *runtime) Inspect(context.Context) (*session.Details, error) {
	return &session.Details{MCPServers: slices.Clone(rt.servers)}, nil
}

func (rt *runtime) ComposerCommands() ([]session.ComposerCommand, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return slices.Clone(rt.commands), nil
}

func (rt *runtime) HasSlashCommand(token string) bool {
	list, _ := rt.ComposerCommands()
	return session.HasCommand(list, token)
}

// Close asks Pi to shut down, then ends its process group if it has not gone in a moment.
func (rt *runtime) Close() error {
	rt.mu.Lock()
	if !rt.closed {
		rt.closed = true
		rt.cancelRequests("Outpost closed the session.")
	}
	rt.mu.Unlock()
	_ = rt.stdin.Close()
	go func() {
		select {
		case <-rt.done:
			return
		case <-time.After(2 * time.Second):
		}
		_ = procgroup.Stop(rt.cmd.Process.Pid)
		select {
		case <-rt.done:
		case <-time.After(5 * time.Second):
			_ = procgroup.Kill(rt.cmd.Process.Pid)
		}
	}()
	return nil
}

func (rt *runtime) write(v acp.Object) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	rt.writeMu.Lock()
	defer rt.writeMu.Unlock()
	if f, ok := rt.stdin.(*os.File); ok {
		_ = f.SetWriteDeadline(time.Now().Add(10 * time.Second))
	}
	if rt.a.OnWire != nil {
		rt.a.OnWire(rt.id, "out", b)
	}
	_, err = rt.stdin.Write(append(b, '\n'))
	return err
}

// call sends a command and waits for Pi's answer, decoded into result unless that is nil.
func (rt *runtime) call(ctx context.Context, cmd acp.Object, result any) error {
	data, err := rt.send(ctx, cmd)
	if err != nil || result == nil {
		return err
	}
	if err := json.Unmarshal(data, result); err != nil {
		return fmt.Errorf("Pi answered %s in a way Outpost cannot read", cmd["type"])
	}
	return nil
}

func (rt *runtime) send(ctx context.Context, cmd acp.Object) (json.RawMessage, error) {
	id := fmt.Sprintf("o%d", rt.seq.Add(1))
	cmd["id"] = id
	ch := make(chan reply, 1)
	rt.mu.Lock()
	if rt.exited {
		rt.mu.Unlock()
		return nil, rt.gone()
	}
	rt.calls[id] = ch
	rt.mu.Unlock()
	defer func() { rt.mu.Lock(); delete(rt.calls, id); rt.mu.Unlock() }()
	if err := rt.write(cmd); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("Pi did not answer %s: %w", cmd["type"], ctx.Err())
	case <-rt.done:
		return nil, rt.gone()
	case r := <-ch:
		if !r.Success {
			return nil, errors.New(cmp.Or(r.Error, "Pi refused "+fmt.Sprint(cmd["type"])))
		}
		return r.Data, nil
	}
}

// gone is why a command will never be answered: what Pi said as it went, if anything.
func (rt *runtime) gone() error {
	return errors.New(cmp.Or(rt.stderr.String(), "Pi exited"))
}

func (rt *runtime) read(stdout io.Reader, gone func()) {
	r := bufio.NewReaderSize(stdout, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		// Records end at LF only: U+2028 and U+2029 can be inside a string.
		line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte{'\n'}), []byte{'\r'})
		if len(line) > 0 {
			if rt.a.OnWire != nil {
				rt.a.OnWire(rt.id, "in", line)
			}
			rt.receive(line)
		}
		if err != nil {
			break
		}
	}
	_ = rt.stdin.Close()
	waitErr := rt.cmd.Wait()
	ownGone(rt.cmd.Process.Pid)
	os.RemoveAll(rt.dir)
	gone()
	exit := session.AdapterEvent{Kind: session.EventExit, Status: session.TurnInterrupted}
	rt.mu.Lock()
	rt.exited = true
	// Nothing Pi asked can be answered now; the exit settles each request for the person.
	clear(rt.requests)
	if rt.active {
		rt.finishText()
	}
	if !rt.closed {
		exit.Status = session.TurnFailed
		why := cmp.Or(rt.stderr.String(), "Pi stopped unexpectedly.")
		if waitErr != nil && rt.stderr.String() == "" {
			why = "Pi stopped unexpectedly: " + waitErr.Error()
		}
		exit.Failure = &session.Failure{Class: "transport", Message: why}
	}
	rt.mu.Unlock()
	rt.out.Finish(exit)
	close(rt.done)
}

// receive takes one record from Pi.
func (rt *runtime) receive(line []byte) {
	var head struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if json.Unmarshal(line, &head) != nil || head.Type == "" {
		// Not the protocol: Pi keeps stdout for it, so this is something else writing there.
		raw, _ := json.Marshal(string(line))
		rt.mu.Lock()
		rt.unknown("stdout line", raw)
		rt.mu.Unlock()
		return
	}
	if head.Type == "response" {
		var r reply
		_ = json.Unmarshal(line, &r)
		rt.mu.Lock()
		ch := rt.calls[head.ID]
		delete(rt.calls, head.ID)
		rt.mu.Unlock()
		if ch != nil {
			ch <- r
		}
		return
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.record(head.Type, line)
}

// unknown reports, once, a shape this adapter has no mapping for (the shape flywheel).
func (rt *runtime) unknown(where string, raw json.RawMessage) {
	if rt.seen[where] || rt.a.OnUnknown == nil {
		return
	}
	rt.seen[where] = true
	rt.a.OnUnknown("pi "+where, raw)
}

// refresh asks Pi how full its context is, and which commands it offers.
func (rt *runtime) refresh(commands bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var stats struct {
		Context *struct {
			Tokens *int64 `json:"tokens"`
			Window int64  `json:"contextWindow"`
		} `json:"contextUsage"`
	}
	if rt.call(ctx, acp.Object{"type": "get_session_stats"}, &stats) == nil {
		if c := stats.Context; c != nil && c.Tokens != nil && c.Window > 0 {
			rt.out.Send(session.AdapterEvent{Kind: session.EventMeta, ContextUsage: &session.ContextUsage{Used: *c.Tokens, Window: c.Window}})
		}
	}
	if !commands {
		return
	}
	var list struct {
		Commands []struct{ Name, Description string }
	}
	if rt.call(ctx, acp.Object{"type": "get_commands"}, &list) != nil {
		return
	}
	found := make([]session.ComposerCommand, 0, len(list.Commands)+1)
	found = append(found, session.ComposerCommand{Token: "/compact", Description: "Summarize this conversation to free up context"})
	for _, c := range list.Commands {
		if c.Name != "" {
			found = append(found, session.ComposerCommand{Token: "/" + c.Name, Description: c.Description})
		}
	}
	rt.mu.Lock()
	rt.commands = found
	rt.mu.Unlock()
}

// tailBuffer keeps the end of Pi's stderr, to explain an exit.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4096 {
		t.buf = t.buf[len(t.buf)-4096:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}
