package peer

import "github.com/andyjmorgan/outpost/internal/host/wire"

// methodScope is the scope a client key needs for each routed method. A method missing from
// this table needs ScopeAdmin, and TestEveryMethodHasAScope fails until it is listed.
var methodScope = map[string]string{
	wire.MethodClaudeSessionsList:     ScopeView,
	wire.MethodClaudeSessionsGet:      ScopeView,
	wire.MethodClaudeSessionsHostList: ScopeView,
	wire.MethodClaudeSessionsHistory:  ScopeView,
	wire.MethodProcessList:            ScopeView,
	wire.MethodTmuxList:               ScopeView,
	wire.MethodFilesList:              ScopeView,
	wire.MethodFilesStat:              ScopeView,
	wire.MethodFilesRead:              ScopeView,
	wire.MethodFilesRealpath:          ScopeView,
	wire.MethodFilesPull:              ScopeView,
	wire.MethodGitInfo:                ScopeView,
	wire.MethodGitStatus:              ScopeView,
	wire.MethodGitDiff:                ScopeView,
	wire.MethodGitRevs:                ScopeView,
	wire.MethodGitBranches:            ScopeView,
	wire.MethodHostMetricsSubscribe:   ScopeView,
	wire.MethodHostMetricsUnsubscribe: ScopeView,
	wire.MethodHostMetricsSnapshot:    ScopeView,

	// The session contract (docs/contract.md, section 5).
	"sessions.watch":           ScopeView,
	wire.MethodSessionsFolders: ScopeView,
	"shapes.list":              ScopeView,
	"tools.check":              ScopeView,
	"host.metrics.history":     ScopeView,
	// tools.update installs a new version of a CLI: it changes the machine's software, which
	// is the owner's call alone.
	"tools.update":          ScopeAdmin,
	"agents.getSchedule":    ScopeSteer,
	"agents.setSchedule":    ScopeSteer,
	"agents.setWake":        ScopeSteer,
	"agents.create":         ScopeSteer,
	"agents.saveProfile":    ScopeAdmin,
	"agents.delete":         ScopeAdmin,
	"agents.saveDefinition": ScopeAdmin,
	"agents.readDefinition": ScopeAdmin,
	"session.subscribe":     ScopeView,
	"session.page":          ScopeView,
	"session.recent":        ScopeView,
	"session.read":          ScopeSteer,
	// Raw CLI traffic can include private agent instructions and tool credentials.
	"session.debug":   ScopeAdmin,
	"session.inspect": ScopeView,
	// Signing a session's tool server in acts on the machine: its CLI keeps the credential.
	"session.mcpSignIn":     ScopeSteer,
	"session.mcpReconnect":  ScopeSteer,
	"session.worktreeDraft": ScopeView,
	"subscription.cancel":   ScopeView,
	"command":               ScopeSteer,

	// Models and usage limits (internal/host/catalog).
	"models.list": ScopeView,
	"usage.read":  ScopeView,

	wire.MethodClaudeSessionsUpdate: ScopeSteer,
	wire.MethodClaudeSessionsImport: ScopeSteer,
	wire.MethodClaudeSessionsRemove: ScopeSteer,
	wire.MethodCodexStep:            ScopeSteer,
	wire.MethodHttpLoopbackGet:      ScopeSteer,

	wire.MethodFilesWrite:        ScopeFiles,
	wire.MethodFilesMkdir:        ScopeFiles,
	wire.MethodFilesRemove:       ScopeFiles,
	wire.MethodFilesPush:         ScopeFiles,
	wire.MethodFilesPushDone:     ScopeFiles,
	wire.MethodGitWorktreeCreate: ScopeFiles,
	wire.MethodGitWorktreeRemove: ScopeFiles,

	wire.MethodProcessSpawn: ScopeTerminal,
	wire.MethodTerminalOpen: ScopeTerminal,
	// The raw CLIs: claude.spawn takes a permission-bypass flag and a caller's environment, and
	// codex.attach takes environment overrides and relays raw app-server traffic. Either runs
	// what the caller likes, which is what a terminal does.
	wire.MethodClaudeSpawn: ScopeTerminal,
	wire.MethodCodexAttach: ScopeTerminal,
	wire.MethodCodexDetach: ScopeTerminal,
	// The process methods find a process by id alone, whoever opened it. Every kind of process
	// (process.spawn, terminal.open, claude.spawn) is opened under terminal, so reaching one
	// needs terminal too: otherwise steer could take over a shell someone else opened. A kind
	// opened under a lower scope would have to be checked per process here.
	wire.MethodProcessStdin:      ScopeTerminal,
	wire.MethodProcessStdinClose: ScopeTerminal,
	wire.MethodProcessResize:     ScopeTerminal,
	wire.MethodProcessKill:       ScopeTerminal,
	wire.MethodProcessReattach:   ScopeTerminal,
}

// ScopeFor is the scope method needs.
func ScopeFor(method string) string {
	if s, ok := methodScope[method]; ok {
		return s
	}
	return ScopeAdmin
}

// Listed reports whether method has an explicit scope.
func Listed(method string) bool {
	_, ok := methodScope[method]
	return ok
}
