// Package claudecode drives Claude Code: the `claude` CLI in stream-json mode, one process per
// open session, JSON lines on stdin and stdout (docs/contract.md, section 6a). This file is the
// translation between the CLI's own messages and the session contract, with no I/O in it.
package claudecode

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/mcpapp"
	"github.com/andyjmorgan/outpost/internal/host/harness/mcpicon"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// maxOutput is how much of a tool's output an item keeps: the tail, since that is where a
// command says how it ended.
const maxOutput = 64 << 10

// Translator holds what must be remembered between lines of one CLI process.
type Translator struct {
	commands        []session.ComposerCommand
	commandsChanged bool
	commandPrompt   string
	localOutput     []string
	// OnUnknown is told about a line or tool shape this code does not know (the shape flywheel).
	OnUnknown func(where string, raw json.RawMessage)
	// OnRateLimit is given each rate_limit_event line (the account's limits, during a turn).
	OnRateLimit func(raw json.RawMessage)
	// Icons are the MCP servers' icons, passed on with their tool steps once Icons.Fetch is set.
	Icons mcpicon.Servers
	// views is what the tool servers say of their tools' views (SetViews). A call to a tool it
	// does not know sets viewsWanted, and waits in unplaced until the servers have been read.
	views       mcpapp.Catalog
	viewsWanted bool
	unplaced    []unplacedTool

	inTurn       bool
	interrupting bool
	messages     map[string]*message // by API message id
	tools        map[string]*tool    // by tool_use id
	requests     map[string]*request // by control request id
	tasks        []session.BackgroundTask
	// What is known of each task beyond the CLI's list of them, by task id, and the task each
	// starting tool call began.
	taskInfo   map[string]*session.BackgroundTask
	taskOf     map[string]string
	agentTasks map[string]*tool // stable across run notifications and resumed tasks
	// A tool call that starts a task (a sub-agent, a background command, a monitor) can return
	// while the task goes on, so its card follows the task and not the call.
	taskOpen map[string]bool  // tool_use ids whose task has started and not ended
	detached map[string]*tool // calls that returned while their task ran on
	// endedFiles are the output files of commands that ended, until the runtime has read the
	// last of what they printed.
	endedFiles map[string]string
	// The CLI works through prompts one at a time, ending each with a result; it echoes each
	// prompt (by the uuid it was sent with) before that prompt's result. prompts are the ones
	// sent and not yet ended, oldest first. A turn ended here, because the CLI said nothing
	// after a stop, is abandoned: its result may still come, and must not end a later turn.
	prompts   []string
	abandoned map[string]bool
	// steers are messages sent into the running turn (priority "next") that the CLI has not
	// taken up yet. The CLI echoes one as it takes it into the turn; one it runs by itself (a
	// slash command) is never echoed, and only its command_lifecycle says it was started. Any
	// still waiting when the turn's result comes are answered together in one more turn, with a
	// result of its own: it is the next prompt, ahead of anything sent since.
	steers   []steer
	took     bool       // the turn made for missed steers has taken up at least one of them
	stopNext bool       // the stopped turn's left-over steers are answered next: stop that turn too
	ended    int        // turn ends reported (EventTurnEnded), for TurnInput.TurnsEnded
	turnSeq  int        // names the turns the CLI starts by itself, which have no prompt
	rejected *time.Time // when a limit the CLI said it hit this turn resets
	strays   []session.AdapterEvent
	parent   string // the sub-agent item the line being translated belongs to, if any
	unknowns map[string]int
	// The compaction under way: its item's key, from the status that started it until the
	// boundary that ends it.
	compacting string
}

type steer struct {
	uuid, messageID string
	missed          bool // a turn has ended without it: it was left for a turn of its own
}

type message struct {
	blocks []*block
}

type block struct {
	index int
	kind  string // text | thinking
	text  strings.Builder
	final bool
}

type tool struct {
	id, parent string
	kind       string
	calls      map[string]bool
	runs       map[string]int // count reported by each native run
	activeRun  string
	body       map[string]any
	blocked    string // why a rule, the classifier or a hook refused the call
}

// unplacedTool is a finished MCP tool step whose server's tools were not yet known, so nobody
// could say whether it has a view.
type unplacedTool struct {
	tl         *tool
	status     string
	structured json.RawMessage
}

type request struct {
	elicitation bool
	input       json.RawMessage
	suggestions json.RawMessage
	questions   []session.Question
}

// Result is what one line of output amounts to.
type Result struct {
	Events []session.AdapterEvent
	// Replies are lines to write back to the CLI at once.
	Replies []any
	// Control is set when the line answered one of our control requests.
	Control *ControlResponse
	// Interrupt asks for the CLI's turn to be stopped.
	Interrupt bool
}

// ControlResponse is the CLI's answer to a control request we sent.
type ControlResponse struct {
	RequestID string
	OK        bool
	Error     string
	Body      json.RawMessage
}

func NewTranslator() *Translator {
	return &Translator{messages: map[string]*message{}, tools: map[string]*tool{}, requests: map[string]*request{}}
}

// InTurn reports whether the CLI is working on a turn.
func (t *Translator) InTurn() bool { return t.inTurn }

// EndTurn ends the turn from our side: the CLI was interrupted and said nothing more.
func (t *Translator) EndTurn(status string) session.AdapterEvent {
	t.localOutput = nil
	t.commandPrompt = ""
	t.ended++
	t.inTurn, t.interrupting, t.rejected, t.compacting = false, false, nil, ""
	t.messages = map[string]*message{}
	t.requests = map[string]*request{}
	t.tools = map[string]*tool{}
	return session.AdapterEvent{Kind: session.EventTurnEnded, Status: status}
}

// Interrupting marks that the user asked to stop, so the result that follows is an interrupt
// and not a failure.
func (t *Translator) Interrupting() { t.interrupting = true }

// Prompted notes a prompt written to the CLI, by the uuid it was sent with.
func (t *Translator) Prompted(uuid string) { t.prompts = append(t.prompts, uuid) }

// Ended is how many turn ends this translator has reported.
func (t *Translator) Ended() int { return t.ended }

// Steered notes a message written into the running turn: the uuid it was sent with, and the
// message's own id.
func (t *Translator) Steered(uuid, messageID string) {
	t.steers = append(t.steers, steer{uuid: uuid, messageID: messageID})
}

// missedSteers: a turn has ended with steers the CLI has not taken in. It answers them in one
// more turn, next, which becomes the oldest prompt. They stay noted until the CLI takes them up
// (or the process ends): any still waiting when that turn ends were left for yet another,
// unless it took up none of them (steersTurnEnded). It returns their message ids, for the
// service.
func (t *Translator) missedSteers(abandoned bool) []string {
	if len(t.steers) == 0 {
		return nil
	}
	t.took = false
	ids := make([]string, 0, len(t.steers))
	for i, st := range t.steers {
		t.steers[i].missed = true
		ids = append(ids, st.messageID)
	}
	next := "steers:" + t.steers[0].uuid
	t.prompts = append([]string{next}, t.prompts...)
	if abandoned {
		// The user stopped the turn these were sent into. Their turn is stopped too once it
		// starts; until then it is not this session's to show.
		if t.abandoned == nil {
			t.abandoned = map[string]bool{}
		}
		t.abandoned[next] = true
		t.stopNext = true
	}
	return ids
}

// takeSteer: the CLI has taken up the steer sent as uuid, so it is no longer waiting. It reports
// whether that began a turn that must be stopped: the one a stopped turn's steers were left for.
func (t *Translator) takeSteer(uuid string) (stop bool) {
	for i, st := range t.steers {
		if st.uuid != uuid {
			continue
		}
		t.steers = append(t.steers[:i:i], t.steers[i+1:]...)
		if st.missed {
			t.took = true
		}
		if t.stopNext && t.draining() {
			t.stopNext = false
			return true
		}
		return false
	}
	return false
}

// steersTurnEnded: the turn the CLI ran for missed steers has ended. Had it taken up none of
// them, they would be reported as missed again at this end and at every one after it, each
// time as a turn the CLI never runs. They are forgotten instead.
func (t *Translator) steersTurnEnded() {
	if t.took {
		return
	}
	t.steers = slices.DeleteFunc(t.steers, func(st steer) bool { return st.missed })
	if len(t.steers) == 0 {
		t.stopNext = false
	}
}

// Current names the turn in progress: the oldest prompt not yet ended and not abandoned, or a
// turn the CLI started by itself. "" when nothing is running.
func (t *Translator) Current() string {
	for _, p := range t.prompts {
		if !t.abandoned[p] {
			return p
		}
	}
	if t.inTurn {
		return fmt.Sprintf("self:%d", t.turnSeq)
	}
	return ""
}

// Abandon ends the turn named by Current, if it is still the one in progress: the CLI was asked
// to stop and has said nothing since. A later turn is never ended in its place.
func (t *Translator) Abandon(turn string) (session.AdapterEvent, bool) {
	if turn == "" || t.Current() != turn {
		return session.AdapterEvent{}, false
	}
	if !strings.HasPrefix(turn, "self:") {
		if t.abandoned == nil {
			t.abandoned = map[string]bool{}
		}
		t.abandoned[turn] = true
	}
	return t.EndTurn(session.TurnInterrupted), true
}

// draining: the CLI is still on a prompt whose turn was abandoned. What it says until that
// prompt's result belongs to a turn that is over, not to whatever runs now.
func (t *Translator) draining() bool { return len(t.prompts) > 0 && t.abandoned[t.prompts[0]] }

// echoed: the CLI has taken up the prompt sent as uuid, so every prompt before it is behind it.
func (t *Translator) echoed(uuid string) {
	for i, p := range t.prompts {
		if p == uuid {
			for _, done := range t.prompts[:i] {
				delete(t.abandoned, done)
			}
			t.prompts = t.prompts[i:]
			return
		}
	}
}

// Gone settles what the process took with it when it ended: tasks still running in the
// background, whose cards the service would otherwise leave running.
func (t *Translator) Gone() []session.AdapterEvent {
	var out []session.AdapterEvent
	for id, tl := range t.detached {
		delete(t.detached, id)
		tl.finished("stopped", "")
		out = append(out, tl.event(session.ItemInterrupted))
	}
	return out
}

type line struct {
	Type            string          `json:"type"`
	Subtype         string          `json:"subtype"`
	SessionID       string          `json:"session_id"`
	UUID            string          `json:"uuid"`
	ParentToolUseID *string         `json:"parent_tool_use_id"`
	IsReplay        bool            `json:"isReplay"`
	APIMessageID    string          `json:"api_message_id"`
	Model           string          `json:"model"`
	Message         json.RawMessage `json:"message"`
	Event           json.RawMessage `json:"event"`
	ToolUseResult   json.RawMessage `json:"tool_use_result"`
	RequestID       string          `json:"request_id"`
	Request         json.RawMessage `json:"request"`
	Response        json.RawMessage `json:"response"`
	Tasks           json.RawMessage `json:"tasks"`
	RunID           string          `json:"run_id"`
	TaskID          string          `json:"task_id"`
	Summary         string          `json:"summary"`
	ToolUseID       string          `json:"tool_use_id"`
	Status          string          `json:"status"`
	OutputFile      string          `json:"output_file"`
	Patch           *struct {
		Status  string  `json:"status"`
		EndTime float64 `json:"end_time"`
	} `json:"patch"`
	CompactResult   string `json:"compact_result"`
	Trigger         string `json:"trigger"`
	CompactMetadata *struct {
		PreTokens  int64 `json:"pre_tokens"`
		PostTokens int64 `json:"post_tokens"`
	} `json:"compact_metadata"`

	RateLimit *struct {
		Status   string  `json:"status"`
		ResetsAt float64 `json:"resetsAt"`
	} `json:"rate_limit_info"`

	// result
	IsError        bool            `json:"is_error"`
	ResultText     json.RawMessage `json:"result"`
	APIErrorStatus *int            `json:"api_error_status"`
	Usage          *struct {
		ToolUses   *int  `json:"tool_uses"`
		Input      int64 `json:"input_tokens"`
		Output     int64 `json:"output_tokens"`
		CacheRead  int64 `json:"cache_read_input_tokens"`
		CacheWrite int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// System subtypes that carry nothing the contract shows.
var quietSystem = map[string]bool{
	"thinking_tokens": true, "status": true, "api_retry": true, "hook_started": true, "hook_progress": true,
	"hook_response": true, "local_command_output": true, "files_persisted": true,
	"session_state_changed": true, "session_title_changed": true,
	"task_summary": true, "post_turn_summary": true, "permission_check_status": true, "ui_panes": true,
	"commands_changed": true, "dev_intent": true,
	// What a first-party host keeps about the session (the artifacts it has made, with their
	// addresses). The tool call that made each one already says so.
	"session_metadata": true,
}

// Top-level types that carry nothing the contract shows (rate limits are read elsewhere).
var quietTypes = map[string]bool{"rate_limit_event": true, "keep_alive": true, "tool_progress": true, "command_lifecycle": true}

// Line translates one line of the CLI's stdout.
func (t *Translator) Line(raw []byte) (res Result) {
	// Whatever was not understood goes out with this line's events, so it is never held back
	// waiting for a line that may not come.
	defer func() {
		res.Events = append(res.Events, t.strays...)
		t.strays = nil
		t.parent = ""
	}()
	var l line
	if err := json.Unmarshal(raw, &l); err != nil {
		t.unknown("claude not json", raw)
		return
	}
	if l.Type == "" {
		t.unknown("claude line without a type", raw)
		return
	}
	parent := ""
	if l.ParentToolUseID != nil && *l.ParentToolUseID != "" {
		parent = "tool:" + *l.ParentToolUseID
	}
	t.parent = parent
	emit := func(e session.AdapterEvent) {
		if e.Request != nil {
			e.Request.ParentKey = parent
		}
		res.Events = append(res.Events, e)
	}
	if t.draining() {
		// The stopped turn's last words. Shown nowhere (its turn is settled, and the one running
		// now is not theirs), except that a question it asks is refused, so the CLI moves on.
		switch l.Type {
		case "stream_event", "assistant":
			return
		case "user":
			if !l.IsReplay {
				return
			}
		}
	}
	working := func() {
		if !t.inTurn && parent == "" {
			if t.Current() == "" {
				t.turnSeq++ // no prompt of ours is waiting: the CLI started this one by itself
			}
			t.inTurn = true
			emit(session.AdapterEvent{Kind: session.EventTurnStarted})
		}
	}
	// Child messages identify the actual model, including when the Agent call omitted it.
	reportChildModel := func(model string) {
		if l.ParentToolUseID == nil || model == "" || model == "<synthetic>" {
			return
		}
		id := *l.ParentToolUseID
		tl := cmp.Or(t.tools[id], t.detached[id])
		if tl != nil && tl.kind == "subagent" && tl.body["model"] != model {
			tl.body["model"] = model
			emit(tl.event(session.ItemRunning))
		}
	}

	switch l.Type {
	case "system":
		switch {
		case l.Subtype == "local_command_output" && parent == "" && !t.draining():
			var output struct{ Content string }
			if json.Unmarshal(raw, &output) == nil && output.Content != "" {
				t.localOutput = append(t.localOutput, output.Content)
			}
		case l.Subtype == "commands_changed" && parent == "":
			var update struct{ Commands []cliCommand }
			if json.Unmarshal(raw, &update) == nil && update.Commands != nil {
				t.commands = claudeCommands(update.Commands)
				t.commandsChanged = true
			}
		case l.Subtype == "init":
			if parent == "" && t.commands == nil {
				var init struct {
					Names []string `json:"slash_commands"`
				}
				if json.Unmarshal(raw, &init) == nil {
					for _, name := range init.Names {
						t.commands = append(t.commands, session.ComposerCommand{Token: "/" + name})
					}
				}
			}
			e := session.AdapterEvent{Kind: session.EventMeta}
			if l.SessionID != "" {
				e.NativeSessionID = &l.SessionID
			}
			if l.Model != "" {
				e.Model = &l.Model
			}
			emit(e)
		case l.Subtype == "informational" || l.Subtype == "model_refusal_no_fallback":
			if t.draining() {
				break
			}
			var notice struct {
				Content     string `json:"content"`
				Level       string `json:"level"`
				Explanation string `json:"api_refusal_explanation"`
			}
			_ = json.Unmarshal(raw, &notice)
			level, text := "info", notice.Content
			if l.Subtype == "model_refusal_no_fallback" {
				level, text = "warning", cmp.Or(text, notice.Explanation, "Claude declined the request.")
			} else if notice.Level == "warning" {
				level = "warning"
			}
			if text != "" {
				id := l.UUID
				if id == "" {
					id = newUUID()
				}
				body, _ := json.Marshal(map[string]string{"text": text, "level": level})
				emit(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "notice:" + id, Type: "notice", Status: session.ItemCompleted, Body: body}})
			}
		case l.Subtype == "model_refusal_fallback":
			// The model refused the turn and the CLI retried it once on another model. A session
			// scope (or none) means the main thread now runs on the fallback model; local means a
			// sub-agent, /btw or background fork fell back and the session's model is unchanged.
			var fb struct {
				Original string `json:"original_model"`
				Fallback string `json:"fallback_model"`
				Scope    string `json:"scope"`
				Category string `json:"api_refusal_category"`
			}
			if json.Unmarshal(raw, &fb) != nil || fb.Fallback == "" {
				break
			}
			scope := cmp.Or(fb.Scope, "session")
			if scope == "session" {
				emit(session.AdapterEvent{Kind: session.EventMeta, Model: &fb.Fallback})
			}
			if !t.draining() {
				emit(modelSwitch("model_switch:"+cmp.Or(l.UUID, newUUID()), fb.Original, fb.Fallback, scope, fb.Category))
			}
		case l.Subtype == "code_change_published":
			var publication struct {
				Provider   string `json:"provider"`
				Repository string `json:"repo"`
				Identifier string `json:"identifier"`
				Action     string `json:"action"`
			}
			if json.Unmarshal(raw, &publication) == nil && publication.Provider == "github" && publication.Repository != "" {
				number, err := strconv.ParseInt(publication.Identifier, 10, 64)
				if err != nil {
					number = 0
				}
				emit(session.AdapterEvent{Kind: session.EventRepository, GitHubRepository: publication.Repository, PullNumber: number, PullAction: publication.Action})
			}
		case l.Subtype == "vcs_state_changed":
			var vcs struct {
				Kind string `json:"kind"`
				Cwd  string `json:"cwd"`
			}
			if json.Unmarshal(raw, &vcs) == nil && vcs.Kind == "push" && vcs.Cwd != "" {
				emit(session.AdapterEvent{Kind: session.EventRepository, RepositoryDir: vcs.Cwd})
			}
		case l.Subtype == "background_tasks_changed":
			var tasks []struct {
				ID          string `json:"task_id"`
				Type        string `json:"task_type"`
				Description string `json:"description"`
				Ambient     bool   `json:"ambient"`
			}
			_ = json.Unmarshal(l.Tasks, &tasks)
			t.tasks = t.tasks[:0]
			for _, task := range tasks {
				if task.Ambient {
					// The CLI's own housekeeping (its watch on a published artifact), not work the
					// person or the model started: nothing to show, stop or wait for.
					continue
				}
				kind := "command"
				if task.Type == "local_agent" {
					kind = "subagent"
				}
				// stop_task stops any one of them, sub-agents included.
				t.tasks = append(t.tasks, session.BackgroundTask{ID: task.ID, Kind: kind, Title: task.Description, CanStop: true})
			}
			emit(t.TasksEvent())
		case l.Subtype == "task_started":
			if tl := t.tools[l.ToolUseID]; tl != nil {
				if t.taskOpen == nil {
					t.taskOpen = map[string]bool{}
				}
				t.taskOpen[l.ToolUseID] = true
			}
			if l.TaskID != "" {
				var started struct {
					AgentType string `json:"subagent_type"`
				}
				_ = json.Unmarshal(raw, &started)
				in := t.info(l.TaskID)
				now := time.Now().UTC()
				in.StartedAt, in.AgentType = &now, started.AgentType
				if l.ToolUseID != "" {
					in.Key = "tool:" + l.ToolUseID
					t.taskOf[l.ToolUseID] = l.TaskID
					if tl := t.tools[l.ToolUseID]; tl != nil && tl.kind == "command" {
						in.Command = str(tl.body["command"])
					}
					if tl := t.tools[l.ToolUseID]; tl != nil && tl.kind == "subagent" {
						if t.agentTasks == nil {
							t.agentTasks = map[string]*tool{}
						}
						t.agentTasks[l.TaskID] = tl
						tl.body["agentId"] = l.TaskID
						in.AgentType = cmp.Or(started.AgentType, str(tl.body["agentType"]))
						tl.body["agentType"] = in.AgentType
					}
				}
				if tl := t.agentTasks[l.TaskID]; tl != nil {
					in.Key = "tool:" + tl.id
					tl.activeRun = l.RunID
					tl.recordRun(l.RunID, nil)
					emit(tl.event(session.ItemRunning))
				}
				// The background list can arrive first. Link its row to the agent's card
				// as soon as the tool use is known, even if the agent sends no progress.
				if t.listed(l.TaskID) {
					emit(t.TasksEvent())
				}
			}
		case l.Subtype == "task_progress":
			// A sub-agent's running tally: how many tools it has used and which it used last.
			var p struct {
				AgentType string `json:"subagent_type"`
				LastTool  string `json:"last_tool_name"`
				Usage     struct {
					ToolUses int `json:"tool_uses"`
				} `json:"usage"`
			}
			_ = json.Unmarshal(raw, &p)
			if l.TaskID == "" {
				break
			}
			in := t.info(l.TaskID)
			if p.AgentType != "" {
				in.AgentType = p.AgentType
			}
			changed := in.Tools != p.Usage.ToolUses || in.LastTool != p.LastTool
			in.Tools, in.LastTool = p.Usage.ToolUses, p.LastTool
			if tl := t.agentTasks[l.TaskID]; tl != nil && l.Usage != nil {
				tl.recordRun(l.RunID, l.Usage.ToolUses)
				tl.body["lastTool"] = in.LastTool
				emit(tl.event(session.ItemRunning))
			}
			if changed && t.listed(l.TaskID) {
				emit(t.TasksEvent())
			}
		case l.Subtype == "task_updated":
			// The CLI's record of a task changed. Only an end is passed on: its status, and when.
			if l.TaskID != "" && l.Patch != nil {
				if status := taskStatus(l.Patch.Status); status != "" {
					end := &session.TaskEnd{ID: l.TaskID, Status: status}
					if l.Patch.EndTime > 0 {
						at := time.UnixMilli(int64(l.Patch.EndTime)).UTC()
						end.EndedAt = &at
					}
					emit(session.AdapterEvent{Kind: session.EventTaskEnded, TaskEnd: end})
				}
			}
		case l.Subtype == "task_notification":
			// A task ended. If its tool call had already returned (it was running in the
			// background), this is when its card stops saying it is working.
			agent := t.agentTasks[l.TaskID]
			if agent != nil {
				if l.Usage != nil {
					agent.recordRun(l.RunID, l.Usage.ToolUses)
				}
				emit(agent.event(agent.finished(l.Status, l.Summary)))
			}
			delete(t.taskOpen, l.ToolUseID)
			if tl := t.detached[l.ToolUseID]; tl != nil {
				delete(t.detached, l.ToolUseID)
				if tl != agent {
					emit(tl.event(tl.finished(l.Status, l.Summary)))
				}
			}
			// A task that ended. The list normally follows, but a task can also just vanish.
			for i, task := range t.tasks {
				if task.ID == l.TaskID {
					t.tasks = append(t.tasks[:i], t.tasks[i+1:]...)
					emit(t.TasksEvent())
					break
				}
			}
			file := l.OutputFile
			if in := t.taskInfo[l.TaskID]; in != nil {
				file = cmp.Or(in.OutputFile, file)
				delete(t.taskOf, strings.TrimPrefix(in.Key, "tool:"))
				delete(t.taskInfo, l.TaskID)
			}
			if status := taskStatus(l.Status); status != "" && l.TaskID != "" {
				end := &session.TaskEnd{ID: l.TaskID, Status: status}
				if l.ToolUseID != "" {
					end.Key = "tool:" + l.ToolUseID
				}
				// "Background command "x" completed (exit code 1)", or "failed with exit code 3":
				// the only place the code is.
				if m := taskExitRE.FindStringSubmatch(l.Summary); m != nil && agent == nil {
					if code, err := strconv.Atoi(m[1]); err == nil {
						end.ExitCode = &code
					}
				}
				if agent == nil {
					if t.endedFiles == nil {
						t.endedFiles = map[string]string{}
					}
					t.endedFiles[l.TaskID] = file
				}
				emit(session.AdapterEvent{Kind: session.EventTaskEnded, TaskEnd: end})
			}
		case l.Subtype == "status" && l.Status == "compacting":
			// Claude repeats this status with fresh UUIDs while the same compaction runs.
			if t.compacting == "" {
				t.compacting = "compact:" + l.UUID
				emit(compaction(t.compacting, session.ItemRunning, 0, 0))
			}
		case l.Subtype == "status" && l.CompactResult != "" && l.CompactResult != "success":
			// It failed; no boundary follows.
			if t.compacting != "" {
				emit(compaction(t.compacting, session.ItemFailed, 0, 0))
				t.compacting = ""
			}
		case l.Subtype == "compact_boundary":
			key := cmp.Or(t.compacting, "compact:"+l.UUID)
			t.compacting = ""
			var before, after int64
			if m := l.CompactMetadata; m != nil {
				before, after = m.PreTokens, m.PostTokens
			}
			emit(compaction(key, session.ItemCompleted, before, after))
		case l.Subtype == "permission_denied":
			// A permission rule, the auto-mode classifier or a hook refused a call without asking.
			// The refusal comes as an error result next, which must not turn the step into a failure.
			var denied struct {
				ToolName string `json:"tool_name"`
				Message  string `json:"message"`
				Reason   string `json:"decision_reason"`
			}
			_ = json.Unmarshal(raw, &denied)
			reason := cmp.Or(denied.Reason, denied.Message, "A permission rule refused this call.")
			if tl := t.tools[l.ToolUseID]; tl != nil {
				tl.block(reason)
				emit(tl.event(session.ItemBlocked))
				break
			}
			if t.draining() {
				break
			}
			text := reason
			if denied.ToolName != "" && !strings.Contains(reason, denied.ToolName) {
				text = denied.ToolName + " was blocked: " + reason
			}
			body, _ := json.Marshal(map[string]string{"text": text, "level": "warning"})
			emit(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "notice:" + cmp.Or(l.UUID, newUUID()), Type: "notice", Status: session.ItemCompleted, Body: body}})
		case quietSystem[l.Subtype]:
		default:
			t.unknown("claude system/"+l.Subtype, raw)
		}

	case "stream_event":
		working()
		var ev struct {
			Type         string `json:"type"`
			Index        int    `json:"index"`
			ContentBlock struct {
				Type string `json:"type"`
			} `json:"content_block"`
			Delta struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
			} `json:"delta"`
			Message struct {
				ID    string `json:"id"`
				Model string `json:"model"`
			} `json:"message"`
		}
		_ = json.Unmarshal(l.Event, &ev)
		id := cmp.Or(l.APIMessageID, ev.Message.ID)
		if id == "" {
			break
		}
		m := t.message(id)
		switch ev.Type {
		case "message_start":
			reportChildModel(ev.Message.Model)
		case "content_block_start":
			if ev.ContentBlock.Type == "text" || ev.ContentBlock.Type == "thinking" {
				m.blocks = append(m.blocks, &block{index: ev.Index, kind: ev.ContentBlock.Type})
			}
		case "content_block_delta":
			b := m.at(ev.Index)
			if b == nil {
				break
			}
			b.text.WriteString(ev.Delta.Text + ev.Delta.Thinking)
			if ev.Delta.Text != "" || ev.Delta.Thinking != "" {
				emit(textItem(id, b, parent, true))
			}
		}

	case "assistant":
		working()
		var m struct {
			ID      string `json:"id"`
			Model   string `json:"model"`
			Content []struct {
				Type     string          `json:"type"`
				Text     string          `json:"text"`
				Thinking string          `json:"thinking"`
				ID       string          `json:"id"`
				Name     string          `json:"name"`
				Input    json.RawMessage `json:"input"`
			} `json:"content"`
		}
		_ = json.Unmarshal(l.Message, &m)
		reportChildModel(m.Model)
		msg := t.message(cmp.Or(m.ID, l.UUID))
		for _, c := range m.Content {
			switch c.Type {
			case "text", "thinking":
				text := c.Text + c.Thinking
				b := msg.next(c.Type)
				if text != "" {
					b.text.Reset()
					b.text.WriteString(text)
				}
				b.final = true
				// Nothing streamed and nothing here: an empty thinking block, not worth a row.
				if b.text.Len() > 0 {
					emit(textItem(cmp.Or(m.ID, l.UUID), b, parent, false))
				}
			case "tool_use":
				emit(t.toolUse(c.ID, c.Name, c.Input, parent, m.Model))
				if l.ParentToolUseID != nil && c.ID != "" {
					if tl := cmp.Or(t.tools[*l.ParentToolUseID], t.detached[*l.ParentToolUseID]); tl != nil && tl.kind == "subagent" {
						if tl.calls == nil {
							tl.calls = map[string]bool{}
						}
						if !tl.calls[c.ID] {
							tl.calls[c.ID] = true
							count, _ := tl.body["toolCount"].(int)
							tl.body["toolCount"] = max(count, len(tl.calls))
							emit(tl.event(session.ItemRunning))
						}
					}
				}
			case "redacted_thinking", "server_tool_use", "web_search_tool_result", "image", "document":
			default:
				t.unknown("claude content/"+c.Type, raw)
			}
		}

	case "user":
		if l.IsReplay {
			if t.takeSteer(l.UUID) {
				// The stopped turn's steers have started a turn of their own: stop it.
				res.Interrupt = true
			}
			t.echoed(l.UUID) // our own prompt, echoed as the CLI takes it up
			break
		}
		var m struct {
			Content json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(l.Message, &m)
		var blocks []struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
			IsError   bool            `json:"is_error"`
		}
		if json.Unmarshal(m.Content, &blocks) != nil {
			break // a string: a sub-agent's prompt, or a replayed prompt
		}
		for _, b := range blocks {
			if b.Type == "tool_result" {
				if e, ok := t.toolResult(b.ToolUseID, b.Content, b.IsError, l.ToolUseResult); ok {
					emit(e)
				}
			}
		}

	case "control_request":
		var req struct {
			Subtype     string          `json:"subtype"`
			AgentID     string          `json:"agent_id"`
			ToolName    string          `json:"tool_name"`
			Input       json.RawMessage `json:"input"`
			Title       string          `json:"title"`
			BlockedPath string          `json:"blocked_path"`
			Suggestions json.RawMessage `json:"permission_suggestions"`
			Server      string          `json:"mcp_server_name"`
			Message     string          `json:"message"`
			Mode        string          `json:"mode"`
			URL         string          `json:"url"`
		}
		_ = json.Unmarshal(l.Request, &req)
		if agent := t.agentTasks[req.AgentID]; parent == "" && agent != nil {
			parent = "tool:" + agent.id
			t.parent = parent // so an unsupported request's card goes under that agent too
		}
		if t.draining() {
			response := map[string]any{"behavior": "deny", "message": "The user stopped this turn.", "interrupt": true}
			if req.Subtype == "elicitation" {
				response = map[string]any{"action": "cancel"}
			}
			res.Replies = append(res.Replies, controlReply(l.RequestID, response, ""))
			break
		}
		if req.Subtype == "elicitation" && req.Mode == "url" {
			link, err := url.Parse(req.URL)
			if err == nil && (link.Scheme == "https" || link.Scheme == "http") && link.Hostname() != "" && l.RequestID != "" {
				working()
				t.requests[l.RequestID] = &request{elicitation: true}
				detail, _ := json.Marshal(map[string]string{"message": req.Message, "server": req.Server, "url": req.URL})
				emit(session.AdapterEvent{Kind: session.EventRequestOpened, Request: &session.RequestOpen{
					Key: l.RequestID, Kind: "elicitation", Title: cmp.Or(req.Server, "A tool server") + " needs your input",
					Detail: detail, Options: []session.Option{{Decision: "accept", Label: "I’m done, continue"}, {Decision: "decline", Label: "Decline"}, {Decision: "cancel", Label: "Cancel"}},
				}})
				break
			}
		}
		if req.Subtype != "can_use_tool" {
			// Hooks and anything else this client did not register for: refused, so the CLI is
			// not left waiting, and shown, since it is a shape this code does not know.
			res.Replies = append(res.Replies, controlReply(l.RequestID, "", "unsupported control request: "+req.Subtype))
			t.unknown("claude control_request/"+req.Subtype, raw)
			break
		}
		working()
		emit(t.permission(l.RequestID, req.ToolName, req.Input, req.Title, req.BlockedPath, req.Suggestions))

	case "control_cancel_request":
		if _, ok := t.requests[l.RequestID]; ok {
			delete(t.requests, l.RequestID)
			emit(session.AdapterEvent{Kind: session.EventRequestClosed, RequestKey: l.RequestID, Outcome: session.RequestCancelled})
		}

	case "control_response":
		var r struct {
			Subtype   string          `json:"subtype"`
			RequestID string          `json:"request_id"`
			Error     string          `json:"error"`
			Response  json.RawMessage `json:"response"`
		}
		_ = json.Unmarshal(l.Response, &r)
		res.Control = &ControlResponse{RequestID: r.RequestID, OK: r.Subtype == "success", Error: r.Error, Body: r.Response}

	case "result":
		command := t.commandPrompt != "" && t.commandPrompt == t.Current()
		if len(t.prompts) > 0 {
			head := t.prompts[0]
			t.prompts = t.prompts[1:]
			if strings.HasPrefix(head, "steers:") {
				t.steersTurnEnded()
			}
			if t.abandoned[head] {
				// The result of a turn already ended here. It ends nothing now.
				delete(t.abandoned, head)
				t.messages = map[string]*message{}
				t.missedSteers(true)
				break
			}
		}
		e := session.AdapterEvent{Kind: session.EventTurnEnded, Status: session.TurnCompleted}
		if l.Usage != nil {
			e.Usage = &session.Usage{Input: l.Usage.Input, Output: l.Usage.Output, CacheRead: l.Usage.CacheRead, CacheWrite: l.Usage.CacheWrite}
		}
		if l.IsError || strings.HasPrefix(l.Subtype, "error") {
			var text string
			_ = json.Unmarshal(l.ResultText, &text)
			switch {
			case t.interrupting:
				e.Status = session.TurnInterrupted
			default:
				e.Status = session.TurnFailed
				e.Failure = &session.Failure{Class: failureClass(l.APIErrorStatus, text), Message: cmp.Or(text, "The turn ended with "+cmp.Or(l.Subtype, "an error")+".")}
				if t.rejected != nil && e.Failure.Class == "provider" {
					e.Failure.Class = "usage_limit" // the CLI said a limit was hit before this
				}
				if e.Failure.Class == "usage_limit" {
					if at, ok := resetFromText(text, time.Now()); ok {
						e.Failure.ResetAt = &at
					} else {
						e.Failure.ResetAt = t.rejected
					}
				}
			}
		}
		if command && !l.IsError && l.Subtype == "success" && len(t.localOutput) == 0 && !t.hasAssistantText("") {
			var text string
			if json.Unmarshal(l.ResultText, &text) == nil && text != "" {
				t.localOutput = append(t.localOutput, text)
			}
		}
		for i, text := range t.localOutput {
			if t.hasAssistantText(text) {
				continue
			}
			b := &block{kind: "text", index: i}
			b.text.WriteString(text)
			emit(textItem("command:"+cmp.Or(l.UUID, t.commandPrompt), b, "", false))
		}
		t.localOutput = nil
		if command {
			t.commandPrompt = ""
		}
		stopped := t.interrupting
		t.inTurn, t.interrupting, t.rejected, t.compacting = false, false, nil, ""
		t.messages = map[string]*message{}
		clear(t.requests)
		if stopped {
			t.missedSteers(true) // the user stopped the turn they were for: they are stopped too
		} else {
			e.Steered = t.missedSteers(false)
		}
		t.ended++
		emit(e)

	case "command_lifecycle":
		// The CLI's word on each message it was sent, by the uuid it was sent with: queued,
		// started, then completed or cancelled. A slash command it runs by itself is never echoed
		// as a user line, so this is the only sign that a steer is no longer waiting.
		var c struct {
			UUID  string `json:"command_uuid"`
			State string `json:"state"`
		}
		if json.Unmarshal(raw, &c) == nil && c.UUID != "" && c.State != "" && c.State != "queued" {
			if t.takeSteer(c.UUID) && c.State == "started" {
				res.Interrupt = true
			}
		}

	case "conversation_reset":
		// /clear (trigger "clear") started a new conversation. Its new_conversation_id is this
		// line's own uuid, not a session id: the CLI writes the new conversation under a fresh
		// session id, which the system/init straight after this line reports (and so becomes
		// the one resume and fork use).
		emit(reset("reset:"+l.UUID, l.Trigger))

	default:
		if l.Type == "rate_limit_event" && t.OnRateLimit != nil {
			t.OnRateLimit(raw)
		}
		if l.Type == "rate_limit_event" && l.RateLimit != nil && l.RateLimit.Status == "rejected" && l.RateLimit.ResetsAt > 0 {
			at := time.Unix(int64(l.RateLimit.ResetsAt), 0).UTC()
			t.rejected = &at
		}
		if !quietTypes[l.Type] {
			t.unknown("claude "+l.Type, raw)
		}
	}
	return res
}

// unknown reports a shape this code has no mapping for. It is recorded for the flywheel and
// also put in the conversation, so nothing the CLI said disappears: one card per kind of
// shape, counting how often it has come.
func (t *Translator) unknown(where string, raw json.RawMessage) {
	if t.OnUnknown != nil {
		t.OnUnknown(where, raw)
	}
	if t.unknowns == nil {
		t.unknowns = map[string]int{}
	}
	key := "unknown:" + where
	if t.parent != "" {
		key = "unknown:" + t.parent + ":" + where
	}
	t.unknowns[key]++
	sample := string(raw)
	if len(sample) > 4096 {
		sample = sample[:4096] + "…"
	}
	body, _ := json.Marshal(map[string]any{"where": where, "sample": sample, "count": t.unknowns[key]})
	t.strays = append(t.strays, session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: key, ParentKey: t.parent, Type: "unknown", Status: session.ItemCompleted, Body: body}})
}

// failureClass sorts a failed turn by what it says. An HTTP 429 alone is not a quota: the
// provider also answers 429 when it is short of capacity ("All credentials for model … are
// cooling down"), which waiting a moment fixes, not a reset.
func failureClass(status *int, text string) string {
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "usage limit"), strings.Contains(lower, "rate limit"), strings.Contains(lower, "limit reached"),
		strings.Contains(lower, "hit your") && strings.Contains(lower, "limit"):
		return "usage_limit"
	case status != nil && (*status == 401 || *status == 403):
		return "permission"
	case strings.Contains(lower, "not logged in"), strings.Contains(lower, "please run /login"):
		// The CLI has no sign-in at all: it says so without asking the API, so there is no status.
		return "permission"
	default:
		return "provider"
	}
}

var (
	resetEpochRE = regexp.MustCompile(`\|(\d{10})\b`)
	resetClockRE = regexp.MustCompile(`(?i)resets\s+(?:at\s+)?(\d{1,2})(?::(\d{2}))?\s*(am|pm)(?:\s*\(([^)]+)\))?`)
)

// resetFromText reads when a quota frees up from Claude Code's message for it:
// "Claude AI usage limit reached|1764547200" (epoch seconds), or "… resets 3pm (Europe/Dublin)"
// (the next such time in that zone, or in this machine's when none is named).
func resetFromText(text string, now time.Time) (time.Time, bool) {
	if m := resetEpochRE.FindStringSubmatch(text); m != nil {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		return time.Unix(n, 0).UTC(), true
	}
	m := resetClockRE.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, false
	}
	loc := now.Location()
	if m[4] != "" {
		if l, err := time.LoadLocation(strings.TrimSpace(m[4])); err == nil {
			loc = l
		}
	}
	hour, _ := strconv.Atoi(m[1])
	minute, _ := strconv.Atoi(cmp.Or(m[2], "0"))
	if hour == 12 {
		hour = 0
	}
	if strings.EqualFold(m[3], "pm") {
		hour += 12
	}
	local := now.In(loc)
	at := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
	if !at.After(now) {
		at = at.AddDate(0, 0, 1)
	}
	return at, true
}

func (t *Translator) message(id string) *message {
	m := t.messages[id]
	if m == nil {
		m = &message{}
		t.messages[id] = m
	}
	return m
}

func (m *message) at(index int) *block {
	for _, b := range m.blocks {
		if b.index == index {
			return b
		}
	}
	return nil
}

// next is the block a completed text or thinking block belongs to: the first one of its kind
// that streamed and is not yet final, or a new one when nothing streamed.
func (m *message) next(kind string) *block {
	for _, b := range m.blocks {
		if b.kind == kind && !b.final {
			return b
		}
	}
	b := &block{index: 1000 + len(m.blocks), kind: kind}
	m.blocks = append(m.blocks, b)
	return b
}

func (t *Translator) hasAssistantText(text string) bool {
	for _, m := range t.messages {
		for _, b := range m.blocks {
			if b.kind == "text" && b.text.Len() > 0 && (text == "" || b.text.String() == text) {
				return true
			}
		}
	}
	return false
}

func textItem(messageID string, b *block, parent string, streaming bool) session.AdapterEvent {
	typ, status := "assistant_message", session.ItemCompleted
	if b.kind == "thinking" {
		typ = "reasoning"
	}
	if streaming {
		status = session.ItemRunning
	}
	body, _ := json.Marshal(map[string]any{"text": b.text.String(), "streaming": streaming})
	return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{
		Key: fmt.Sprintf("msg:%s:%d", messageID, b.index), ParentKey: parent, Type: typ, Status: status, Body: body}}
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// toolUse turns a tool call into the item for what it does.
func (t *Translator) toolUse(id, name string, input json.RawMessage, parent, parentModel string) session.AdapterEvent {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	tl := &tool{id: id, parent: parent}
	switch name {
	case "Bash":
		tl.kind = "command"
		tl.body = map[string]any{"command": str(in["command"]), "description": str(in["description"]), "background": in["run_in_background"] == true,
			"output": "", "outputTruncated": false, "exitCode": nil}
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		tl.kind = "file_change"
		kind := "update"
		if name == "Write" {
			kind = "add"
		}
		tl.body = map[string]any{"changes": []map[string]any{{"path": cmp.Or(str(in["file_path"]), str(in["notebook_path"])), "kind": kind, "diff": ""}}}
	case "WebSearch":
		tl.kind = "web_search"
		tl.body = map[string]any{"query": str(in["query"]), "results": []any{}}
	case "Agent", "Task":
		tl.kind = "subagent"
		tl.body = map[string]any{"title": str(in["description"]), "agentType": str(in["subagent_type"]), "prompt": str(in["prompt"]), "result": "", "childSessionId": nil}
		model := str(in["model"])
		if model == "inherit" {
			model = parentModel
		}
		if model != "" && model != "<synthetic>" {
			tl.body["model"] = model
		}
	case "TodoWrite":
		tl.kind = "plan"
		var todos []struct {
			Content string `json:"content"`
			Status  string `json:"status"`
		}
		if raw, ok := in["todos"]; ok {
			b, _ := json.Marshal(raw)
			_ = json.Unmarshal(b, &todos)
		}
		steps := make([]map[string]string, 0, len(todos))
		for _, todo := range todos {
			steps = append(steps, map[string]string{"text": todo.Content, "status": todo.Status})
		}
		tl.body = map[string]any{"steps": steps}
	default:
		tl.kind = "tool"
		var server any
		if parts := strings.SplitN(name, "__", 3); len(parts) == 3 && parts[0] == "mcp" {
			server = parts[1]
		}
		tl.body = map[string]any{"name": name, "server": server, "input": in, "output": "", "isError": false}
		if s, ok := server.(string); ok {
			mcpicon.Attach(tl.body, t.Icons.Known(s))
			if srv, tool, ok := mcpapp.SplitName(name); ok {
				if _, _, known := t.views.Find(srv, tool); !known {
					t.viewsWanted = true // read while the call runs, to be there for its result
				}
			}
		}
	}
	t.tools[id] = tl
	return tl.event(session.ItemRunning)
}

// taskExitRE finds the exit code in a background command's summary, in either form the CLI
// has used: "completed (exit code 1)" and "failed with exit code 3".
var taskExitRE = regexp.MustCompile(`\bexit code (-?\d+)\b`)

// finished is the status a task that ran in the background ended with, from its notification.
// A command keeps its background flag (it says how it was run); on other cards the flag only
// meant "still working".
func (tl *tool) finished(status, summary string) string {
	switch tl.kind {
	case "subagent":
		tl.body["background"] = false
		// A sub-agent sent to the background hands back only "launched"; what it found comes
		// in the notification's summary.
		if tl.body["result"] == "" && summary != "" {
			tl.body["result"] = summary
		}
	case "tool":
		delete(tl.body, "background")
	}
	failed := false
	if m := taskExitRE.FindStringSubmatch(summary); m != nil && tl.kind == "command" {
		if code, err := strconv.Atoi(m[1]); err == nil {
			tl.body["exitCode"] = code
			failed = code != 0 // "completed (exit code 1)": it ran to the end, and failed
		}
	}
	switch {
	case status == "stopped" || status == "killed" || status == "cancelled":
		return session.ItemInterrupted // stopped, whatever code the kill left
	case status == "failed" || failed:
		return session.ItemFailed
	}
	return session.ItemCompleted
}

func (tl *tool) recordRun(run string, tools *int) {
	if tl.runs == nil {
		tl.runs = map[string]int{}
	}
	// Older CLIs lack run ids. Their progress still supplies a tool count for this call.
	run = cmp.Or(run, tl.activeRun)
	if _, exists := tl.runs[run]; !exists {
		tl.runs[run] = 0
	}
	if _, unknown := tl.runs[""]; !unknown {
		tl.body["turnCount"] = len(tl.runs)
	} else {
		delete(tl.body, "turnCount")
	}
	if tools != nil {
		tl.runs[run] = max(*tools, tl.runs[run])
		sum := 0
		for _, n := range tl.runs {
			sum += n
		}
		tl.body["toolCount"] = max(sum, len(tl.calls))
	}
}

// block records why the call was refused, where its output would be.
func (tl *tool) block(reason string) {
	tl.blocked = reason
	switch tl.kind {
	case "command":
		tl.body["output"], tl.body["outputTruncated"] = reason, false
	case "tool":
		tl.body["output"], tl.body["isError"] = reason, true
	case "file_change":
		tl.body["error"] = reason
	case "subagent":
		tl.body["result"] = reason
	}
}

func (tl *tool) event(status string) session.AdapterEvent {
	body, _ := json.Marshal(tl.body)
	return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "tool:" + tl.id, ParentKey: tl.parent, Type: tl.kind, Status: status, Body: body}}
}

func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &blocks)
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func tail(s string) (string, bool) {
	if len(s) <= maxOutput {
		return s, false
	}
	return s[len(s)-maxOutput:], true
}

// toolResult finishes a tool's item with what it returned.
func (t *Translator) toolResult(id string, content json.RawMessage, isError bool, structured json.RawMessage) (session.AdapterEvent, bool) {
	tl := t.tools[id]
	if tl == nil {
		return session.AdapterEvent{}, false
	}
	delete(t.tools, id)
	if tl.blocked != "" {
		return tl.event(session.ItemBlocked), true // the result only repeats the refusal
	}
	text, cut := tail(contentText(content))
	if tl.kind == "subagent" {
		var result struct {
			AgentID       string `json:"agentId"`
			ToolCount     *int   `json:"totalToolUseCount"`
			ResolvedModel string `json:"resolvedModel"`
			AgentType     string `json:"agentType"`
		}
		if json.Unmarshal(structured, &result) == nil {
			if result.AgentID != "" {
				tl.body["agentId"] = result.AgentID
			}
			if result.ToolCount != nil {
				known, _ := tl.body["toolCount"].(int)
				tl.body["toolCount"] = max(known, *result.ToolCount)
			}
			if result.ResolvedModel != "" {
				tl.body["model"] = result.ResolvedModel
			}
			if result.AgentType != "" {
				tl.body["agentType"] = result.AgentType
			}
		}
	}
	if t.taskOpen[id] {
		// The call came back and its task is still going: it was sent to the background (a
		// sub-agent, a command, a monitor). What came back is only "it has started", so the
		// card stays as working until the task itself says otherwise.
		if t.detached == nil {
			t.detached = map[string]*tool{}
		}
		t.detached[id] = tl
		tl.body["background"] = true
		switch tl.kind {
		case "command":
			tl.body["output"], tl.body["outputTruncated"] = text, cut
			if m := outputFileRE.FindStringSubmatch(text); m != nil && t.taskOf[id] != "" {
				t.info(t.taskOf[id]).OutputFile = m[1]
			}
		case "tool":
			tl.body["output"] = text
			t.reicon(tl, structured)
		}
		return tl.event(session.ItemRunning), true
	}
	var extra struct {
		Type            string `json:"type"`
		Interrupted     bool   `json:"interrupted"`
		StructuredPatch []struct {
			OldStart int      `json:"oldStart"`
			OldLines int      `json:"oldLines"`
			NewStart int      `json:"newStart"`
			NewLines int      `json:"newLines"`
			Lines    []string `json:"lines"`
		} `json:"structuredPatch"`
	}
	_ = json.Unmarshal(structured, &extra)
	status := session.ItemCompleted
	if isError {
		status = session.ItemFailed
	}
	switch tl.kind {
	case "command":
		tl.body["output"], tl.body["outputTruncated"] = text, cut
		if extra.Interrupted {
			status = session.ItemInterrupted
		}
	case "file_change":
		changes := tl.body["changes"].([]map[string]any)
		if extra.Type == "update" {
			changes[0]["kind"] = "update"
		}
		var diff strings.Builder
		for _, h := range extra.StructuredPatch {
			fmt.Fprintf(&diff, "@@ -%d,%d +%d,%d @@\n%s\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines, strings.Join(h.Lines, "\n"))
		}
		changes[0]["diff"], _ = tail(diff.String())
		if isError {
			tl.body["error"] = text
		}
	case "subagent":
		tl.body["result"] = text
	case "tool":
		tl.body["output"], tl.body["isError"] = text, isError
		t.reicon(tl, structured)
		if server, _ := tl.body["server"].(string); !isError {
			var r struct {
				Structured json.RawMessage `json:"structuredContent"`
			}
			_ = json.Unmarshal(structured, &r)
			if app, ok := mcpapp.FromClaudeText(content, server); ok {
				mcpapp.Attach(tl.body, app, r.Structured)
			} else if server != "" && status == session.ItemCompleted {
				t.nameView(tl, status, r.Structured)
			}
		}
	}
	return tl.event(status), true
}

// permission turns the CLI asking to use a tool into a request for the user.
func (t *Translator) permission(id, toolName string, input json.RawMessage, title, blockedPath string, suggestions json.RawMessage) session.AdapterEvent {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	pending := &request{input: input, suggestions: suggestions}
	t.requests[id] = pending
	open := &session.RequestOpen{Key: id, Answer: session.AnswerLive}
	detail := map[string]any{"tool": toolName, "input": in}
	allow := []session.Option{{Decision: "accept", Label: "Allow"}}
	if hasSuggestions(suggestions) {
		allow = append(allow, session.Option{Decision: "accept_session", Label: "Allow for this session"})
	}
	deny := []session.Option{{Decision: "decline", Label: "Deny"}, {Decision: "cancel", Label: "Deny and stop"}}
	switch toolName {
	case "Bash":
		open.Kind, open.Title = "command", "Run a command"
		detail["command"] = str(in["command"])
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		open.Kind, open.Title = "file_change", "Change a file"
		detail["paths"] = []string{cmp.Or(str(in["file_path"]), str(in["notebook_path"]))}
	case "AskUserQuestion":
		open.Kind, open.Title = "question", "Claude has a question"
		var qs struct {
			Questions []struct {
				Question    string `json:"question"`
				Header      string `json:"header"`
				MultiSelect bool   `json:"multiSelect"`
				Options     []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
		}
		_ = json.Unmarshal(input, &qs)
		for i, q := range qs.Questions {
			sq := session.Question{ID: fmt.Sprintf("q%d", i), Text: q.Question, Header: q.Header, Multi: q.MultiSelect, FreeText: true}
			for _, o := range q.Options {
				sq.Options = append(sq.Options, session.QuestionOption{Label: o.Label, Description: o.Description})
			}
			open.Questions = append(open.Questions, sq)
		}
		pending.questions = open.Questions
		allow, deny = []session.Option{{Decision: "accept", Label: "Answer"}}, []session.Option{{Decision: "decline", Label: "Skip"}}
	case "ExitPlanMode":
		open.Kind, open.Title = "plan", "Approve the plan"
		detail["plan"] = str(in["plan"])
		allow, deny = []session.Option{{Decision: "accept", Label: "Approve"}}, []session.Option{{Decision: "decline", Label: "Keep planning"}}
	default:
		open.Kind, open.Title = "tool", "Use "+toolName
	}
	if title != "" {
		open.Title = title
	}
	if blockedPath != "" {
		detail["blockedPath"] = blockedPath
	}
	open.Options = append(allow, deny...)
	open.Detail, _ = json.Marshal(detail)
	return session.AdapterEvent{Kind: session.EventRequestOpened, Request: open}
}

func hasSuggestions(raw json.RawMessage) bool {
	var list []json.RawMessage
	return json.Unmarshal(raw, &list) == nil && len(list) > 0
}

// ---- what we write to the CLI ----

func controlReply(requestID string, response any, errText string) map[string]any {
	if errText != "" {
		return map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": requestID, "error": errText}}
	}
	return map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": requestID, "response": response}}
}

// Answer builds the reply to a control request, or false when the request is not open.
// Nothing is ever allowed except by this.
func (t *Translator) Answer(requestID string, a session.Answer) (map[string]any, bool) {
	pending := t.requests[requestID]
	if pending == nil {
		return nil, false
	}
	delete(t.requests, requestID)
	if pending.elicitation {
		action := a.Decision
		if action != "accept" && action != "cancel" {
			action = "decline"
		}
		return controlReply(requestID, map[string]any{"action": action}, ""), true
	}
	var input map[string]any
	_ = json.Unmarshal(pending.input, &input)
	if input == nil {
		input = map[string]any{}
	}
	switch a.Decision {
	case "accept", "accept_session", "":
		if a.Decision == "" && len(a.Answers) == 0 {
			break // no decision and no answers is not an approval
		}
		if len(pending.questions) > 0 {
			// The CLI wants each answer keyed by the question's own text.
			answers := map[string]string{}
			for _, q := range pending.questions {
				if v := a.Answers[q.ID]; len(v) > 0 {
					answers[q.Text] = strings.Join(v, ", ")
				}
			}
			input["answers"] = answers
		}
		response := map[string]any{"behavior": "allow", "updatedInput": input}
		if a.Decision == "accept_session" && hasSuggestions(pending.suggestions) {
			response["updatedPermissions"] = pending.suggestions
		}
		return controlReply(requestID, response, ""), true
	}
	message := "The user did not allow this tool call."
	if a.Feedback != "" {
		message = "The user declined this tool call and said: " + a.Feedback
	}
	response := map[string]any{"behavior": "deny", "message": message}
	if a.Decision == "cancel" {
		response["interrupt"] = true
	}
	return controlReply(requestID, response, ""), true
}

// UserLine is a prompt as the CLI takes it. images are already base64 blocks.
func UserLine(sessionID, uuid, text string, images []map[string]any, priority string) map[string]any {
	var content any = text
	if len(images) > 0 {
		blocks := []map[string]any{}
		if text != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": text})
		}
		content = append(blocks, images...)
	}
	l := map[string]any{"type": "user", "uuid": uuid, "session_id": sessionID, "parent_tool_use_id": nil,
		"message": map[string]any{"role": "user", "content": content}}
	if priority != "" {
		l["priority"] = priority
	}
	return l
}

// ControlRequest is a control request as the CLI takes it.
func ControlRequest(requestID string, request map[string]any) map[string]any {
	return map[string]any{"type": "control_request", "request_id": requestID, "request": request}
}

// CLIMode is the CLI's name for a permission mode.
func CLIMode(mode string, plan bool) string {
	if plan {
		return "plan"
	}
	switch mode {
	case session.ModeAcceptEdits:
		return "acceptEdits"
	case session.ModeAuto:
		return "auto"
	case session.ModeFullAccess:
		return "bypassPermissions"
	default:
		return "default"
	}
}

// OpenTools lists the tool calls still waiting for a result, oldest first (for tests).
func (t *Translator) OpenTools() []string {
	ids := make([]string, 0, len(t.tools))
	for id := range t.tools {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// compaction is the row for one compaction; before and after are the context's size around it,
// when the CLI said.
func compaction(key, status string, before, after int64) session.AdapterEvent {
	body := map[string]any{}
	if before > 0 && after > 0 {
		body["before"], body["after"] = before, after
	}
	raw, _ := json.Marshal(body)
	return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: key, Type: "compaction", Status: status, Body: raw}}
}

// reset is the row for a conversation cleared on the agent's side; trigger is what cleared it
// ("clear" for /clear), when the CLI said.
func reset(key, trigger string) session.AdapterEvent {
	body := map[string]any{}
	if trigger != "" {
		body["trigger"] = trigger
	}
	raw, _ := json.Marshal(body)
	return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: key, Type: "conversation_reset", Status: session.ItemCompleted, Body: raw}}
}

// modelSwitch is the row for a turn the CLI retried on another model after the first refused it;
// scope is "session" when the session now runs on to, "local" when only a background task did.
func modelSwitch(key, from, to, scope, category string) session.AdapterEvent {
	body := map[string]any{"to": to, "toName": modelName(to), "scope": scope}
	if from != "" {
		body["from"], body["fromName"] = from, modelName(from)
	}
	if category != "" {
		body["category"] = category
	}
	raw, _ := json.Marshal(body)
	return session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: key, Type: "model_switch", Status: session.ItemCompleted, Body: raw}}
}

// modelName is a Claude model id as people say it: claude-opus-4-8 is "Opus 4.8". A dated
// snapshot drops its date and a context suffix ("[1m]") its brackets; an id of another shape is
// returned as it is.
func modelName(id string) string {
	base, _, _ := strings.Cut(id, "[")
	parts := strings.Split(strings.TrimPrefix(base, "claude-"), "-")
	if !strings.HasPrefix(base, "claude-") || len(parts) < 2 || parts[0] == "" {
		return id
	}
	var version []string
	for _, p := range parts[1:] {
		if len(p) == 8 && strings.Trim(p, "0123456789") == "" {
			continue // a snapshot date
		}
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return id
		}
		version = append(version, p)
	}
	name := strings.ToUpper(parts[0][:1]) + parts[0][1:]
	if len(version) > 0 {
		name += " " + strings.Join(version, ".")
	}
	return name
}

// nameView puts the view a tool names (its tools/list entry's _meta.ui.resourceUri) on its
// finished step, as an address for the client to read. A tool the servers' last reading does
// not list waits for the next one (SetViews).
func (t *Translator) nameView(tl *tool, status string, structured json.RawMessage) {
	name, _ := tl.body["name"].(string)
	server, tool, ok := mcpapp.SplitName(name)
	if !ok {
		return
	}
	if _, listed, ok := t.views.Find(server, tool); ok {
		if listed.URI != "" {
			mcpapp.Attach(tl.body, mcpapp.App{URI: listed.URI}, structured)
		}
		return
	}
	t.viewsWanted = true
	if len(t.unplaced) < 64 {
		t.unplaced = append(t.unplaced, unplacedTool{tl, status, structured})
	}
}

// ViewsWanted says, once, that a tool call named a server or tool the last reading of the
// servers does not list.
func (t *Translator) ViewsWanted() bool {
	wanted := t.viewsWanted
	t.viewsWanted = false
	return wanted
}

// Views is the last reading of the tool servers.
func (t *Translator) Views() mcpapp.Catalog { return t.views }

// SetViews takes a new reading of the tool servers, and returns the steps that were waiting for
// it and turned out to have a view.
func (t *Translator) SetViews(c mcpapp.Catalog) []session.AdapterEvent {
	t.views = c
	waiting := t.unplaced
	t.unplaced = nil
	var out []session.AdapterEvent
	for _, u := range waiting {
		name, _ := u.tl.body["name"].(string)
		server, tool, _ := mcpapp.SplitName(name)
		if _, listed, ok := c.Find(server, tool); ok && listed.URI != "" {
			mcpapp.Attach(u.tl.body, mcpapp.App{URI: listed.URI}, u.structured)
			if _, attached := u.tl.body["app"]; attached {
				out = append(out, u.tl.event(u.status))
			}
		}
	}
	return out
}

// reicon puts the server's icon on a tool step whose output has just come in: learnt from the
// result if it offers one, and checked again against the body limit now the output is there.
func (t *Translator) reicon(tl *tool, structured json.RawMessage) {
	server, _ := tl.body["server"].(string)
	icon := mcpicon.Detach(tl.body)
	var r struct {
		Meta json.RawMessage `json:"_meta"`
	}
	_ = json.Unmarshal(structured, &r)
	if r.Meta != nil {
		if learnt := t.Icons.Learn(server, r.Meta); learnt.Light != "" {
			icon = learnt
		}
	} else if icon.Light == "" {
		icon = t.Icons.Known(server)
	}
	mcpicon.Attach(tl.body, icon)
}

// The file a command sent to the background writes to, as its tool call reports it.
var outputFileRE = regexp.MustCompile(`Output is being written to: (\S+?\.output)\b`)

func (t *Translator) info(id string) *session.BackgroundTask {
	if t.taskInfo == nil {
		t.taskInfo, t.taskOf = map[string]*session.BackgroundTask{}, map[string]string{}
	}
	in := t.taskInfo[id]
	if in == nil {
		in = &session.BackgroundTask{}
		t.taskInfo[id] = in
	}
	return in
}

func (t *Translator) listed(id string) bool {
	for _, task := range t.tasks {
		if task.ID == id {
			return true
		}
	}
	return false
}

// Tasks is what is running in the background now, with what is known of each.
func (t *Translator) Tasks() []session.BackgroundTask {
	out := make([]session.BackgroundTask, 0, len(t.tasks))
	for _, task := range t.tasks {
		if in := t.taskInfo[task.ID]; in != nil {
			task.Key, task.StartedAt, task.AgentType, task.Tools, task.LastTool = in.Key, in.StartedAt, in.AgentType, in.Tools, in.LastTool
			task.Output, task.OutputFile, task.Command = in.Output, in.OutputFile, in.Command
		}
		out = append(out, task)
	}
	return out
}

func (t *Translator) TasksEvent() session.AdapterEvent {
	return session.AdapterEvent{Kind: session.EventTasks, Tasks: t.Tasks()}
}

// OutputFiles are the files the running background commands write to, by task id.
func (t *Translator) OutputFiles() map[string]string {
	files := map[string]string{}
	for _, task := range t.tasks {
		if in := t.taskInfo[task.ID]; in != nil && in.OutputFile != "" {
			files[task.ID] = in.OutputFile
		}
	}
	return files
}

// EndedFile is the output file of a command that has ended ("" when the CLI named none), once,
// and whether id is such a command: the runtime reads the last of its output before passing
// the end on.
func (t *Translator) EndedFile(id string) (string, bool) {
	file, ok := t.endedFiles[id]
	delete(t.endedFiles, id)
	return file, ok
}

// taskStatus is a task's status in the CLI's words as an ended task's, or "" while it is not
// over (or the word is not known).
func taskStatus(status string) string {
	switch status {
	case "completed":
		return session.TaskCompleted
	case "failed":
		return session.TaskFailed
	case "stopped", "killed", "cancelled":
		return session.TaskStopped
	}
	return ""
}

// SetOutput records a command's latest line of output, saying whether it changed.
func (t *Translator) SetOutput(id, line string) bool {
	in := t.taskInfo[id]
	if in == nil || in.Output == line {
		return false
	}
	in.Output = line
	return true
}
