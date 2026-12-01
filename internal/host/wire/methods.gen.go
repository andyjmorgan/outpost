// Code generated from wire/host.openrpc.json. DO NOT EDIT.

package wire

// Protocol is the wire protocol version sent in host.hello.
const Protocol = 1

// Method names.
const (
	// MethodHostHello: First message on the device socket: the device, this run of the agent and its version. The control plane gets a safe form in which hostname, user and home are empty and capabilities is null; a client reads the full form from host.info.
	MethodHostHello = "host.hello"
	// MethodHostPing: Keep-alive on the device socket, every 15 s from the agent. The result is the pong. The agent answers one from the control plane too.
	MethodHostPing = "host.ping"
	// MethodHostAuth: A refreshed access token for a long-lived socket. An invalid token closes the socket with 4401.
	MethodHostAuth = "host.auth"
	// MethodStreamData: Bytes on a channel, starting at `offset` (absolute, per channel and direction).
	MethodStreamData = "stream.data"
	// MethodStreamEof: The sender's direction of the channel is finished at `offset`.
	MethodStreamEof = "stream.eof"
	// MethodStreamError: The channel failed; both directions are closed.
	MethodStreamError = "stream.error"
	// MethodStreamAck: The receiver has consumed the channel's bytes up to `offset`; the sender may have 1 MiB in flight past it.
	MethodStreamAck = "stream.ack"
	// MethodProcessSpawn: Start a process. Its output streams on new channels; it outlives the socket.
	MethodProcessSpawn = "process.spawn"
	// MethodProcessStdin: Write to a process's stdin without a channel. Idempotent by offset: bytes before the process's stdin position are skipped.
	MethodProcessStdin = "process.stdin"
	// MethodProcessStdinClose: Close a process's stdin (the same as stream.eof on its stdin channel).
	MethodProcessStdinClose = "process.stdin.close"
	// MethodProcessResize: Resize a pty process or terminal.
	MethodProcessResize = "process.resize"
	// MethodProcessKill: Signal a process's group (default TERM).
	MethodProcessKill = "process.kill"
	// MethodProcessReattach: Re-open a process's channels on this connection and replay its output from the given offsets (16 MiB ring per stream).
	MethodProcessReattach = "process.reattach"
	// MethodProcessList: Every process and terminal the agent holds, running or recently exited.
	MethodProcessList = "process.list"
	// MethodProcessExited: A process exited. Sent after its output channels reached eof on this connection; repeated after a reattach.
	MethodProcessExited = "process.exited"
	// MethodTerminalOpen: A login shell (or the given command) on a pty. One bidirectional channel; resize with process.resize; reattach with process.reattach.
	MethodTerminalOpen = "terminal.open"
	// MethodTmuxList: The tmux sessions on the default server (or a named socket), newest activity first. tmux not installed, or no server running, is an empty list, not an error. Read only: it never starts a server or touches a session.
	MethodTmuxList = "tmux.list"
	// MethodFilesList: One directory level, sorted by name.
	MethodFilesList = "files.list"
	// MethodFilesStat: Whether a path exists and what it is.
	MethodFilesStat = "files.stat"
	// MethodFilesRead: A small file inline (default 1 MiB), as utf-8 text or base64.
	MethodFilesRead = "files.read"
	// MethodFilesWrite: A small file inline (base64, at most 8 MiB decoded), written atomically. Larger files use files.push.
	MethodFilesWrite = "files.write"
	// MethodFilesMkdir: Create a directory (with parents by default).
	MethodFilesMkdir = "files.mkdir"
	// MethodFilesRemove: Remove a file, or a directory (recursive: true for a non-empty one). The home directory itself is refused.
	MethodFilesRemove = "files.remove"
	// MethodFilesRealpath: The canonical path (symlinks resolved).
	MethodFilesRealpath = "files.realpath"
	// MethodFilesPull: Stream a file to the client on a new channel; the result carries its size and sha256 (computed before streaming).
	MethodFilesPull = "files.pull"
	// MethodFilesPush: Open a channel the client streams a file into. On its eof the agent checks size and sha256, renames the file into place and sends files.push.done.
	MethodFilesPush = "files.push"
	// MethodFilesPushDone: A files.push finished: written and verified, or failed (error set, nothing renamed into place).
	MethodFilesPushDone = "files.push.done"
	// MethodGitInfo: Whether a path is in a repository, and the repository's name, branch, root, slug and default branch.
	MethodGitInfo = "git.info"
	// MethodGitStatus: The working tree's status (porcelain v1, untracked files included).
	MethodGitStatus = "git.status"
	// MethodGitDiff: A unified diff (renames detected), optionally for one path; text, cut at maxBytes (default 1 MiB). Without base or head: the working tree against HEAD (staged and unstaged). With head only: that commit against its parent (the empty tree for a root commit). With base only: the working tree against base. With both: base against head. stat adds per-file counts (numstat).
	MethodGitDiff = "git.diff"
	// MethodGitRevs: Resolves revisions to full SHAs: HEAD, its upstream (@{u}), the default branch and HEAD's merge-base with it, plus any refs asked for (null when one does not resolve).
	MethodGitRevs = "git.revs"
	// MethodGitBranches: Local branches and the current one.
	MethodGitBranches = "git.branches"
	// MethodGitWorktreeCreate: Creates a worktree from a local revision or a freshly fetched published source. A Git failure returns success: false.
	MethodGitWorktreeCreate = "git.worktreeCreate"
	// MethodGitWorktreeRemove: git worktree remove [--force] <path>. A git failure is success: false with git's message.
	MethodGitWorktreeRemove = "git.worktreeRemove"
	// MethodCodexAttach: Open a channel carrying the Codex app-server's JSON-RPC, one message per line, both ways. shared: boot Codex Desktop's daemon unless one runs, then `codex app-server proxy`, its WebSocket-over-stdio unwrapped by the agent. process: a private `codex app-server --listen stdio://`. The client sends initialize. Steps arrive as codex.step before the answer.
	MethodCodexAttach = "codex.attach"
	// MethodCodexDetach: Close a codex.attach channel and end its exec (the shared daemon keeps running).
	MethodCodexDetach = "codex.detach"
	// MethodCodexStep: A codex.attach step, sent by the agent before the answer: probe, version, boot, connect, ready.
	MethodCodexStep = "codex.step"
	// MethodClaudeSpawn: Start the Claude Code CLI in stream-json mode for a session (new or resumed) as a process with stdin; records it in the session registry with its owner.
	MethodClaudeSpawn = "claude.spawn"
	// MethodClaudeSessionsList: The sessions this agent started or imported, newest first.
	MethodClaudeSessionsList = "claude.sessions.list"
	// MethodClaudeSessionsGet: One registry session.
	MethodClaudeSessionsGet = "claude.sessions.get"
	// MethodClaudeSessionsUpdate: Set a session's name, cwd, model or permissionMode (null clears), or its lastOffset.
	MethodClaudeSessionsUpdate = "claude.sessions.update"
	// MethodClaudeSessionsHostList: Every Claude session the host knows (ours, live in a terminal, idle transcripts), newest first. Read only.
	MethodClaudeSessionsHostList = "claude.sessions.hostList"
	// MethodClaudeSessionsImport: Adopt an idle host session into the registry (owner = the importer). One live in a terminal is refused (409).
	MethodClaudeSessionsImport = "claude.sessions.import"
	// MethodClaudeSessionsHistory: A page of a session's history, oldest first: the transcript's messages and its sub-agents' in one order, each with its uuid and its position in that order. The last limit messages, or with before the limit messages just before that one (404 when no message has that uuid). Strings cut at 4000 characters, at most 1 MiB filled from the newest, truncated when older messages exist.
	MethodClaudeSessionsHistory = "claude.sessions.history"
	// MethodClaudeSessionsRemove: Drop a session from the registry; delete its transcript (~/.claude/projects/<slug>/<id>.jsonl) only when deleteTranscript is true. Refused (409) while a process of this agent runs it or it is live in a terminal.
	MethodClaudeSessionsRemove = "claude.sessions.remove"
	// MethodHostOpenUrl: A process the agent spawned opened a URL (its BROWSER or xdg-open is the agent's open-url helper): a login link to show in the room of the session it is attributed to. Only callers that descend from a process the agent spawned, presenting that spawn's token, get here. redirectPort is the loopback port the URL's redirect_uri names (the only port http.loopbackGet then accepts, for 10 minutes). The URL never carries the callback's one-time code. Sent only to the owner's browsers whose key holds steer, never to a delegated key or the control plane.
	MethodHostOpenUrl = "host.openUrl"
	// MethodHttpLoopbackGet: Replay a login callback: GET http://127.0.0.1:port<pathAndQuery> (then [::1]) on the machine, without a proxy and without following redirects. Only to a port a host.openUrl announced in the last 10 minutes; a 2xx or 3xx answer uses the port up. Answers the status and the start of the body, never headers. The agent does not log pathAndQuery.
	MethodHttpLoopbackGet = "http.loopbackGet"
	// MethodHostMetricsSubscribe: Start host.metrics notifications on this connection every intervalSeconds (default 5, at least 1); the first one follows the answer at once. Ends with the socket.
	MethodHostMetricsSubscribe = "host.metrics.subscribe"
	// MethodHostMetricsUnsubscribe: Stop a metrics subscription.
	MethodHostMetricsUnsubscribe = "host.metrics.unsubscribe"
	// MethodHostMetricsSnapshot: One metrics sample now (CPU percentages measured over 250 ms).
	MethodHostMetricsSnapshot = "host.metrics.snapshot"
	// MethodHostMetrics: A metrics sample for a subscription. Byte counters are cumulative; the client derives rates.
	MethodHostMetrics = "host.metrics"
	// MethodHostKey: The machine's Noise static public key, sent after host.hello on every connection, for clients to open an encrypted channel with (they pin it on first use).
	MethodHostKey = "host.key"
	// MethodHostWakeReady: Sent after host.hello by an agent that keeps named-agent timers: the control plane may now send host.wake.due.
	MethodHostWakeReady = "host.wake.ready"
	// MethodHostWakeSet: Store or move one opaque timer on the control plane. The id and deadline are all it learns; what the timer is for stays on the machine.
	MethodHostWakeSet = "host.wake.set"
	// MethodHostWakeClear: Remove one timer: a cancel, or the acknowledgement of a delivered one (until then it is delivered again).
	MethodHostWakeClear = "host.wake.clear"
	// MethodHostWakeDue: Timers whose deadline has passed, sent after host.wake.ready and on each host.ping until host.wake.clear acknowledges them. The agent checks each against its own record before acting.
	MethodHostWakeDue = "host.wake.due"
	// MethodAuthToken: Present the owner's identity token: the only call a key the machine does not know may make, within 30 s of the handshake. The token must be signed by the identity provider, name the account this machine is enrolled to, and carry this key's fingerprint as its nonce; the key is then trusted with every scope. A known key gets its record back. A refusal is 403 and closes the channel.
	MethodAuthToken = "auth.token"
	// MethodHostInfo: Who the client is talking to and what its key may do. host (the full host.hello, naming the machine, its user and its tools) is only included for a key with view.
	MethodHostInfo = "host.info"
	// MethodGrantsList: The delegated keys the machine honours (only the Outpost MCP key) and the MCP setting. Only an owner's browser with admin, never a delegated key.
	MethodGrantsList = "grants.list"
	// MethodMcpSet: Turn the owner's Outpost MCP key on, off or read-only on this machine. The machine fetches the key itself from its configured MCP service. A setting older than the last one taken is ignored (the answer is the state as it stands). Channels opened by the old key close. Only an owner's browser with admin.
	MethodMcpSet = "mcp.set"
	// MethodSessionsWatch: Every session on the machine, then sessions.events on this connection for each change (session.updated / session.removed) until subscription.cancel or the channel ends. Reachable by the Outpost MCP key.
	MethodSessionsWatch = "sessions.watch"
	// MethodSessionsFolders: The folders sessions have worked in on this machine, most recently used first, each once: the New session dialog's recent folders. From the session store (a session in a worktree of its own counts as its repository; named agents are left out) and the legacy registry. limit defaults to 10, at most 50.
	MethodSessionsFolders = "sessions.folders"
	// MethodSessionSubscribe: One session: a snapshot (newest window) or, when the gap since after is small (under 128 events and 1 MiB, within the retained tail), a replay of the events since. Live events follow as session.events; drop any seq already held.
	MethodSessionSubscribe = "session.subscribe"
	// MethodSubscriptionCancel: End a subscription. Only the connection that opened it can; the answer is the same either way. Reachable by the Outpost MCP key.
	MethodSubscriptionCancel = "subscription.cancel"
	// MethodSessionPage: Older items: those with an ordinal below before (at least 1; the newest window comes from session.subscribe), with the turns and requests they refer to. At most limit (default and most 200) items and about 1 MiB.
	MethodSessionPage = "session.page"
	// MethodSessionRecent: The newest end of a session as a short account for a client that is not a browser: the session, what it waits on, and the last limit things said (default 10, at most 50) with a line per step since. Never tells a login link. Reachable by the Outpost MCP key.
	MethodSessionRecent = "session.recent"
	// MethodSessionRead: session.recent with each step's outcome (output, tool input and answer, diff) and the agent's thinking. Reachable by the Outpost MCP key.
	MethodSessionRead = "session.read"
	// MethodSessionInspect: What a session's agent is running with: its context window and tool servers. Starts the agent's process if it is not running (sending the model nothing), unless ifRunning, which answers from the store with dormant: true (hosts advertising the session.inspect.ifRunning capability).
	MethodSessionInspect = "session.inspect"
	// MethodSessionDebug: The raw CLI traffic of a session, captured per connection while an admin browser has it open (the wire debug view). action: prime (before starting or forking a session, to include its handshake), open, read (frames after the exclusive sequence after) or close. Keeps up to 512 messages or 4 MiB per open session in memory. read answers { first, last, frames }; the others answer {}.
	MethodSessionDebug = "session.debug"
	// MethodSessionMcpSignIn: Starts the sign-in of one of a session's tool servers (Claude Code only, mcp_authenticate) and answers its page: { url, callback }. url is empty when the server signed in without help. The page is also added to the conversation as a link item with server set. callback: the sign-in ends on a localhost address on the machine, which the CLI listens on (http.loopbackGet can replay it from another device); false (a claude.ai connector): it ends on the provider's site, and session.mcpReconnect connects the server afterwards. Starts the process if it is not running, never replaces one.
	MethodSessionMcpSignIn = "session.mcpSignIn"
	// MethodSessionMcpReconnect: Connects one of a session's tool servers again (Claude Code only, mcp_reconnect): after a sign-in that ends on the provider's site, or to retry a failed server.
	MethodSessionMcpReconnect = "session.mcpReconnect"
	// MethodSessionWorktreeDraft: The first prompt saved for a session whose worktree is being prepared (session.start with worktree.background). Registered only on hosts that prepare worktrees.
	MethodSessionWorktreeDraft = "session.worktreeDraft"
	// MethodCommand: Every mutation of a session. id is the client's idempotency key: a repeat returns the first result and does nothing. Acknowledged means recorded, not done. Some arguments need more than steer (403): putting a session into full-access mode needs terminal, and images (paths on the machine) need files. session.start refuses a cwd (or a worktree's repository) that is not an existing directory, 422, or the agent's state directory, 403, with data.reason folderMissing, notAFolder, folderUnreadable or protected. Reachable by the Outpost MCP key.
	MethodCommand = "command"
	// MethodSessionsEvents: Changes to the list of sessions for a sessions.watch subscription, in seq order, up to 64 per notification.
	MethodSessionsEvents = "sessions.events"
	// MethodSessionEvents: Changes inside one session for a session.subscribe subscription, in seq order, up to 64 per notification.
	MethodSessionEvents = "session.events"
	// MethodSubscriptionClosed: The host ended a subscription (reason resume_required: the client fell more than 1,000 events or 8 MiB behind). Subscribe again from the last seq held.
	MethodSubscriptionClosed = "subscription.closed"
	// MethodAgentsCreate: Create a named agent's idle permanent session (Ask mode, home directory). Its id is derived from the caller's key and requestKey; a repeat with the same profile returns that session. Refuses id, revision, mode, plan and model. Reachable by the Outpost MCP key.
	MethodAgentsCreate = "agents.create"
	// MethodAgentsSaveProfile: Create or edit a named agent: its profile, standing prompt and session settings. An edit carries the revision it read; a stale one is refused (409). Publishes <state>/agents/<id>/AGENT.md.
	MethodAgentsSaveProfile = "agents.saveProfile"
	// MethodAgentsSaveDefinition: Save a standalone definition (id and prompt only). Refused for a named agent's id (409).
	MethodAgentsSaveDefinition = "agents.saveDefinition"
	// MethodAgentsReadDefinition: A named agent's editable profile and exact standing prompt, or a standalone definition's id and prompt.
	MethodAgentsReadDefinition = "agents.readDefinition"
	// MethodAgentsDelete: Remove a named agent: its definition file, permanent session, profile and pending timers.
	MethodAgentsDelete = "agents.delete"
	// MethodAgentsSetWake: Schedule (at) or cancel one future turn for a named agent's session. The machine registers an opaque timer with the control plane (host.wake.set). Reachable by the Outpost MCP key.
	MethodAgentsSetWake = "agents.setWake"
	// MethodAgentsGetSchedule: A named agent's scheduled assignment. Reachable by the Outpost MCP key.
	MethodAgentsGetSchedule = "agents.getSchedule"
	// MethodAgentsSetSchedule: Set or cancel a named agent's scheduled assignment. revision, when given, must match the current one (the empty revision is an empty schedule). Reachable by the Outpost MCP key.
	MethodAgentsSetSchedule = "agents.setSchedule"
	// MethodModelsList: A harness's model picker (cached). Reachable by the Outpost MCP key.
	MethodModelsList = "models.list"
	// MethodUsageRead: The signed-in account's usage limits for a harness (cached). Reachable by the Outpost MCP key.
	MethodUsageRead = "usage.read"
	// MethodToolsCheck: The installed coding CLIs, their versions and whether a newer one is published.
	MethodToolsCheck = "tools.check"
	// MethodToolsUpdate: Run a CLI's own updater (claude or codex). A running session keeps its version; the next one gets the new one.
	MethodToolsUpdate = "tools.update"
	// MethodShapesList: The outlines (key paths and value types, never values) of native messages an adapter did not know, recorded on this machine. The machine never sends them anywhere itself.
	MethodShapesList = "shapes.list"
	// MethodHostMetricsHistory: The samples of the last 5 minutes (one every 5 s), oldest first, so a chart starts full.
	MethodHostMetricsHistory = "host.metrics.history"
)

// Reserved method names: planned, answered with -32601 by this agent version.
const (
	MethodHostUpdate = "host.update"
)

// MethodInfo describes one method of the document.
type MethodInfo struct {
	Name         string
	Direction    string // agent, plane or both
	Notification bool
}

// Methods lists every method of the document, in document order.
var Methods = []MethodInfo{
	{Name: MethodHostHello, Direction: "agent", Notification: true},
	{Name: MethodHostPing, Direction: "both", Notification: false},
	{Name: MethodHostAuth, Direction: "agent", Notification: false},
	{Name: MethodStreamData, Direction: "both", Notification: true},
	{Name: MethodStreamEof, Direction: "both", Notification: true},
	{Name: MethodStreamError, Direction: "both", Notification: true},
	{Name: MethodStreamAck, Direction: "both", Notification: true},
	{Name: MethodProcessSpawn, Direction: "plane", Notification: false},
	{Name: MethodProcessStdin, Direction: "plane", Notification: false},
	{Name: MethodProcessStdinClose, Direction: "plane", Notification: false},
	{Name: MethodProcessResize, Direction: "plane", Notification: false},
	{Name: MethodProcessKill, Direction: "plane", Notification: false},
	{Name: MethodProcessReattach, Direction: "plane", Notification: false},
	{Name: MethodProcessList, Direction: "plane", Notification: false},
	{Name: MethodProcessExited, Direction: "agent", Notification: true},
	{Name: MethodTerminalOpen, Direction: "plane", Notification: false},
	{Name: MethodTmuxList, Direction: "plane", Notification: false},
	{Name: MethodFilesList, Direction: "plane", Notification: false},
	{Name: MethodFilesStat, Direction: "plane", Notification: false},
	{Name: MethodFilesRead, Direction: "plane", Notification: false},
	{Name: MethodFilesWrite, Direction: "plane", Notification: false},
	{Name: MethodFilesMkdir, Direction: "plane", Notification: false},
	{Name: MethodFilesRemove, Direction: "plane", Notification: false},
	{Name: MethodFilesRealpath, Direction: "plane", Notification: false},
	{Name: MethodFilesPull, Direction: "plane", Notification: false},
	{Name: MethodFilesPush, Direction: "plane", Notification: false},
	{Name: MethodFilesPushDone, Direction: "agent", Notification: true},
	{Name: MethodGitInfo, Direction: "plane", Notification: false},
	{Name: MethodGitStatus, Direction: "plane", Notification: false},
	{Name: MethodGitDiff, Direction: "plane", Notification: false},
	{Name: MethodGitRevs, Direction: "plane", Notification: false},
	{Name: MethodGitBranches, Direction: "plane", Notification: false},
	{Name: MethodGitWorktreeCreate, Direction: "plane", Notification: false},
	{Name: MethodGitWorktreeRemove, Direction: "plane", Notification: false},
	{Name: MethodCodexAttach, Direction: "plane", Notification: false},
	{Name: MethodCodexDetach, Direction: "plane", Notification: false},
	{Name: MethodCodexStep, Direction: "agent", Notification: true},
	{Name: MethodClaudeSpawn, Direction: "plane", Notification: false},
	{Name: MethodClaudeSessionsList, Direction: "plane", Notification: false},
	{Name: MethodClaudeSessionsGet, Direction: "plane", Notification: false},
	{Name: MethodClaudeSessionsUpdate, Direction: "plane", Notification: false},
	{Name: MethodClaudeSessionsHostList, Direction: "plane", Notification: false},
	{Name: MethodClaudeSessionsImport, Direction: "plane", Notification: false},
	{Name: MethodClaudeSessionsHistory, Direction: "plane", Notification: false},
	{Name: MethodClaudeSessionsRemove, Direction: "plane", Notification: false},
	{Name: MethodHostOpenUrl, Direction: "agent", Notification: true},
	{Name: MethodHttpLoopbackGet, Direction: "plane", Notification: false},
	{Name: MethodHostMetricsSubscribe, Direction: "plane", Notification: false},
	{Name: MethodHostMetricsUnsubscribe, Direction: "plane", Notification: false},
	{Name: MethodHostMetricsSnapshot, Direction: "plane", Notification: false},
	{Name: MethodHostMetrics, Direction: "agent", Notification: true},
	{Name: MethodHostKey, Direction: "agent", Notification: true},
	{Name: MethodHostWakeReady, Direction: "agent", Notification: true},
	{Name: MethodHostWakeSet, Direction: "agent", Notification: false},
	{Name: MethodHostWakeClear, Direction: "agent", Notification: false},
	{Name: MethodHostWakeDue, Direction: "plane", Notification: true},
	{Name: MethodAuthToken, Direction: "plane", Notification: false},
	{Name: MethodHostInfo, Direction: "plane", Notification: false},
	{Name: MethodGrantsList, Direction: "plane", Notification: false},
	{Name: MethodMcpSet, Direction: "plane", Notification: false},
	{Name: MethodSessionsWatch, Direction: "plane", Notification: false},
	{Name: MethodSessionsFolders, Direction: "plane", Notification: false},
	{Name: MethodSessionSubscribe, Direction: "plane", Notification: false},
	{Name: MethodSubscriptionCancel, Direction: "plane", Notification: false},
	{Name: MethodSessionPage, Direction: "plane", Notification: false},
	{Name: MethodSessionRecent, Direction: "plane", Notification: false},
	{Name: MethodSessionRead, Direction: "plane", Notification: false},
	{Name: MethodSessionInspect, Direction: "plane", Notification: false},
	{Name: MethodSessionDebug, Direction: "plane", Notification: false},
	{Name: MethodSessionMcpSignIn, Direction: "plane", Notification: false},
	{Name: MethodSessionMcpReconnect, Direction: "plane", Notification: false},
	{Name: MethodSessionWorktreeDraft, Direction: "plane", Notification: false},
	{Name: MethodCommand, Direction: "plane", Notification: false},
	{Name: MethodSessionsEvents, Direction: "agent", Notification: true},
	{Name: MethodSessionEvents, Direction: "agent", Notification: true},
	{Name: MethodSubscriptionClosed, Direction: "agent", Notification: true},
	{Name: MethodAgentsCreate, Direction: "plane", Notification: false},
	{Name: MethodAgentsSaveProfile, Direction: "plane", Notification: false},
	{Name: MethodAgentsSaveDefinition, Direction: "plane", Notification: false},
	{Name: MethodAgentsReadDefinition, Direction: "plane", Notification: false},
	{Name: MethodAgentsDelete, Direction: "plane", Notification: false},
	{Name: MethodAgentsSetWake, Direction: "plane", Notification: false},
	{Name: MethodAgentsGetSchedule, Direction: "plane", Notification: false},
	{Name: MethodAgentsSetSchedule, Direction: "plane", Notification: false},
	{Name: MethodModelsList, Direction: "plane", Notification: false},
	{Name: MethodUsageRead, Direction: "plane", Notification: false},
	{Name: MethodToolsCheck, Direction: "plane", Notification: false},
	{Name: MethodToolsUpdate, Direction: "plane", Notification: false},
	{Name: MethodShapesList, Direction: "plane", Notification: false},
	{Name: MethodHostMetricsHistory, Direction: "plane", Notification: false},
}

// Reserved lists the reserved method names.
var Reserved = []string{
	MethodHostUpdate,
}
