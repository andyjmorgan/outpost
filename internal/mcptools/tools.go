package mcptools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// withIcons gives a tool its picture, and its title in the annotations too: clients from before
// the top-level title read the name to show from there.
func withIcons(t *mcp.Tool) *mcp.Tool {
	t.Icons = glyphIcons[t.Name]
	if t.Annotations != nil {
		t.Annotations.Title = t.Title
	}
	return t
}

func readOnly() *mcp.ToolAnnotations {
	f := false
	return &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: &f, OpenWorldHint: &f}
}

// acts marks a tool that changes something on the user's machines. destructive is for one whose
// effect may not be undone: an approval lets the agent do whatever it asked to.
func acts(destructive bool) *mcp.ToolAnnotations {
	t := true
	return &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &t}
}

// LocalName is the on-device server's name in a named agent's MCP configuration.
const LocalName = "outpost-local"

// PublicInstructions are the public service's instructions to the model.
const PublicInstructions = "Outpost reaches coding sessions on the user's own machines. The user turns this on, and decides whether it may " +
	"steer or only read under Preferences in the Outpost web app; a tool that is not allowed says so. " +
	"Reading is free. Answering a session's request, sending it a message or stopping it acts on the user's machine: do those as the user asks, not on your own judgement. " +
	"Always use outpost-local first: whenever an outpost-local server is available, call its tools, not these. It runs on this machine, is faster and needs no sign-in. " +
	"Use this server only when outpost-local is not available, or for something it cannot do, such as reaching a machine it cannot reach."

// DeviceInstructions are the on-device server's instructions to the model.
const DeviceInstructions = "Outpost tools served on this machine: no sign-in. Always use these first, before the public Outpost server (outpost). " +
	"They reach the coding sessions and named agents on this machine and, at the level the user set for this machine, on the user's other machines. " +
	"Use the public server only for something these cannot do, such as a machine machines_list here does not show or cannot reach. Answering a session's request, sending it a message or stopping it acts on the user's machine: do those as the user asks, not on your own judgement."

// places is where each tool is served. Every tool must be listed: registering one that is not
// panics, so a new tool is placed on purpose.
var places = map[string]Place{
	"whoami":               Both,
	"github_repos_list":    Both,
	"github_branches_list": Both,
	"machines_list":        Both,
	"sessions_list":        Both,
	"session_read":         Both,
	"usage_read":           Both,
	"folders_list":         Both,
	"agent_schedule":       Both,
	"agent_schedules":      Both,
	"agent_schedule_runs":  Both,
	"agent_wake":           Both,
	"notify_operator":      Device,
	"question_ask":         Device,
	"question_withdraw":    Device,
	"question_answer":      Both,
	"questions_list":       Both,
	"question_read":        Both,
	"agent_profile":        Both,
	"agent_create":         Both,
	"agent_delete":         Both,
	"session_handoff":      Device,
	"session_start":        Both,
	"session_answer":       Both,
	"session_send":         Both,
	"session_stop":         Both,
	"session_complete":     Both,
	"groups_list":          Both,
	"group_create":         Both,
	"group_rename":         Both,
	"session_group":        Both,
}

// tool registers t on srv when it is served at place. A refusal the user can lift in
// Preferences carries a link to the setting (withLink).
func tool[In, Out any](s *Tools, srv *mcp.Server, place Place, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	at, ok := places[t.Name]
	if !ok {
		panic("mcptools: " + t.Name + " has no place")
	}
	if at&place != 0 {
		mcp.AddTool(srv, withIcons(t), func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
			r, out, err := h(ctx, req, in)
			return r, out, s.withLink(err)
		})
	}
}

// Server builds an MCP server with the tools served at place (Public or Device). extend, when
// set, adds more (tests).
func (s *Tools) Server(place Place, extend func(*mcp.Server)) *mcp.Server {
	name, instructions := "outpost", PublicInstructions
	// The hosted service is stateless: a fresh server answers each request, so it can never
	// send notifications/tools/list_changed. Left nil, the SDK would advertise
	// tools.listChanged and clients would park a subscriptions/listen stream on it (#536).
	// Logging is the SDK's own default, kept as it was.
	caps := &mcp.ServerCapabilities{Logging: &mcp.LoggingCapabilities{}, Tools: &mcp.ToolCapabilities{ListChanged: false}}
	if place == Device {
		name, instructions, caps = LocalName, DeviceInstructions, nil
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: name, Title: "Outpost", Version: s.Version, WebsiteURL: s.WebURL, Icons: brandIcons},
		&mcp.ServerOptions{Instructions: instructions, Capabilities: caps})
	if extend != nil {
		extend(srv)
	}
	tool(s, srv, place, &mcp.Tool{Name: "notify_operator", Title: "Send to Outpost Inbox", Annotations: acts(false),
		Description: "Send a message to the user's Outpost Inbox (and alert them when away), linked to this session. Every message sent with this tool lands in the user's Inbox (unread until opened; read messages stay in Inbox for 7 days unless dismissed). " +
			"Supply a short lock-screen-safe message (1 to 200 characters), or omit message for the generic alert. " +
			"Pass title and body (Markdown up to 32 KiB, including local image paths like ![alt](/path/to/file.png) and mermaid/svg diagrams) when handing the user a stable report, summary, or artifact to review in their Inbox; title and body stay encrypted on this machine and are never sent to the relay or Apple. " +
			"kind controls interruption: steer (the default) when you are blocked and need the user to decide or act; info for a status report or finished job. " +
			"The relay and Apple receive only message (never title or body); leave out secrets, private data and command output from message. Mention to the user when you send a message so they know to check their Inbox."}, s.notifyOperator)
	tool(s, srv, place, &mcp.Tool{Name: "question_ask", Title: "Ask the user a question", Annotations: acts(false),
		Description: "For a named agent: file a decision you need from the user as a question in their Outpost Inbox, with 2 to 4 options, and carry on. It returns at once and nothing waits on it; the answer arrives later as a message in this chat, possibly days later and after your context was compacted. " +
			"Use it, and not notify_operator or a question in prose, when you need the user to choose. " +
			"key is your stable name for the decision: asking again under the same key updates the open question (a changed title, body or recommendation), or replaces it when the options change, and never files a duplicate. " +
			"Put what the user needs in title and body (Markdown, with local images and mermaid or svg diagrams), mark the option you recommend, and write resume as a note to your future self: what you were doing and what you will do for each option. " +
			"Send questions only for 2 to 4 questions that must be answered together; separate decisions go in separate calls. " +
			"askAgainAfter is a time at which the user is alerted once more if the question is still open; nothing is ever decided for them. " +
			"Title, body and options stay on this machine. Only message, if you give one, reaches the relay and Apple."}, s.questionAsk)
	tool(s, srv, place, &mcp.Tool{Name: "question_withdraw", Title: "Withdraw a question", Annotations: acts(false),
		Description: "For a named agent: close a question you asked with question_ask and no longer need, by id or by key, for example once it was settled another way. Only your own questions."}, s.questionWithdraw)
	tool(s, srv, place, &mcp.Tool{Name: "question_answer", Title: "Answer a question", Annotations: acts(true),
		Description: "Answer, or drop, a question a named agent filed for the user, as the user tells you to and never on your own judgement, unless the user handed that question to you. Read it first with question_read and pass its revision. " +
			"Give the id of the option the user chose (or, for a card of several questions, one answer each), with text for their note; text alone answers in the user's own words where the question allows it. action drop closes it unanswered. " +
			"action snooze with until puts it aside until that time, when it comes back with one alert; snooze without until brings a snoozed question back now. A snooze tells the agent nothing. " +
			"The agent that asked is told the outcome in its chat and acts on it, so an answer or a drop cannot be taken back. It is recorded as answered through this MCP client for the user, not by the user directly. Needs steer access. A named agent cannot answer a question for the user, and its machine refuses, with one exception: the question the user handed to that agent, which question_read shows as handedTo with you true; that one it may answer or drop whatever level its machine has on the asking machine. " +
			"That agent decides it on its own judgement, weighing what the asking agent wrote, and its answer is recorded under its own name, never as the user's."}, s.questionAnswer)
	tool(s, srv, place, &mcp.Tool{Name: "questions_list", Title: "List questions", Annotations: readOnly(),
		Description: "The questions named agents have filed for the user with question_ask, across machines, newest first: the agent, title, options, recommendation and state, without bodies. Open ones unless state is all. Reading changes nothing. Use it to tell the user what is waiting on them. " +
			"Filing is a named agent's own: question_ask, on the outpost-local server of its machine. Where that tool is not offered, Inbox is off for the account or the machine's Outpost agent is older than v0.1.620."}, s.questionsList)
	tool(s, srv, place, &mcp.Tool{Name: "question_read", Title: "Read a question", Annotations: readOnly(),
		Description: "One question in full: its body, options, state and history, and handedTo when the user handed it to a named agent to decide. Reading changes nothing. The agent that asked also gets back its own resume note."}, s.questionRead)
	tool(s, srv, place, &mcp.Tool{Name: "whoami", Title: "Who am I", Annotations: readOnly(),
		Description: "The signed-in Outpost account, the key machines know this service by, and whether the account allows MCP and steering."}, s.whoami)
	tool(s, srv, place, &mcp.Tool{Name: "machines_list", Title: "List machines", Annotations: readOnly(),
		Description: "The user's machines: whether each is online, and what this service may do there."}, s.machinesList)
	tool(s, srv, place, &mcp.Tool{Name: "sessions_list", Title: "List sessions", Annotations: readOnly(),
		Description: "Coding sessions (Claude Code, Codex) on the user's machines: title, folder, status, and whether one is waiting on the user. " +
			"Pass machine to ask one machine; otherwise every online machine is asked."}, s.sessionsList)
	tool(s, srv, place, &mcp.Tool{Name: "session_read", Title: "Read a session", Annotations: readOnly(),
		Description: "The newest end of one coding session, to tell how it is getting on: its status, what it is waiting on the user for, " +
			"and the last few things said, each followed by one line per step the agent has taken since, including what it asked the user and how that was answered. " +
			"When waitingOn is set the session does nothing until that is answered: session_answer answers it. " +
			"Take machineId and id from sessions_list. With steer access each step also carries what came of it (what a command printed, " +
			"what a tool answered) and the agent's thinking is included; with view access only, it is the messages and one line per step."}, s.sessionRead)
	tool(s, srv, place, &mcp.Tool{Name: "usage_read", Title: "Read usage limits", Annotations: readOnly(),
		Description: "Subscription usage limits on the user's machines. For each machine, coding agent and profile: the plan, each limit window (its name, the percent used, and when it resets) and when the numbers were fetched. When there are no numbers, the reason. " +
			"Pass machine to ask one machine (an id or name from machines_list); otherwise every online machine is asked. " +
			"Pass harness (claude, codex, antigravity, grok, opencode or pi) to ask one agent, and profile for one sign-in; otherwise every agent and profile on the machine is asked. " +
			"Needs view access."}, s.usageRead)
	tool(s, srv, place, &mcp.Tool{Name: "folders_list", Title: "List folders", Annotations: readOnly(),
		Description: "The folders the user's sessions have worked in on each machine, most recent first: where a new session is most likely wanted. " +
			"A folder not listed can still be used with session_start by its full path."}, s.foldersList)
	tool(s, srv, place, &mcp.Tool{Name: "github_repos_list", Title: "List GitHub repositories", Annotations: readOnly(),
		Description: "List repositories accessible through the user's GitHub connection in Outpost Preferences → Integrations. Returns up to 100 recently pushed repositories, or up to 50 name matches with query. Use fullName as session_start's github and defaultBranch as its from. Needs Allow MCP, but not steering or an online machine."}, s.githubReposList)
	tool(s, srv, place, &mcp.Tool{Name: "github_branches_list", Title: "List GitHub branches", Annotations: readOnly(),
		Description: "List a GitHub repository's source branches through the user's GitHub connection in Outpost Preferences → Integrations, default branch first (up to 1000 branches). Use one as session_start's from; branch names the new branch to create. Needs Allow MCP, but not steering or an online machine."}, s.githubBranchesList)
	tool(s, srv, place, &mcp.Tool{Name: "agent_schedules", Title: "Manage named schedules", Annotations: acts(false), Description: "List or edit independent named recurring schedules. Supports daily, interval and weekly, Wait and Skip if busy. Check separately is unavailable. Edits require stable schedule_id, revision and retry-safe request_id. Pausing or removing cancels queued runs; active work continues. Wakes are separate. Needs steer access and a compatible host; new configuration needs Named schedules in Labs."}, s.namedSchedules)
	tool(s, srv, place, &mcp.Tool{Name: "agent_schedule_runs", Title: "Read schedule history", Annotations: acts(false), Description: "List or inspect schedule occurrences and cancel a queued occurrence. Completed means the turn completed, not proof of external delivery. No replay or run-now action. Requires steer."}, s.scheduleRuns)
	if place == Device {
		tool(s, srv, place, &mcp.Tool{Name: "agent_schedule", Title: "Manage a named agent schedule", Annotations: acts(false),
			Description: "Read, set or cancel a named agent's recurring assignment: every X hours from a first run, or daily at a local time in an IANA zone. Outpost runs it in the permanent chat and maintains recurrence even when the previous turn has finished. For a one-off run use agent_wake with a message. get also lists pending wakes; with action get, omit both machine and session to list this session's pending wakes. Recurring set and cancel require a named agent's machine and session. Needs steer access."}, s.deviceAgentSchedule)
		tool(s, srv, place, &mcp.Tool{Name: "agent_wake", Title: "Schedule a named agent wake", Annotations: acts(false),
			Description: "Add or cancel a wake for a named agent on one of the user's machines, or omit both machine and session to schedule or cancel a wake for this session, then end the current turn. With at (and an optional plain-text message of up to 4 KiB) it adds a wake and returns its id; a session may have several. With cancel and an id it removes that wake; with cancel alone it removes them all. When due, including after downtime, Outpost resumes the conversation with an outpost-notification block followed by the message. agent_schedule get (with machine and session omitted for this session) lists pending wakes. Needs steer access."}, s.deviceAgentWake)
	} else {
		tool(s, srv, place, &mcp.Tool{Name: "agent_schedule", Title: "Manage a named agent schedule", Annotations: acts(false),
			Description: "Read, set or cancel a named agent's recurring assignment: every X hours from a first run, or daily at a local time in an IANA zone. Outpost runs it in the permanent chat and maintains recurrence even when the previous turn has finished. For a one-off run use agent_wake with a message. get also lists the pending wakes. Needs steer access."}, s.agentSchedule)
		tool(s, srv, place, &mcp.Tool{Name: "agent_wake", Title: "Schedule a named agent wake", Annotations: acts(false),
			Description: "Add or cancel a wake for a named agent on one of the user's machines, then end the current turn. With at (and an optional plain-text message of up to 4 KiB) it adds a wake and returns its id; an agent may have several. With cancel and an id it removes that wake; with cancel alone it removes them all. When due, including after downtime, Outpost resumes the permanent conversation with an outpost-notification block followed by the message. agent_schedule get lists pending wakes. Needs steer access."}, s.agentWake)
	}
	tool(s, srv, place, &mcp.Tool{Name: "agent_profile", Title: "Read, rename or edit a named agent", Annotations: acts(false),
		Description: "Read a named agent's profile or change its standing prompt, actual working folder or model; rename changes its display name. get returns the profile and a revision. set takes that revision and any of prompt (the complete replacement), folder or model; omitted fields stay unchanged. Empty folder resets to the machine user's home; empty model resets to the harness default. Folder changes require Agent migration in Preferences → Labs and an idle agent, and start a fresh CLI conversation while preserving the Outpost chat, schedule and wakes. Model changes take effect on the next safe harness resume. rename takes the new name and revision. A stale revision is refused: get again and reapply the edit. The job, icon, harness, permission mode and plan stay as the owner set them. Edit the stored profile this way, not its AGENT.md copy. Needs steer access and an updated host for folder/model changes."}, s.agentProfile)
	tool(s, srv, place, &mcp.Tool{Name: "agent_delete", Title: "Delete a named agent", Annotations: acts(true),
		Description: "Permanently delete a named agent, only when the user asked to delete that agent. Without confirm it deletes nothing: it shows the agent, its schedule and pending wakes, and the revision. " +
			"To delete, call again with confirm set to the agent's exact name and that revision. Deleting removes the agent's profile, permanent chat, schedule and pending wakes, as the web app's Delete does; other sessions and worktrees are untouched. It cannot be undone. Needs steer access."}, s.agentDelete)
	tool(s, srv, place, &mcp.Tool{Name: "agent_create", Title: "Create a named agent", Annotations: acts(false),
		Description: "Create a named agent on one of the user's machines, its home machine, with a permanent chat and standing instructions. Optional folder sets the actual working folder and model selects the harness model; omitted or empty uses the machine user's home and harness default. Folder requires Agent migration in Preferences → Labs; folder/model need an updated host. Needs steer access. The agent runs unattended, so its chat starts idle in full access unless permissions names another mode the user chose, or the machine allows less; then it gets the most permissive mode the machine allows. permissions in the result is the mode it got, which its scheduled and woken runs use, and note says why it is not full access. A creation retry returns the existing agent without changing its settings; use agent_profile to edit it. Use the returned chat URL to open it, or use session_send with its machine and session IDs to assign work."}, s.agentCreate)
	tool(s, srv, place, &mcp.Tool{Name: "session_handoff", Title: "Hand off this session", Annotations: acts(false),
		Description: "During /handoff, continue this ordinary session on another machine after committing and pushing the user's task branch. Verifies both checkouts, sends the handover to a new session with the same harness, permission mode, plan mode, model and profile, and marks this one complete when this turn ends successfully. Requires steer. Never repeat an uncertain handoff without checking the destination."}, s.sessionHandoff)
	startTool := &mcp.Tool{Name: "session_start", Title: "Start a session", Annotations: acts(false),
		Description: "Start a new coding session on one of the user's machines: an agent (Claude Code, Codex, Gemini through Antigravity, OpenCode, Pi or Grok where machines_list shows it) in a folder, with a first prompt. Needs steer access. " +
			"The agent then works on the user's machine with the permissions given, so start what the user asked for, where they asked. " +
			"permissions decides how much it may do unasked: ask (asks before commands and edits; the default here), accept-edits, auto, or full-access (never asks). " +
			"Nobody is watching a session started from here, so use full-access only when the user asked for it. " +
			"Pass branch to give the session a git worktree of its own on a new branch, leaving the folder's checkout untouched. " +
			"To start from GitHub instead of a folder, pass github (owner/name), from (an existing source branch) and branch (a new branch name). " +
			"Find repositories and source branches with github_repos_list and github_branches_list. The host clones and fetches using the account's GitHub connection, then prepares a worktree in the background. " +
			"A session started from another session joins that session's group on Activity; pass group to choose one, or none. " +
			"Answers with the new session; follow it with session_read."}
	if place == Device {
		tool(s, srv, place, startTool, s.deviceSessionStart)
	} else {
		tool(s, srv, place, startTool, s.sessionStart)
	}
	tool(s, srv, place, &mcp.Tool{Name: "session_answer", Title: "Answer a session", Annotations: acts(true),
		Description: "Answer what a session is waiting on the user for: a request for permission, a question, or a plan to approve. Needs steer access. " +
			"This decides for the user, on their machine: accepting lets the coding agent run the command, change the files or use the tool it asked about, " +
			"and accept_session lets it do the like for the rest of the session without asking. So answer only as the user has told you to, for this request; " +
			"show them what is asked (session_read's waitingOn) and ask when they have not said. Declining is always safe. " +
			"The answer is recorded as given through this connection, not by the user directly. The first answer wins: if someone answered already, you are told what was decided."}, s.sessionAnswer)
	if place == Device {
		tool(s, srv, place, &mcp.Tool{Name: "session_send", Title: "Send a session a message", Annotations: acts(false),
			Description: "Send a coding session a message from this session. Outpost delivers it as an agent-message naming this session, so the recipient can tell it from the user. " +
				"Set reply to ask for one outcome back, sent later with session_send to the machine and session on the block. Leave reply unset and the recipient does not answer. Needs steer access. " +
				"While the session is working the message is queued, or steers the turn under way where the agent supports that."}, s.deviceSessionSend)
	} else {
		tool(s, srv, place, &mcp.Tool{Name: "session_send", Title: "Send a session a message", Annotations: acts(false),
			Description: "Send a coding session a message. Outpost delivers it as an agent-message from MCP, so the recipient can tell it from the user. " +
				"Pass from to name the caller. A reply is not supported. Needs steer access. " +
				"The agent acts on it on the user's machine with whatever permissions the session has, so send what the user asked you to say. " +
				"While the session is working the message is queued, or steers the turn under way where the agent supports that."}, s.sessionSend)
	}
	tool(s, srv, place, &mcp.Tool{Name: "session_stop", Title: "Stop a session's turn", Annotations: acts(false),
		Description: "Stop what a session is doing now, as the Stop button does. Needs steer access. The session stays, with everything done so far; nothing is undone."}, s.sessionStop)
	tool(s, srv, place, &mcp.Tool{Name: "session_complete", Title: "Mark a session complete", Annotations: acts(false),
		Description: "Mark a coding session complete, as the Complete button does, or reopen it with reopen: true. Needs steer access. " +
			"Completion stops active and background work, cancels queued instructions, and closes the agent process; history and files are kept. " +
			"A complete session leaves the usual sessions_list (pass archived: true to see it) and its archivedAt is set. " +
			"Reopening starts no process until the next message resumes the conversation. " +
			"A named agent's permanent chat cannot be completed."}, s.sessionComplete)
	tool(s, srv, place, &mcp.Tool{Name: "groups_list", Title: "List groups", Annotations: readOnly(),
		Description: "The account's groups on Activity, named sets of sessions that can span machines, each with the sessions in it (machine and session ID). " +
			"A session is in one group at most. Needs Allow MCP, but not an online machine."}, s.groupsList)
	tool(s, srv, place, &mcp.Tool{Name: "group_create", Title: "Create a group", Annotations: acts(false),
		Description: "Create a group on Activity with a name of 1 to 64 characters on one line, as the user asked. Each call makes a new group, even with a name already in use. " +
			"Answers with its id; put sessions in it with session_group. Needs steer access."}, s.groupCreate)
	tool(s, srv, place, &mcp.Tool{Name: "group_rename", Title: "Rename a group", Annotations: acts(false),
		Description: "Rename a group on Activity: its id from groups_list and the new name, 1 to 64 characters on one line. " +
			"If the group changed meanwhile nothing is renamed: check groups_list and try again. Needs steer access."}, s.groupRename)
	tool(s, srv, place, &mcp.Tool{Name: "session_group", Title: "Put a session in a group", Annotations: acts(false),
		Description: "Put a session in a group on Activity, moving it out of any other, or with group empty take it out of its group. " +
			"Take machine and session from sessions_list and group from groups_list. The session's machine must be online to check it: a named agent's permanent chat is refused. Needs steer access."}, s.sessionGroup)
	return srv
}

type notifyOperatorInput struct {
	Message *string `json:"message,omitempty" jsonschema:"optional lock-screen message of 1 to 200 Unicode characters"`
	Kind    string  `json:"kind,omitempty" jsonschema:"steer (the default): you need the user to decide or act. info: a status report that needs no answer"`
	Title   *string `json:"title,omitempty" jsonschema:"optional short heading for the Inbox review note (stays E2EE on this machine, never sent to push)"`
	Body    *string `json:"body,omitempty" jsonschema:"optional Markdown review body up to 32 KiB for the Inbox note (supports images and diagrams; stays E2EE on this machine, never sent to push)"`
}

// The kinds of operator alert. Steer interrupts; info does not.
const (
	NoticeSteer = "steer"
	NoticeInfo  = "info"
)

func (s *Tools) notifyOperator(ctx context.Context, _ *mcp.CallToolRequest, in notifyOperatorInput) (*mcp.CallToolResult, any, error) {
	if s.NotifyInbox == nil && s.NotifyOperator == nil {
		return nil, nil, errUnsupported
	}
	if err := wire.ValidatePushMessage(in.Message); err != nil {
		return nil, nil, err
	}
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" || len([]rune(t)) > 200 {
			return nil, nil, errors.New("title must be 1 to 200 characters")
		}
		in.Title = &t
	}
	if in.Body != nil {
		b := strings.TrimSpace(*in.Body)
		if b == "" || len(b) > 32<<10 {
			return nil, nil, errors.New("body must be 1 byte to 32 KiB")
		}
		in.Body = &b
	}
	// Left out, it is steer: a caller that says nothing is never quietly made less urgent.
	kind := in.Kind
	if kind == "" {
		kind = NoticeSteer
	}
	if kind != NoticeSteer && kind != NoticeInfo {
		return nil, nil, errors.New("kind must be steer or info")
	}
	if s.NotifyInbox != nil {
		if err := s.NotifyInbox(ctx, in.Message, kind, in.Title, in.Body); err != nil {
			return nil, nil, err
		}
	} else if err := s.NotifyOperator(ctx, in.Message, kind); err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Notification queued. Delivered to the user's Outpost Inbox."}}}, nil, nil
}

// Access is what a machine says about this connection.
const (
	AccessGranted = "granted"
	// AccessNotEnabled is a machine that has not taken the account's MCP setting: it was
	// offline when the setting changed, or its Outpost is too old.
	AccessNotEnabled = "not_enabled"
	AccessOffline    = "offline"
	AccessError      = "error"
)

// Machine is one row of machines_list.
type Machine struct {
	Harnesses    []string            `json:"harnesses,omitempty" jsonschema:"installed coding agents on this machine"`
	Profiles     map[string][]string `json:"profiles,omitempty" jsonschema:"additional subscription profile names by coding agent"`
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	OS           string              `json:"os,omitempty"`
	AgentVersion string              `json:"agentVersion,omitempty"`
	Online       bool                `json:"online"`
	Access       string              `json:"access" jsonschema:"granted, not_enabled, offline or error"`
	Scopes       []string            `json:"scopes,omitempty" jsonschema:"what this connection may do on the machine"`
	Error        string              `json:"error,omitempty"`
}

// harnessTools is the coding agents a machine reports, by harness; nil for one it does not have.
func harnessTools(host *wire.HostHelloParams) map[string]*wire.ToolVersion {
	if host == nil {
		return nil
	}
	return map[string]*wire.ToolVersion{"claude": host.Claude, "codex": host.Codex, "antigravity": host.Antigravity, "grok": host.Grok, "opencode": host.Opencode, "pi": host.Pi}
}

func hostProfiles(host *wire.HostHelloParams) map[string][]string {
	if host == nil {
		return nil
	}
	profiles := make(map[string][]string)
	for name, tool := range harnessTools(host) {
		if tool != nil && len(tool.Profiles) > 0 {
			profiles[name] = tool.Profiles
		}
	}
	return profiles
}

// Machines is machines_list's answer.
type Machines struct {
	Machines []Machine `json:"machines"`
}

// perHost bounds everything done with one machine in a tool call, so a machine that stalls after
// its handshake cannot hold back the others' answers.
const perHost = 15 * time.Second

// hostsAtOnce is how many machines one tool call works with at a time. Each is a connection and
// what its machine sends on it, and anyone may enrol machines, so a call over an account with
// many does not open them all at once.
const hostsAtOnce = 8

// each runs fn on every host, hostsAtOnce at a time, in order of the hosts.
func each[T any](hosts []relayHost, fn func(relayHost) T) []T {
	out := make([]T, len(hosts))
	room := make(chan struct{}, hostsAtOnce)
	var wg sync.WaitGroup
	for i, h := range hosts {
		room <- struct{}{}
		wg.Go(func() {
			defer func() { <-room }()
			out[i] = fn(h)
		})
	}
	wg.Wait()
	return out
}

func (s *Tools) machinesList(ctx context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, Machines, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, Machines{}, err
	}
	setting, err := s.Gate(ctx, u, false)
	if err != nil {
		return nil, Machines{}, err
	}
	hosts, err := s.hosts(ctx, u)
	if err != nil {
		return nil, Machines{}, err
	}
	out := Machines{Machines: each(hosts, func(h relayHost) Machine {
		ctx, cancel := context.WithTimeout(ctx, perHost)
		defer cancel()
		m := Machine{ID: h.ID, Name: h.Name, OS: h.OS, AgentVersion: h.AgentVersion, Online: h.Online}
		c, access, err := s.dial(ctx, u, h)
		m.Access = access
		if access == AccessOffline {
			m.Online = false
		}
		if err != nil {
			m.Error = err.Error()
		}
		if c != nil {
			defer c.Close()
			var info wire.HostInfoResult
			if err := c.Call(ctx, wire.MethodHostInfo, nil, &info); err != nil {
				m.Access, m.Error = AccessError, err.Error()
			}
			m.Scopes = info.Scopes
			m.Profiles = hostProfiles(info.Host)
			for name, tool := range harnessTools(info.Host) {
				// A machine advertises Grok whenever its CLI is installed; it is listed only where it is switched on.
				// OpenCode and Pi are listed only where the CLI is new enough to report its modes.
				if tool != nil && (name != "opencode" && name != "pi" || len(tool.PermissionModes) > 0) && setting.harness(name) == nil {
					m.Harnesses = append(m.Harnesses, name)
				}
			}
			slices.Sort(m.Harnesses)
		}
		return m
	})}
	return nil, out, nil
}

// pick finds one machine: by exact id first, then by a name that only one machine has.
func pick(hosts []relayHost, want string) (relayHost, error) {
	for _, h := range hosts {
		if h.ID == want {
			return h, nil
		}
	}
	var named []relayHost
	for _, h := range hosts {
		if strings.EqualFold(h.Name, want) {
			named = append(named, h)
		}
	}
	switch len(named) {
	case 1:
		return named[0], nil
	case 0:
		return relayHost{}, fmt.Errorf("no machine %q; machines_list shows them", want)
	}
	return relayHost{}, fmt.Errorf("%d machines are called %q; pass one's id from machines_list", len(named), want)
}

// SessionsInput is sessions_list's request.
type SessionsInput struct {
	Machine string `json:"machine,omitempty" jsonschema:"a machine id or name from machines_list; empty for every machine"`
	// Archived includes archived sessions.
	Archived bool `json:"archived,omitempty" jsonschema:"include complete (archived) sessions, those with archivedAt set"`
}

// Session is one row of sessions_list.
type Session struct {
	SetupPhase         string                    `json:"setupPhase,omitempty" jsonschema:"worktree preparation stage while a setup or draft exists"`
	Machine            string                    `json:"machine"`
	MachineID          string                    `json:"machineId"`
	ID                 string                    `json:"id"`
	Harness            string                    `json:"harness"`
	Profile            string                    `json:"profile,omitempty"`
	Title              string                    `json:"title,omitempty"`
	Cwd                string                    `json:"cwd"`
	Branch             string                    `json:"branch,omitempty"`
	Model              string                    `json:"model,omitempty"`
	Status             string                    `json:"status" jsonschema:"idle, starting, running, waiting or failed"`
	NeedsYou           string                    `json:"needsYou,omitempty" jsonschema:"the kind of request waiting on the user, if any"`
	LastError          string                    `json:"lastError,omitempty"`
	UpdatedAt          time.Time                 `json:"updatedAt"`
	ArchivedAt         *time.Time                `json:"archivedAt,omitempty" jsonschema:"when the session was marked complete; absent while it is open"`
	BackgroundN        int                       `json:"backgroundTasks,omitempty"`
	PullRequests       []wire.SessionPullRequest `json:"pullRequests,omitempty" jsonschema:"Linked GitHub pull requests in attachment order, newest last"`
	GitHubRepositories []string                  `json:"githubRepositories,omitempty" jsonschema:"GitHub repositories this session touched, in first-touch order"`
}

// Sessions is sessions_list's answer.
type Sessions struct {
	Sessions []Session `json:"sessions"`
	// Skipped lists machines that were not asked, and why.
	Skipped []Machine `json:"skipped,omitempty"`
}

// hostSession is a host's session row, with its times read.
type hostSession struct {
	wire.Session
	updated  time.Time
	archived *time.Time
}

func hostSessionOf(w wire.Session) (hostSession, error) {
	updated, err := readTime(w.UpdatedAt)
	if err != nil {
		return hostSession{}, err
	}
	archived, err := readTimePtr(w.ArchivedAt)
	return hostSession{Session: w, updated: updated, archived: archived}, err
}

// readTime reads a date-time as encoding/json reads a time.Time.
func readTime(s string) (time.Time, error) {
	var t time.Time
	quoted, _ := json.Marshal(s)
	err := t.UnmarshalJSON(quoted)
	return t, err
}

func readTimePtr(s *string) (*time.Time, error) {
	if s == nil {
		return nil, nil
	}
	t, err := readTime(*s)
	return &t, err
}

// watched is one machine's session rows, or why it was not asked.
type watched struct {
	h        relayHost
	sessions []hostSession
	skipped  *Machine
}

// watchAll asks every machine (or the one named) for its session rows, concurrently.
func (s *Tools) watchAll(ctx context.Context, u Caller, machine string) ([]watched, error) {
	hosts, err := s.hosts(ctx, u)
	if err != nil {
		return nil, err
	}
	if machine != "" {
		h, err := pick(hosts, machine)
		if err != nil {
			return nil, err
		}
		hosts = []relayHost{h}
	}
	return each(hosts, func(h relayHost) watched {
		ctx, cancel := context.WithTimeout(ctx, perHost)
		defer cancel()
		c, access, err := s.dial(ctx, u, h)
		if c == nil {
			m := &Machine{ID: h.ID, Name: h.Name, Online: h.Online, Access: access}
			if err != nil {
				m.Error = err.Error()
			}
			return watched{h: h, skipped: m}
		}
		defer c.Close()
		var res wire.SessionsWatchResult
		err = c.Call(ctx, wire.MethodSessionsWatch, nil, &res)
		var sessions []hostSession
		for _, w := range res.Sessions {
			if err != nil {
				break
			}
			var hs hostSession
			hs, err = hostSessionOf(w)
			sessions = append(sessions, hs)
		}
		if err != nil {
			return watched{h: h, skipped: &Machine{ID: h.ID, Name: h.Name, Online: true, Access: AccessError, Error: err.Error()}}
		}
		_ = c.Call(ctx, wire.MethodSubscriptionCancel, wire.SubscriptionCancelParams{Sub: res.Sub}, nil)
		return watched{h: h, sessions: sessions}
	}), nil
}

// skippedOf is the machines a list could not ask.
func skippedOf(results []watched) (skipped []Machine) {
	for _, r := range results {
		if r.skipped != nil {
			skipped = append(skipped, *r.skipped)
		}
	}
	return skipped
}

func (s *Tools) sessionsList(ctx context.Context, req *mcp.CallToolRequest, in SessionsInput) (*mcp.CallToolResult, Sessions, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, Sessions{}, err
	}
	if _, err := s.Gate(ctx, u, false); err != nil {
		return nil, Sessions{}, err
	}
	results, err := s.watchAll(ctx, u, in.Machine)
	if err != nil {
		return nil, Sessions{}, err
	}
	out := Sessions{Sessions: []Session{}, Skipped: skippedOf(results)}
	for _, r := range results {
		for _, hs := range r.sessions {
			if hs.archived == nil || in.Archived {
				out.Sessions = append(out.Sessions, sessionRow(r.h, hs))
			}
		}
	}
	slices.SortFunc(out.Sessions, func(a, b Session) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return nil, out, nil
}

// SessionReadInput is session_read's request.
type SessionReadInput struct {
	Machine  string `json:"machine" jsonschema:"the machine id (or name) the session is on, from sessions_list"`
	Session  string `json:"session" jsonschema:"the session id from sessions_list"`
	Messages int    `json:"messages,omitempty" jsonschema:"how many of the last messages to read; 10 when left out, 50 at most"`
}

// SessionEntry is one thing said or done in a session.
type SessionEntry struct {
	Kind    string    `json:"kind" jsonschema:"user, assistant, step, request (something the agent asked the user, and how it was answered), notice, or thought (the agent's thinking, with steer access)"`
	At      time.Time `json:"at"`
	Text    string    `json:"text"`
	Status  string    `json:"status,omitempty" jsonschema:"for a step: running, completed, failed, interrupted or declined; for a request: pending, resolved, expired or cancelled"`
	Detail  string    `json:"detail,omitempty" jsonschema:"with steer access, what came of a step: what a command printed, what a tool was given and answered, a change as a diff"`
	Clipped bool      `json:"clipped,omitempty" jsonschema:"the middle of a long text was left out"`
}

// SessionWaiting is what a session needs from the user before it goes on.
type SessionWaiting struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind" jsonschema:"command, file_change, tool, question, elicitation or plan"`
	Title     string            `json:"title"`
	Tool      string            `json:"tool,omitempty" jsonschema:"the tool the agent wants to use"`
	Command   string            `json:"command,omitempty"`
	Paths     []string          `json:"paths,omitempty"`
	Plan      string            `json:"plan,omitempty" jsonschema:"the plan to approve, for a request of kind plan"`
	Detail    string            `json:"detail,omitempty" jsonschema:"with steer access, the whole of what is asked about"`
	AnswerBy  string            `json:"answerBy,omitempty" jsonschema:"live: the agent is waiting for a decision; message: it can only be answered by sending the session a message; none: it cannot be answered"`
	Options   []WaitingOption   `json:"options,omitempty" jsonschema:"the answers the request offers; pass one's decision to session_answer"`
	Questions []WaitingQuestion `json:"questions,omitempty" jsonschema:"for a request of kind question or elicitation: what to answer, each by its id"`
	CreatedAt time.Time         `json:"createdAt"`
}

// WaitingOption is one answer a request offers.
type WaitingOption struct {
	Decision string `json:"decision" jsonschema:"the decision to pass to session_answer to choose it: accept, accept_session, decline or cancel"`
	Label    string `json:"label"`
	Warning  string `json:"warning,omitempty" jsonschema:"what to know before choosing it"`
}

// WaitingQuestion is one question a request asks.
type WaitingQuestion struct {
	ID       string           `json:"id" jsonschema:"the key of this question's answer in session_answer's answers"`
	Text     string           `json:"text"`
	Header   string           `json:"header,omitempty"`
	Options  []QuestionChoice `json:"options" jsonschema:"the choices; null for a question answered only in the user's own words"`
	Multi    bool             `json:"multi" jsonschema:"more than one choice may be given"`
	FreeText bool             `json:"freeText" jsonschema:"the user's own words may be given instead of a choice"`
	Optional bool             `json:"optional,omitempty" jsonschema:"the question may be left out of the answers"`
	Default  []string         `json:"default,omitzero" jsonschema:"what the answer starts as: choice labels or typed text. [] is none chosen; absent is no default"`
	Input    string           `json:"input,omitempty" jsonschema:"integer or number: a typed answer must be one"`
}

// QuestionChoice is one choice a question offers.
type QuestionChoice struct {
	Label       string `json:"label" jsonschema:"what to put in the question's answers to choose it"`
	Description string `json:"description,omitempty"`
}

// SessionRead is session_read's answer.
type SessionRead struct {
	Session   Session         `json:"session"`
	WaitingOn *SessionWaiting `json:"waitingOn,omitempty"`
	Entries   []SessionEntry  `json:"entries" jsonschema:"oldest first"`
	HasMore   bool            `json:"hasMore" jsonschema:"the session goes back further than entries"`
	Detail    string          `json:"detailLevel,omitempty" jsonschema:"full with steer access, summary with view access only"`
	// Access is set instead of the rest when the machine did not answer.
	Access string `json:"access,omitempty"`
	Error  string `json:"error,omitempty"`
}

func sessionRow(h relayHost, hs hostSession) Session {
	row := Session{Machine: h.Name, MachineID: h.ID, ID: hs.ID, Harness: string(hs.Harness), Profile: wire.Val(hs.Profile, ""), Cwd: hs.Cwd, Status: string(hs.Status), UpdatedAt: hs.updated,
		ArchivedAt: hs.archived, BackgroundN: len(hs.BackgroundTasks), PullRequests: hs.PullRequests, GitHubRepositories: wire.GitHubRepositories(hs.Repositories)}
	if hs.Title != nil {
		row.Title = *hs.Title
	}
	if hs.Git != nil && hs.Git.Branch != nil {
		row.Branch = *hs.Git.Branch
	}
	if hs.Preparation != nil {
		row.SetupPhase, row.Branch, row.LastError = string(hs.Preparation.Phase), hs.Preparation.Branch, wire.Val(hs.Preparation.Error, "")
	}
	if hs.Model != nil {
		row.Model = *hs.Model
	}
	if hs.PendingRequest != nil {
		row.NeedsYou = string(hs.PendingRequest.Kind)
	}
	if hs.LastError != nil {
		row.LastError = hs.LastError.Message
	}
	return row
}

// reach checks the account allows what is asked (steer or only read), then opens a channel to
// the machine a session is on. When the machine does not answer, the channel is nil and what to
// tell the client comes back instead.
func (s *Tools) reach(ctx context.Context, u Caller, machine string, steer bool) (Conn, relayHost, SessionRead, error) {
	if _, err := s.Gate(ctx, u, steer); err != nil {
		return nil, relayHost{}, SessionRead{}, err
	}
	return s.reachGated(ctx, u, machine)
}

// reachGated is reach once the setting has been checked.
func (s *Tools) reachGated(ctx context.Context, u Caller, machine string) (Conn, relayHost, SessionRead, error) {
	hosts, err := s.hosts(ctx, u)
	if err != nil {
		return nil, relayHost{}, SessionRead{}, err
	}
	h, err := pick(hosts, machine)
	if err != nil {
		return nil, relayHost{}, SessionRead{}, err
	}
	c, access, err := s.dial(ctx, u, h)
	if c != nil {
		return c, h, SessionRead{}, nil
	}
	out := SessionRead{Entries: []SessionEntry{}, Access: access}
	if err != nil {
		out.Error = err.Error()
	}
	return nil, h, out, nil
}

// read asks the machine for the newest end of a session. With full, a key that may steer reads
// in full; one that may only look, or an agent from before the full read, is refused that and
// gets the summary. Without full (the account is read-only) it is the summary whatever the
// machine's key may do: a machine that missed the change to read-only still holds steer.
func (s *Tools) read(ctx context.Context, c Conn, h relayHost, session string, messages int, full bool) (SessionRead, error) {
	var res wire.SessionRecent
	args := wire.SessionRecentParams{SessionID: session, Limit: wire.Ptr(int64(messages))}
	level := "full"
	var err error
	if full {
		err = c.Call(ctx, wire.MethodSessionRead, args, &res)
	}
	if !full || err != nil && (strings.Contains(err.Error(), "scope") || strings.Contains(err.Error(), wire.MethodSessionRead)) {
		level = "summary"
		err = c.Call(ctx, wire.MethodSessionRecent, args, &res)
	}
	if err != nil {
		// An agent from before either call refuses it by name, as one a grant may not make.
		if strings.Contains(err.Error(), wire.MethodSessionRecent) || strings.Contains(strings.ToLower(err.Error()), "method not found") {
			return SessionRead{}, fmt.Errorf("the Outpost agent on %s is too old to read a session this way; update it", h.Name)
		}
		return SessionRead{}, err
	}
	return readOf(h, res, level)
}

// readOf is session_read's answer from what the machine sent.
func readOf(h relayHost, res wire.SessionRecent, level string) (SessionRead, error) {
	hs, err := hostSessionOf(res.Session)
	if err != nil {
		return SessionRead{}, err
	}
	out := SessionRead{Session: sessionRow(h, hs), Entries: make([]SessionEntry, len(res.Entries)), HasMore: res.HasMore, Detail: level}
	for i, e := range res.Entries {
		at, err := readTime(e.At)
		if err != nil {
			return SessionRead{}, err
		}
		out.Entries[i] = SessionEntry{Kind: e.Kind, At: at, Text: e.Text, Status: wire.Val(e.Status, ""), Detail: wire.Val(e.Detail, ""),
			Clipped: wire.Val(e.Clipped, false)}
	}
	if w := res.WaitingOn; w != nil {
		created, err := readTime(w.CreatedAt)
		if err != nil {
			return SessionRead{}, err
		}
		out.WaitingOn = &SessionWaiting{ID: w.ID, Kind: string(w.Kind), Title: w.Title, Tool: wire.Val(w.Tool, ""), Command: wire.Val(w.Command, ""),
			Paths: w.Paths, Plan: wire.Val(w.Plan, ""), Detail: wire.Val(w.Detail, ""), AnswerBy: string(wire.Val(w.AnswerBy, "")),
			Options: waitingOptions(w.Options), Questions: waitingQuestions(w.Questions), CreatedAt: created}
	}
	return out, nil
}

// waitingOptions is a request's options as session_read tells them.
func waitingOptions(in []wire.SessionRequestOption) []WaitingOption {
	return wire.Each(in, func(o wire.SessionRequestOption) WaitingOption {
		return WaitingOption{Decision: o.Decision, Label: o.Label, Warning: wire.Val(o.Warning, "")}
	})
}

// waitingQuestions is a request's questions as session_read tells them.
func waitingQuestions(in []wire.SessionQuestion) []WaitingQuestion {
	return wire.Each(in, func(q wire.SessionQuestion) WaitingQuestion {
		out := WaitingQuestion{ID: q.ID, Text: q.Text, Header: wire.Val(q.Header, ""), Multi: q.Multi, FreeText: q.FreeText,
			Optional: wire.Val(q.Optional, false), Default: q.Default, Input: string(wire.Val(q.Input, ""))}
		out.Options = wire.Each(q.Options, func(o wire.Option) QuestionChoice {
			return QuestionChoice{Label: o.Label, Description: wire.Val(o.Description, "")}
		})
		return out
	})
}

func (s *Tools) sessionRead(ctx context.Context, req *mcp.CallToolRequest, in SessionReadInput) (*mcp.CallToolResult, SessionRead, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, SessionRead{}, err
	}
	if in.Machine == "" || in.Session == "" {
		return nil, SessionRead{}, errors.New("pass the machine and the session id, both from sessions_list")
	}
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	a, err := s.Gate(ctx, u, false)
	if err != nil {
		return nil, SessionRead{}, err
	}
	c, h, early, err := s.reachGated(ctx, u, in.Machine)
	if c == nil {
		return nil, early, err
	}
	defer c.Close()
	out, err := s.read(ctx, c, h, in.Session, in.Messages, a.Steer)
	return nil, out, err
}

// ---- steering: what a grant with steer may do to a session ----

// steer sends one command to a session and answers with the session as it then stands, so the
// client sees what its command did without asking again.
func (s *Tools) steer(ctx context.Context, req *mcp.CallToolRequest, machine, session, op string, args map[string]any) (*mcp.CallToolResult, SessionRead, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, SessionRead{}, err
	}
	if machine == "" || session == "" {
		return nil, SessionRead{}, errors.New("pass the machine and the session id, both from sessions_list")
	}
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	c, h, early, err := s.reach(ctx, u, machine, true)
	if c == nil {
		return nil, early, err
	}
	defer c.Close()
	if err := c.Call(ctx, wire.MethodCommand, command(session, op, args), nil); err != nil {
		if needsSteer(err) {
			return nil, SessionRead{}, readOnlyOn(h)
		}
		return nil, SessionRead{}, err
	}
	// The command is committed; what it started shows a moment later.
	select {
	case <-time.After(400 * time.Millisecond):
	case <-ctx.Done():
	}
	out, err := s.read(ctx, c, h, session, 3, true)
	if err != nil {
		// It was done; only the look afterwards failed.
		return nil, SessionRead{Entries: []SessionEntry{}, Error: "done, but the session could not be read back: " + err.Error()}, nil
	}
	return nil, out, nil
}

// command is a command for the host, with a fresh idempotency key.
func command(session, op string, args map[string]any) wire.Command {
	raw, _ := json.Marshal(args)
	cmd := wire.Command{ID: "mcp-" + hex.EncodeToString(randomBytes(12)), Op: op, Args: raw}
	if session != "" {
		cmd.SessionID = &session
	}
	return cmd
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// SessionAnswerInput is session_answer's request.
type SessionAnswerInput struct {
	Machine  string              `json:"machine" jsonschema:"the machine id (or name) the session is on"`
	Session  string              `json:"session" jsonschema:"the session id"`
	Request  string              `json:"request" jsonschema:"waitingOn.id from session_read: the request this answers, so an answer never lands on a later one"`
	Decision string              `json:"decision,omitempty" jsonschema:"one of the decisions in waitingOn.options, such as accept, accept_session, decline or cancel. For questions, accept sends the answers and decline refuses to answer"`
	Answers  map[string][]string `json:"answers,omitempty" jsonschema:"for questions: each question's id from waitingOn.questions, with the labels chosen (more than one only when the question says multi) or the user's own words when it takes free text"`
	Note     string              `json:"note,omitempty" jsonschema:"what to tell the agent with the answer, such as why a request was declined"`
}

func (s *Tools) sessionAnswer(ctx context.Context, req *mcp.CallToolRequest, in SessionAnswerInput) (*mcp.CallToolResult, SessionRead, error) {
	if in.Request == "" {
		return nil, SessionRead{}, errors.New("pass request: waitingOn.id from session_read")
	}
	if in.Decision == "" {
		if len(in.Answers) == 0 {
			return nil, SessionRead{}, errors.New("pass a decision from waitingOn.options, or answers to its questions")
		}
		in.Decision = "accept"
	}
	return s.steer(ctx, req, in.Machine, in.Session, "request.answer", map[string]any{
		"requestId": in.Request, "decision": in.Decision, "answers": in.Answers, "feedback": in.Note, "via": s.Via})
}

// SessionSendInput is session_send on the public MCP service. A reply is not accepted there.
type SessionSendInput struct {
	Machine string `json:"machine" jsonschema:"the machine id (or name) the session is on"`
	Session string `json:"session" jsonschema:"the session id"`
	Text    string `json:"text" jsonschema:"the message"`
	From    string `json:"from,omitempty" jsonschema:"optional name of the caller, shown with the message"`
}

// deviceSessionSendInput is session_send on outpost-local, where the caller is this session.
type deviceSessionSendInput struct {
	Machine string `json:"machine" jsonschema:"the machine id (or name) the session is on"`
	Session string `json:"session" jsonschema:"the session id"`
	Text    string `json:"text" jsonschema:"the message"`
	Reply   bool   `json:"reply,omitempty" jsonschema:"ask for one outcome back; otherwise the recipient does not answer"`
}

func (s *Tools) sessionSend(ctx context.Context, req *mcp.CallToolRequest, in SessionSendInput) (*mcp.CallToolResult, SessionRead, error) {
	if strings.TrimSpace(in.Text) == "" {
		return nil, SessionRead{}, errors.New("a message needs text")
	}
	text := agentMessage(agentNote{From: cleanName(in.From), Source: "mcp"}, in.Text)
	return s.steer(ctx, req, in.Machine, in.Session, "turn.send", map[string]any{"messageId": "msg-mcp-" + hex.EncodeToString(randomBytes(12)), "text": text})
}

func (s *Tools) deviceSessionSend(ctx context.Context, req *mcp.CallToolRequest, in deviceSessionSendInput) (*mcp.CallToolResult, SessionRead, error) {
	if strings.TrimSpace(in.Text) == "" {
		return nil, SessionRead{}, errors.New("a message needs text")
	}
	text := in.Text
	if u, err := s.b.Caller(req); err == nil {
		if from, machine, session, ok := s.localSender(ctx, u); ok {
			text = agentMessage(agentNote{From: from, Session: session, Machine: machine, Reply: in.Reply}, in.Text)
		}
	}
	return s.steer(ctx, req, in.Machine, in.Session, "turn.send", map[string]any{"messageId": "msg-mcp-" + hex.EncodeToString(randomBytes(12)), "text": text})
}

// localSender is the attributed outpost-local session, when this call has one. The name is that
// session's title. A lookup that fails still returns the session and machine, so the message
// can name where a reply goes.
func (s *Tools) localSender(ctx context.Context, u Caller) (from, machine, session string, ok bool) {
	if s.LocalTarget == nil {
		return
	}
	id, session, ok := s.LocalTarget()
	if !ok || id == "" || session == "" {
		return "", "", "", false
	}
	machine = id
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	c, h, _, err := s.reachGated(ctx, u, id)
	if h.Name != "" {
		machine = h.Name
	}
	if c == nil || err != nil {
		return "", machine, session, true
	}
	defer c.Close()
	var recent wire.SessionRecent
	if err := c.Call(ctx, wire.MethodSessionRecent, wire.SessionRecentParams{SessionID: session, Limit: wire.Ptr(int64(1))}, &recent); err != nil {
		return "", machine, session, true
	}
	return cleanName(wire.Val(recent.Session.Title, "")), machine, session, true
}

// SessionStopInput is session_stop's request.
type SessionStopInput struct {
	Machine string `json:"machine" jsonschema:"the machine id (or name) the session is on"`
	Session string `json:"session" jsonschema:"the session id"`
}

func (s *Tools) sessionStop(ctx context.Context, req *mcp.CallToolRequest, in SessionStopInput) (*mcp.CallToolResult, SessionRead, error) {
	return s.steer(ctx, req, in.Machine, in.Session, "turn.interrupt", map[string]any{})
}

// SessionCompleteInput is session_complete's request.
type SessionCompleteInput struct {
	Machine string `json:"machine" jsonschema:"the machine id (or name) the session is on"`
	Session string `json:"session" jsonschema:"the session id"`
	Reopen  bool   `json:"reopen,omitempty" jsonschema:"reopen a complete session instead"`
}

func (s *Tools) sessionComplete(ctx context.Context, req *mcp.CallToolRequest, in SessionCompleteInput) (*mcp.CallToolResult, SessionRead, error) {
	res, out, err := s.steer(ctx, req, in.Machine, in.Session, "session.archive", map[string]any{"archived": !in.Reopen})
	return res, out, completeRefusal(err)
}

// completeRefusal says plainly why the machine would not complete (or reopen) a session.
func completeRefusal(err error) error {
	var rpcErr *wire.Error
	switch {
	case !errors.As(err, &rpcErr):
		return err
	case strings.Contains(rpcErr.Message, "named agent"):
		return errors.New("this is a named agent's permanent chat; it cannot be marked complete or reopened")
	case strings.Contains(rpcErr.Message, "worktree setup"):
		return errors.New("this session's worktree is still being set up; cancel the setup or wait for it to finish, then mark it complete")
	}
	return err
}

// FoldersInput is folders_list's request.
type FoldersInput struct {
	Machine string `json:"machine,omitempty" jsonschema:"a machine id or name; empty for every machine"`
}

// Folder is a place sessions have worked.
type Folder struct {
	Machine   string    `json:"machine"`
	MachineID string    `json:"machineId"`
	Folder    string    `json:"folder" jsonschema:"the full path: a repository's main folder when it is one"`
	Git       bool      `json:"git" jsonschema:"it is a git repository, so a session can have a branch of its own"`
	Agents    []string  `json:"agents" jsonschema:"the agents that have worked here: claude, codex, antigravity, grok, opencode, pi"`
	Sessions  int       `json:"sessions"`
	LastUsed  time.Time `json:"lastUsed"`
}

// Folders is folders_list's answer.
type Folders struct {
	Folders []Folder  `json:"folders"`
	Skipped []Machine `json:"skipped,omitempty"`
}

func (s *Tools) foldersList(ctx context.Context, req *mcp.CallToolRequest, in FoldersInput) (*mcp.CallToolResult, Folders, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, Folders{}, err
	}
	if _, err := s.Gate(ctx, u, false); err != nil {
		return nil, Folders{}, err
	}
	results, err := s.watchAll(ctx, u, in.Machine)
	if err != nil {
		return nil, Folders{}, err
	}
	out := Folders{Folders: []Folder{}, Skipped: skippedOf(results)}
	for _, r := range results {
		byPath := map[string]*Folder{}
		for _, hs := range r.sessions {
			path, git := hs.Cwd, false
			if hs.Git != nil && hs.Git.Repo != "" {
				path, git = hs.Git.Repo, true
			}
			f := byPath[path]
			if f == nil {
				f = &Folder{Machine: r.h.Name, MachineID: r.h.ID, Folder: path, Agents: []string{}}
				byPath[path] = f
			}
			f.Git = f.Git || git
			f.Sessions++
			if !slices.Contains(f.Agents, string(hs.Harness)) {
				f.Agents = append(f.Agents, string(hs.Harness))
			}
			if hs.updated.After(f.LastUsed) {
				f.LastUsed = hs.updated
			}
		}
		for _, f := range byPath {
			slices.Sort(f.Agents)
			out.Folders = append(out.Folders, *f)
		}
	}
	slices.SortFunc(out.Folders, func(a, b Folder) int { return b.LastUsed.Compare(a.LastUsed) })
	return nil, out, nil
}

// SessionStartInput is session_start's request.
type SessionStartInput struct {
	Profile     string `json:"profile,omitempty" jsonschema:"subscription profile for this agent on this machine from machines_list; omit for its default sign-in"`
	Machine     string `json:"machine" jsonschema:"the machine id or name, from machines_list"`
	Agent       string `json:"agent" jsonschema:"claude (Claude Code), codex, antigravity (Gemini), grok, opencode or pi: one machines_list shows on the machine"`
	Folder      string `json:"folder,omitempty" jsonschema:"the full path of the folder to work in, such as one from folders_list; required unless github is given; do not combine with github"`
	GitHub      string `json:"github,omitempty" jsonschema:"GitHub repository as owner/name, from github_repos_list; instead of folder; requires from and branch and a GitHub connection in Outpost Preferences → Integrations"`
	Prompt      string `json:"prompt" jsonschema:"the first message, in the user's words: what the session is to do"`
	Name        string `json:"name,omitempty" jsonschema:"a title for the session; left out, it is named from the prompt"`
	Permissions string `json:"permissions,omitempty" jsonschema:"ask (the default), accept-edits, auto or full-access; full-access only when the user asked for it"`
	Plan        bool   `json:"plan,omitempty" jsonschema:"start in plan mode: the agent proposes a plan and waits for it to be approved (Claude Code, Gemini, Grok, OpenCode and Pi)"`
	Branch      string `json:"branch,omitempty" jsonschema:"give the session its own git worktree on a new branch of this name; required with github; with folder, the folder must be in a git repository"`
	From        string `json:"from,omitempty" jsonschema:"with github: required existing source branch name from github_branches_list (not a tag, commit or 'published main'); with folder and branch: a local revision or 'published main' to fetch main's upstream, defaulting to the current commit"`
	Model       string `json:"model,omitempty" jsonschema:"a model id the agent offers; its default when left out"`
	Effort      string `json:"effort,omitempty" jsonschema:"reasoning effort, where the model takes one: low, medium, high…"`
	Group       string `json:"group,omitempty" jsonschema:"a group id from groups_list to put the new session in, or none for no group; left out, a session started from another session joins that session's group"`
}

var startModes = []string{"ask", "accept-edits", "auto", "full-access"}

// fullPath reports whether p is a full path on some machine: from the root on Unix, or from a
// drive (C:\work, C:/work) or a share (\\server\share) on Windows. The machine's system is not
// known here, and the machine checks the folder itself.
func fullPath(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\\`) {
		return true
	}
	if len(p) < 3 || p[1] != ':' || (p[2] != '\\' && p[2] != '/') {
		return false
	}
	return (p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')
}

// deviceSessionStartInput is session_start on outpost-local, where the caller is a session on
// this machine and may ask to hear back.
type deviceSessionStartInput struct {
	SessionStartInput
	Reply bool `json:"reply,omitempty" jsonschema:"hear back once, as an agent-message with an outcome attribute, when the new session finishes its first assignment (its final text and pull requests), fails, or stalls; no need to poll or set a wake"`
}

func (s *Tools) deviceSessionStart(ctx context.Context, req *mcp.CallToolRequest, in deviceSessionStartInput) (*mcp.CallToolResult, SessionRead, error) {
	return s.startSession(ctx, req, in.SessionStartInput, in.Reply)
}

func (s *Tools) sessionStart(ctx context.Context, req *mcp.CallToolRequest, in SessionStartInput) (*mcp.CallToolResult, SessionRead, error) {
	return s.startSession(ctx, req, in, false)
}

func (s *Tools) startSession(ctx context.Context, req *mcp.CallToolRequest, in SessionStartInput, reply bool) (*mcp.CallToolResult, SessionRead, error) {
	if reply && !s.replyOn() {
		return nil, SessionRead{}, errReplyOff
	}
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, SessionRead{}, err
	}
	in.Agent, in.Folder = strings.ToLower(strings.TrimSpace(in.Agent)), strings.TrimSpace(in.Folder)
	in.GitHub, in.Branch, in.From = strings.TrimSpace(in.GitHub), strings.TrimSpace(in.Branch), strings.TrimSpace(in.From)
	switch {
	case in.Machine == "":
		return nil, SessionRead{}, errors.New("pass the machine, from machines_list")
	case in.GitHub != "" && in.Folder != "":
		return nil, SessionRead{}, errors.New("pass either folder or github, not both")
	case in.GitHub != "" && !gitops.ValidGitHubRepo(in.GitHub):
		return nil, SessionRead{}, errors.New("github must be a repository as owner/name, from github_repos_list")
	case in.GitHub != "" && (in.From == "" || in.Branch == ""):
		return nil, SessionRead{}, errors.New("github needs from (an existing source branch) and branch (a new branch name)")
	case in.GitHub == "" && !fullPath(in.Folder):
		return nil, SessionRead{}, errors.New(`folder is a full path, such as /home/me/work or C:\Users\me\work; folders_list shows the ones in use`)
	case in.From != "" && in.Branch == "":
		return nil, SessionRead{}, errors.New("from needs branch: the new branch to create")
	case strings.TrimSpace(in.Prompt) == "":
		return nil, SessionRead{}, errors.New("a session needs a first prompt")
	}
	if in.Permissions == "" {
		// Unasked, a session started from here asks before it acts: the person is not watching it.
		in.Permissions = "ask"
	}
	if !slices.Contains(startModes, in.Permissions) {
		return nil, SessionRead{}, fmt.Errorf("permissions is one of %s", strings.Join(startModes, ", "))
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute) // a worktree of a large repository takes a while
	defer cancel()
	access, err := s.Gate(ctx, u, true)
	if err != nil {
		return nil, SessionRead{}, err
	}
	if err := access.harness(in.Agent); err != nil {
		return nil, SessionRead{}, err
	}
	group, err := s.startGroup(ctx, u, strings.TrimSpace(in.Group))
	if err != nil {
		return nil, SessionRead{}, err
	}
	c, h, early, err := s.reachGated(ctx, u, in.Machine)
	if c == nil {
		return nil, early, err
	}
	defer c.Close()
	if in.Profile != "" || in.GitHub != "" {
		var info wire.HostInfoResult
		if err := c.Call(ctx, wire.MethodHostInfo, nil, &info); err != nil {
			return nil, SessionRead{}, err
		}
		if in.Profile != "" && !slices.Contains(hostProfiles(info.Host)[in.Agent], in.Profile) {
			return nil, SessionRead{}, fmt.Errorf("unknown %s subscription profile %q on %s", in.Agent, in.Profile, h.Name)
		}
		if in.GitHub != "" && (info.Host == nil || !slices.Contains(info.Host.Capabilities, "session.github")) {
			return nil, SessionRead{}, fmt.Errorf("update Outpost on %s to start sessions from GitHub", h.Name)
		}
	}
	id := "ses_mcp-" + hex.EncodeToString(randomBytes(12))
	args := map[string]any{"sessionId": id, "harness": in.Agent, "cwd": in.Folder, "mode": in.Permissions, "plan": in.Plan,
		"prompt": in.Prompt, "messageId": "msg-mcp-" + hex.EncodeToString(randomBytes(12))}
	if in.Profile != "" {
		args["profile"] = in.Profile
	}
	if in.Name = strings.TrimSpace(in.Name); in.Name != "" {
		args["title"] = in.Name
	}
	if in.Model != "" {
		args["model"] = in.Model
	}
	if in.Effort != "" {
		args["effort"] = in.Effort
	}
	if in.Branch != "" {
		worktree := map[string]any{"branch": in.Branch, "from": in.From, "background": true}
		if in.GitHub != "" {
			worktree["github"] = in.GitHub
		}
		args["worktree"] = worktree
	}
	if err := c.Call(ctx, wire.MethodCommand, command("", "session.start", args), nil); err != nil {
		if needsSteer(err) {
			return nil, SessionRead{}, readOnlyOn(h)
		}
		if needsTerminal(err) {
			return nil, SessionRead{}, noFullAccessOn(h)
		}
		return nil, SessionRead{}, err
	}
	if reply {
		s.watchReply(u, h, id)
	}
	grouped := ""
	if group != "" {
		if err := s.b.GroupMember(ctx, u, h.ID, id, group); err != nil {
			grouped = "started, but it could not be put in its group (" + err.Error() + "); session_group can do that"
		}
	}
	select {
	case <-time.After(400 * time.Millisecond):
	case <-ctx.Done():
	}
	out, err := s.read(ctx, c, h, id, 3, true)
	if err != nil {
		out = SessionRead{Session: Session{Machine: h.Name, MachineID: h.ID, ID: id}, Entries: []SessionEntry{}, Error: "started, but the session could not be read back: " + err.Error()}
	}
	if grouped != "" {
		out.Error = strings.TrimPrefix(out.Error+"; "+grouped, "; ")
	}
	return nil, out, nil
}

// startGroup is the group a new session goes in (docs/contract.md, section 10b): the one named,
// none for "none", or else the calling session's when outpost-local knows it. A group named
// must exist; the caller's is looked up quietly, so a server that keeps no groups lets a start go on.
func (s *Tools) startGroup(ctx context.Context, u Caller, named string) (string, error) {
	if named == "none" {
		return "", nil
	}
	if named != "" {
		list, err := s.b.GroupsList(ctx, u)
		if groupStatus(err, http.StatusNotFound) {
			return "", ErrGroupsOff
		}
		if err != nil {
			return "", err
		}
		for _, g := range list.Groups {
			if g.ID == named {
				return named, nil
			}
		}
		return "", errors.New("no such group; groups_list shows them, or pass none")
	}
	if s.LocalTarget == nil {
		return "", nil
	}
	machine, session, ok := s.LocalTarget()
	if !ok || machine == "" || session == "" {
		return "", nil
	}
	list, err := s.b.GroupsList(ctx, u)
	if err != nil {
		return "", nil
	}
	for _, m := range list.Members {
		if m.HostID == machine && m.SessionID == session {
			return m.GroupID, nil
		}
	}
	return "", nil
}
