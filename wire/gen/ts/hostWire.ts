export interface HostHelloParams {
    agentVersion: string;
    /**
     * GOARCH: amd64, arm64
     */
    arch: string;
    /**
     * Feature flags (host.metrics, session.inspect.ifRunning) and method names: every routed method, the channel's own host.info, auth.token, grants.list and mcp.set, and stream.*.
     */
    capabilities: string[];
    claude?:      ToolVersion;
    codex?:       ToolVersion;
    /**
     * uuid v4 minted at enrolment
     */
    deviceId: string;
    home:     string;
    hostname: string;
    /**
     * uuid of this agent run; a new one means processes from an earlier run are gone
     */
    instanceId: string;
    /**
     * GOOS: linux, darwin
     */
    os: string;
    /**
     * Wire protocol version (1).
     */
    protocol:  number;
    python?:   ToolVersion;
    startedAt: string;
    user:      string;
}

export interface ToolVersion {
    version: string;
}

export interface HostPingParams {
    at: string;
}

export interface HostPingResult {
    at: string;
}

export interface HostAuthParams {
    /**
     * A fresh access token. Never logged.
     */
    token: string;
}

export interface HostAuthResult {
    ok: boolean;
}

export interface StreamDataParams {
    channel: number;
    /**
     * At most 65536 raw bytes.
     */
    data:   string;
    offset: number;
}

export interface StreamEOFParams {
    channel: number;
    offset:  number;
}

export interface StreamErrorParams {
    channel: number;
    /**
     * One of the error codes, when one applies.
     */
    code?:   number;
    message: string;
}

export interface StreamACKParams {
    channel: number;
    offset:  number;
}

export interface ProcessSpawnParams {
    allowOutsideHome?: boolean;
    argv:              [string, ...string[]];
    /**
     * Default: the home directory.
     */
    cwd?: string;
    /**
     * Over the login environment; null removes a name.
     */
    env?: { [key: string]: null | string };
    /**
     * Minted by the control plane; unique among the agent's processes.
     */
    id:   string;
    pty?: PtySize;
    /**
     * Open a stdin channel (default false: stdin is /dev/null). A pty always has input.
     */
    stdin?: boolean;
}

export interface PtySize {
    cols: number;
    rows: number;
    /**
     * TERM for the child (default xterm-256color).
     */
    term?: string;
}

export interface ProcessSpawnResult {
    channels: ProcessChannels;
    id:       string;
    pid:      number;
}

/**
 * Channel ids of a process on this connection: stdout and stderr (agent to plane), stdin
 * (plane to agent), or one bidirectional tty for a pty.
 */
export interface ProcessChannels {
    stderr?: number;
    stdin?:  number;
    stdout?: number;
    tty?:    number;
}

export interface ProcessRef {
    id: string;
}

export interface OkResult {
    ok: boolean;
}

export interface ProcessStdinParams {
    data: string;
    /**
     * Close stdin after writing.
     */
    eof?:    boolean;
    id:      string;
    offset?: number;
}

export interface ProcessStdinResult {
    /**
     * Bytes written (a resend skips what already landed).
     */
    applied: number;
    offset:  number;
}

export interface ProcessResizeParams {
    cols: number;
    id:   string;
    rows: number;
}

export interface ProcessKillParams {
    id: string;
    /**
     * TERM (default), KILL, INT, HUP, QUIT, USR1, USR2, with or without SIG, or a number.
     */
    signal?: string;
}

export interface ProcessReattachParams {
    id:       string;
    offsets?: ProcessOffsets;
}

/**
 * Byte offsets per stream. In a reattach request: where to replay from. In answers: where
 * each stream stands.
 */
export interface ProcessOffsets {
    stderr?: number;
    stdin?:  number;
    stdout?: number;
    tty?:    number;
}

export interface ProcessReattachResult {
    channels:  ProcessChannels;
    exitCode?: number;
    id:        string;
    offsets:   ProcessOffsets;
    pid:       number;
    running:   boolean;
}

export interface ProcessListResult {
    processes: ProcessInfo[];
}

export interface ProcessInfo {
    argv: string[];
    /**
     * Its channels are open on the current connection.
     */
    attached: boolean;
    /**
     * argv[0]
     */
    command:   string;
    cwd:       string;
    exitCode?: number;
    exitedAt?: string;
    id:        string;
    /**
     * process, terminal or claude
     */
    kind:      string;
    offsets:   ProcessOffsets;
    pid:       number;
    pty:       boolean;
    running:   boolean;
    startedAt: string;
}

export interface ProcessExitedParams {
    /**
     * -1 when a signal ended it.
     */
    exitCode: number;
    id:       string;
    offsets:  ProcessOffsets;
    pid:      number;
    signal?:  string;
}

export interface TerminalOpenParams {
    allowOutsideHome?: boolean;
    cols:              number;
    /**
     * Run this argv on the pty instead of the login shell (argv[0] looked up on the login
     * PATH); shell is then ignored. Used for tmux attach.
     */
    command?: [string, ...string[]];
    /**
     * Default: the home directory.
     */
    cwd?: string;
    env?: { [key: string]: null | string };
    /**
     * Default: minted by the agent (term-<uuid>).
     */
    id?:  string;
    rows: number;
    /**
     * Default: $SHELL, else /bin/sh. Run as a login shell.
     */
    shell?: string;
}

export interface TerminalOpenResult {
    channel: number;
    id:      string;
    pid:     number;
}

export interface TmuxListParams {
    /**
     * A named server socket (tmux -L). Default: the user's default server.
     */
    socket?: string;
}

export interface TmuxListResult {
    /**
     * tmux is on the login PATH.
     */
    installed: boolean;
    sessions:  TmuxSession[];
}

export interface TmuxSession {
    /**
     * Its last activity.
     */
    activity: string;
    /**
     * Clients attached to it now.
     */
    attached: number;
    created?: string;
    name:     string;
    windows:  number;
}

export interface FilesPathParams {
    allowOutsideHome?: boolean;
    /**
     * Absolute, or relative to the home directory; ~ expands.
     */
    path: string;
}

export interface FilesListParams {
    allowOutsideHome?: boolean;
    /**
     * Default true.
     */
    includeDotNames?: boolean;
    path:             string;
}

export interface FilesListResult {
    entries: FileEntry[];
    path:    string;
}

export interface FileEntry {
    isDir:     boolean;
    isSymlink: boolean;
    mtime:     string;
    name:      string;
    path:      string;
    size:      number;
}

export interface FilesStatResult {
    exists: boolean;
    isDir:  boolean;
    /**
     * ls style, e.g. -rw-r--r--
     */
    mode:   string;
    mtime?: string;
    path:   string;
    size:   number;
}

export interface FilesReadParams {
    allowOutsideHome?: boolean;
    /**
     * utf8 (default; invalid sequences replaced) or base64.
     */
    encoding?: string;
    /**
     * Default 1 MiB, at most 8 MiB.
     */
    maxBytes?: number;
    path:      string;
}

export interface FilesReadResult {
    content:   string;
    encoding:  string;
    exists:    boolean;
    path:      string;
    size:      number;
    truncated: boolean;
}

export interface FilesWriteParams {
    allowOutsideHome?: boolean;
    data:              string;
    /**
     * Create missing parent directories.
     */
    mkdirs?: boolean;
    /**
     * Permission bits, e.g. 420 (0644). Default 0644 for a new file, else the existing file's.
     */
    mode?: number;
    path:  string;
}

export interface FilesWriteResult {
    path:    string;
    sha256:  string;
    written: number;
}

export interface FilesMkdirParams {
    allowOutsideHome?: boolean;
    /**
     * Default 0755 (493).
     */
    mode?: number;
    /**
     * Default true.
     */
    parents?: boolean;
    path:     string;
}

export interface FilesMkdirResult {
    created: boolean;
    path:    string;
}

export interface FilesRemoveParams {
    allowOutsideHome?: boolean;
    path:              string;
    recursive?:        boolean;
}

export interface FilesRemoveResult {
    existed: boolean;
    path:    string;
}

export interface FilesRealpathResult {
    exists: boolean;
    path:   string;
}

export interface FilesPullParams {
    allowOutsideHome?: boolean;
    path:              string;
}

export interface FilesPullResult {
    channel: number;
    path:    string;
    sha256:  string;
    size:    number;
}

export interface FilesPushParams {
    allowOutsideHome?: boolean;
    mkdirs?:           boolean;
    mode?:             number;
    path:              string;
    /**
     * Lower-case hex.
     */
    sha256: string;
    size:   number;
}

export interface FilesPushResult {
    channel: number;
    path:    string;
}

export interface FilesPushDoneParams {
    channel: number;
    error?:  WireError;
    ok:      boolean;
    path:    string;
    sha256:  string;
    written: number;
}

export interface WireError {
    code:    number;
    message: string;
}

export interface GitPathParams {
    allowOutsideHome?: boolean;
    path:              string;
}

export interface GitCwdParams {
    allowOutsideHome?: boolean;
    cwd:               string;
}

export interface GitInfoResult {
    branch?:        string;
    defaultBranch?: string;
    isRepo:         boolean;
    /**
     * The main checkout of the repository.
     */
    mainWorktree?: string;
    repo?:         string;
    /**
     * owner/name from the origin remote
     */
    repoSlug?: string;
    root?:     string;
    /**
     * The linked worktree containing path (null in the main checkout).
     */
    worktree?: null | string;
}

export interface GitStatusResult {
    branch?: string;
    clean?:  boolean;
    files?:  GitFile[];
    isRepo:  boolean;
    root?:   string;
    /**
     * git status --porcelain text
     */
    status?: string;
}

export interface GitFile {
    /**
     * Porcelain X
     */
    index:    string;
    oldPath?: string;
    path:     string;
    /**
     * Porcelain Y
     */
    worktree: string;
}

export interface GitDiffParams {
    allowOutsideHome?: boolean;
    /**
     * The revision to diff from (a SHA, a ref, or A...B); never starts with '-'.
     */
    base?: string;
    cwd:   string;
    /**
     * The revision to diff to; alone, that commit against its parent.
     */
    head?:     string;
    maxBytes?: number;
    /**
     * One file, relative to the repository root or absolute.
     */
    path?: string;
    /**
     * Also return files: per-file added and deleted line counts.
     */
    stat?: boolean;
}

export interface GitDiffResult {
    /**
     * The base actually diffed from (a commit's parent, or the empty tree), when head was given.
     */
    base?: string;
    diff?: string;
    /**
     * With stat: one entry per file, never truncated.
     */
    files?:     GitDiffStat[];
    isRepo:     boolean;
    root?:      string;
    truncated?: boolean;
}

export interface GitDiffStat {
    additions: number;
    binary?:   boolean;
    deletions: number;
    /**
     * A renamed or copied file's previous path.
     */
    oldPath?: string;
    path:     string;
}

export interface GitRevsParams {
    allowOutsideHome?: boolean;
    cwd:               string;
    /**
     * Extra revisions to resolve (each never starts with '-').
     */
    refs?: string[];
}

export interface GitRevsResult {
    /**
     * The current branch (absent when detached).
     */
    branch?: string;
    /**
     * origin/HEAD's branch, else main or master when one exists.
     */
    defaultBranch?: string;
    /**
     * HEAD's SHA (null before the first commit).
     */
    head?:  null | string;
    isRepo: boolean;
    /**
     * The merge-base of HEAD and the default branch (its remote-tracking ref when there is one).
     */
    mergeBase?: null | string;
    refs?:      GitRev[];
    root?:      string;
    /**
     * @{u}'s SHA (null without an upstream).
     */
    upstream?: null | string;
    /**
     * The upstream's name, e.g. origin/main.
     */
    upstreamRef?: string;
}

export interface GitRev {
    ref: string;
    sha: null | string;
}

export interface GitBranchesResult {
    branches: string[];
    current?: string;
    isRepo:   boolean;
    publishedMain?: string;
}

export interface GitWorktreeCreateParams {
    allowOutsideHome?: boolean;
    branch:            string;
    path:              string;
    repo:              string;
    /**
     * A local revision (default HEAD), or "published main" to fetch its upstream.
     */
    source?:    string;
    timeoutMs?: number;
}

export interface GitWorktreeRemoveParams {
    allowOutsideHome?: boolean;
    force?:            boolean;
    path:              string;
    /**
     * Default: the worktree itself.
     */
    repo?: string;
}

export interface GitWorktreeResult {
    branch?:       string;
    error?:        string;
    fetchFailed?:  boolean;
    path?:         string;
    sourceBranch?: string;
    success:       boolean;
}

export interface CodexAttachParams {
    allowOutsideHome?: boolean;
    /**
     * Working directory of the exec (default: home).
     */
    cwd?: string;
    /**
     * shared (default: Codex Desktop's per-host daemon, shared with every client) or process (a
     * private app-server that ends with the channel).
     */
    daemon?: string;
    env?:    { [key: string]: null | string };
    /**
     * Echoed in this attach's codex.step notifications, which come before the answer.
     */
    id?: string;
}

export interface CodexAttachResult {
    channel: number;
    daemon:  string;
    /**
     * The proxy's (shared) or the app-server's (process) pid.
     */
    pid: number;
    /**
     * codex --version on the host.
     */
    version: string;
}

export interface CodexDetachParams {
    channel: number;
}

export interface CodexStepParams {
    channel?: number;
    daemon?:  string;
    detail:   string;
    id?:      string;
    /**
     * probe, version, boot, connect, ready
     */
    step: string;
}

export interface ClaudeSpawnParams {
    allowOutsideHome?: boolean;
    cwd:               string;
    /**
     * Start the CLI with --dangerously-skip-permissions, without which it refuses to switch a
     * running session to bypassPermissions. Absent: true exactly when permissionMode is
     * bypassPermissions.
     */
    dangerouslySkipPermissions?: boolean;
    env?:                        { [key: string]: null | string };
    gateway?:                    ClaudeGateway;
    /**
     * --include-partial-messages (token streaming as stream_event messages). Default false.
     */
    includePartialMessages?: boolean;
    model?:                  string;
    name?:                   string;
    owner?:                  ClaudeOwner;
    permissionMode?:         string;
    /**
     * Default claude-<sessionId>-<random>.
     */
    processId?: string;
    /**
     * --resume <sessionId> instead of --session-id <sessionId>.
     */
    resume?: boolean;
    /**
     * Required to resume; minted (uuid) for a new session when absent.
     */
    sessionId?: string;
}

/**
 * Route the CLI through a gateway: ANTHROPIC_BASE_URL=baseUrl and
 * ANTHROPIC_CUSTOM_HEADERS='<identityHeader>: <identityValue>'. Never logged.
 */
export interface ClaudeGateway {
    baseUrl:        string;
    identityHeader: string;
    identityValue:  string;
}

/**
 * The platform user who started or imported a session.
 */
export interface ClaudeOwner {
    id?:   string;
    name?: string;
    [property: string]: unknown;
}

export interface ClaudeSpawnResult {
    channels: ProcessChannels;
    /**
     * Whether the CLI was started with --dangerously-skip-permissions.
     */
    dangerouslySkipPermissions: boolean;
    pid:                        number;
    processId:                  string;
    /**
     * The CLI was started with --resume. False for a new session, and for resume: true when the
     * session has no transcript yet (it never ran a turn; Claude Code writes the transcript on
     * the first user message), which starts with --session-id instead.
     */
    resumed:   boolean;
    sessionId: string;
}

export interface SessionsFoldersParams {
    /**
     * Most folders to return; 0 or absent for 10, at most 50.
     */
    limit?: number;
}

export interface SessionsFoldersResult {
    folders: FolderUse[];
}

/**
 * A folder sessions have worked in, and when one last did.
 */
export interface FolderUse {
    lastUsed: string;
    /**
     * Absolute path; a repository's main folder for a session in a worktree of its own.
     */
    path: string;
}

export interface ClaudeSessionsResult {
    sessions: ClaudeSession[];
}

/**
 * A registry record (docs/claude-workspaces.md Thread, without open). status: busy (a child
 * of this agent runs it), idle (one ran in this agent's lifetime), notLoaded.
 */
export interface ClaudeSession {
    createdAt?: string;
    cwd?:       string;
    /**
     * The last spawn of this session passed --dangerously-skip-permissions.
     */
    dangerouslySkipPermissions?: boolean;
    /**
     * ~/.claude/projects/<slug>/<id>.jsonl exists (the session has run at least one turn and
     * can be resumed).
     */
    hasTranscript?: boolean;
    imported?:      boolean;
    lastOffset:     number;
    model?:         string;
    /**
     * The name given at spawn or by claude.sessions.update; else the transcript's title (latest
     * custom-title, then latest ai-title, then summary), else its first real prompt.
     */
    name?:           string;
    owner?:          ClaudeOwner;
    permissionMode?: string;
    pid?:            number;
    processId?:      string;
    sessionId:       string;
    status:          string;
    updatedAt?:      string;
}

export interface ClaudeSessionRef {
    sessionId: string;
}

export interface ClaudeSessionResult {
    session: ClaudeSession;
}

export interface ClaudeSessionUpdateParams {
    cwd?:            null | string;
    lastOffset?:     number;
    model?:          null | string;
    name?:           null | string;
    permissionMode?: null | string;
    sessionId:       string;
}

export interface ClaudeHostListParams {
    /**
     * Transcripts looked at, newest first (default 200).
     */
    limit?: number;
}

export interface ClaudeHostListResult {
    sessions: ClaudeHostSession[];
}

export interface ClaudeHostSession {
    cwd?:       string;
    gitBranch?: string;
    importable: boolean;
    live:       boolean;
    ours:       boolean;
    pid?:       number;
    /**
     * The first user prompt that does not start with '<'.
     */
    preview?:  string;
    sessionId: string;
    status:    string;
    /**
     * The transcript's title: the latest custom-title (/rename), else the latest ai-title, else
     * the latest summary line.
     */
    summary?:   string;
    updatedAt?: string;
    version?:   string;
}

export interface ClaudeImportParams {
    owner?:    ClaudeOwner;
    sessionId: string;
}

export interface ClaudeHistoryParams {
    /**
     * A message's uuid: the page is the limit messages just before it in the session's history.
     * Absent or empty: the newest messages. 404 when no message has it.
     */
    before?: string;
    /**
     * Default 200, at most 1000.
     */
    limit?:    number;
    sessionId: string;
}

export interface ClaudeHistoryResult {
    messages:  ClaudeHistoryMessage[];
    sessionId: string;
    /**
     * Messages older than the first one returned exist (left out by limit or by the 1 MiB
     * budget): before = that message's uuid reads the page before.
     */
    truncated: boolean;
}

export interface ClaudeHistoryMessage {
    at?: string;
    /**
     * The transcript's string, or its content blocks in the API's shape: text, thinking (no
     * signature), tool_use {id, name, input}, tool_result {tool_use_id, content, is_error}.
     */
    content: unknown;
    model?:  string;
    /**
     * A sub-agent's message: the Agent (Task) tool_use id that spawned it, from
     * <session>/subagents/agent-<id>.meta.json.
     */
    parentToolUseId?: string;
    /**
     * The message's index in the session's whole history (its transcript's messages and its
     * sub-agents', merged by time), 0 for the oldest: the same on every call while the
     * transcripts only grow, whatever limit and before.
     */
    position: number;
    /**
     * user or assistant
     */
    role: string;
    /**
     * The transcript line's uuid; for a line without one, a stand-in derived from its file and
     * byte offset, the same on every call. Usable as before.
     */
    uuid: string;
}

export interface ClaudeRemoveParams {
    /**
     * Also delete the transcript on the host (default false).
     */
    deleteTranscript?: boolean;
    sessionId:         string;
}

export interface ClaudeRemoveResult {
    /**
     * A registry entry was dropped.
     */
    removed:           boolean;
    transcriptDeleted: boolean;
}

export interface HostMetricsSubscribeParams {
    /**
     * Default 5; below 1 is raised to 1, above 3600 lowered to 3600.
     */
    intervalSeconds?: number;
}

export interface HostMetricsSubscribeResult {
    /**
     * The interval in effect.
     */
    intervalSeconds: number;
    subscriptionId:  string;
}

export interface HostOpenURLParams {
    at: string;
    /**
     * uuid the agent minted for this link
     */
    id: string;
    /**
     * The redirect_uri's host when it is loopback (localhost, 127.0.0.1, ::1).
     */
    redirectHost?: string;
    redirectPath?: string;
    redirectPort?: number;
    /**
     * The spawned process the opener descends from, from the agent's own records
     * (kernel-verified caller and the spawn's token, never the caller's word):
     * claude:<sessionId>, codex, terminal:<processId> or process:<processId>.
     */
    sessionHint?: string;
    /**
     * BROWSER or xdg-open
     */
    source: string;
    /**
     * The URL as the process passed it (http or https).
     */
    url: string;
}

export interface HTTPLoopbackGetParams {
    /**
     * Starts with /; no scheme, host or fragment. Holds a one-time code: never logged.
     */
    pathAndQuery: string;
    port:         number;
}

export interface HTTPLoopbackGetResult {
    /**
     * 127.0.0.1 or ::1, whichever answered.
     */
    address: string;
    /**
     * The first 512 bytes of the body as text.
     */
    body:   string;
    status: number;
}

export interface HostMetricsUnsubscribeParams {
    subscriptionId: string;
}

export interface HostMetrics {
    at:    string;
    cpu:   HostMetricsCPU;
    disks: HostMetricsDisk[];
    /**
     * 1, 5 and 15 minute load averages.
     */
    load:      number[];
    memory:    HostMetricsMemory;
    net:       HostMetricsNet[];
    processes: number;
    /**
     * The top 10 by cpu, then the top 10 by mem not already listed.
     */
    top:           HostMetricsProcess[];
    uptimeSeconds: number;
}

/**
 * Percentages of CPU time since the previous sample (0 to 100, all cores together); cores
 * is each core's idle percentage.
 */
export interface HostMetricsCPU {
    cores:  number[];
    idle:   number;
    iowait: number;
    system: number;
    user:   number;
}

/**
 * One mounted filesystem (pseudo, read-only image and zero-size filesystems left out).
 * Bytes.
 */
export interface HostMetricsDisk {
    fs:    string;
    mount: string;
    total: number;
    used:  number;
}

/**
 * Bytes.
 */
export interface HostMetricsMemory {
    buffers:   number;
    cached:    number;
    free:      number;
    swapTotal: number;
    swapUsed:  number;
    total:     number;
    used:      number;
}

/**
 * Cumulative bytes since boot for one interface (loopback left out).
 */
export interface HostMetricsNet {
    iface:   string;
    rxBytes: number;
    txBytes: number;
}

/**
 * cpu: percent of one core since the previous sample (lifetime average on the first); mem:
 * percent of total memory; rss: resident bytes.
 */
export interface HostMetricsProcess {
    cpu:  number;
    mem:  number;
    name: string;
    pid:  number;
    rss:  number;
    user: string;
}
