package peer

import "github.com/andyjmorgan/outpost/internal/host/wire"

// methodScope is the scope a client key needs for each routed method. A method missing from
// this table needs ScopeAdmin, and TestEveryMethodHasAScope fails until it is listed.
var methodScope = map[string]string{
	wire.MethodClaudeSessionsList:         ScopeView,
	wire.MethodClaudeSessionsGet:          ScopeView,
	wire.MethodClaudeSessionsHostList:     ScopeView,
	wire.MethodClaudeSessionsHistory:      ScopeView,
	wire.MethodClaudeSessionsAgentHistory: ScopeView,
	wire.MethodProcessList:                ScopeView,
	wire.MethodTmuxList:                   ScopeView,
	wire.MethodFilesList:                  ScopeView,
	wire.MethodFilesStat:                  ScopeView,
	wire.MethodFilesRead:                  ScopeView,
	wire.MethodFilesRealpath:              ScopeView,
	wire.MethodFilesPull:                  ScopeView,
	wire.MethodGitInfo:                    ScopeView,
	wire.MethodGitStatus:                  ScopeView,
	wire.MethodGitDiff:                    ScopeView,
	wire.MethodGitRevs:                    ScopeView,
	wire.MethodGitBranches:                ScopeView,
	wire.MethodHostMetricsSubscribe:       ScopeView,
	wire.MethodHostMetricsUnsubscribe:     ScopeView,
	wire.MethodHostMetricsSnapshot:        ScopeView,

	// The session contract (docs/contract.md, section 5).
	wire.MethodSessionsWatch:      ScopeView,
	wire.MethodSessionsFolders:    ScopeView,
	wire.MethodSessionsImportable: ScopeView,
	wire.MethodInboxWatch:         ScopeView,
	wire.MethodInboxMarkSession:   ScopeSteer,
	wire.MethodInboxUpdateNote:    ScopeSteer,
	// Filing and withdrawing are a named agent's own, on this machine: the handler refuses
	// every caller but a session outpost-local attributes (session/questions.go).
	wire.MethodQuestionsAsk:       ScopeSteer,
	wire.MethodQuestionsWithdraw:  ScopeSteer,
	wire.MethodQuestionsList:      ScopeView,
	wire.MethodQuestionsRead:      ScopeView,
	wire.MethodShapesList:         ScopeView,
	wire.MethodToolsCheck:         ScopeView,
	wire.MethodHostMetricsHistory: ScopeView,
	// tools.update installs a new version of a CLI: it changes the machine's software, which
	// is the owner's call alone.
	wire.MethodToolsUpdate:             ScopeAdmin,
	wire.MethodToolsAutoUpdateSet:      ScopeAdmin,
	wire.MethodHostUpdate:              ScopeAdmin,
	wire.MethodAgentsListSchedules:     ScopeSteer,
	wire.MethodAgentsCreateSchedule:    ScopeSteer,
	wire.MethodAgentsUpdateSchedule:    ScopeSteer,
	wire.MethodAgentsDeleteSchedule:    ScopeSteer,
	wire.MethodAgentsListScheduleRuns:  ScopeSteer,
	wire.MethodAgentsGetScheduleRun:    ScopeSteer,
	wire.MethodAgentsCancelScheduleRun: ScopeSteer,
	wire.MethodAgentsListWakes:         ScopeSteer,
	wire.MethodAgentsGetSchedule:       ScopeSteer,
	wire.MethodAgentsSetSchedule:       ScopeSteer,
	wire.MethodAgentsSetWake:           ScopeSteer,
	wire.MethodAgentsCreate:            ScopeSteer,
	wire.MethodAgentsSaveProfile:       ScopeSteer, // without admin, a named agent's standing prompt and name only (agent/definition.go)
	wire.MethodAgentsDelete:            ScopeSteer, // without admin, only at the revision read (agent/definition.go)
	wire.MethodAgentsSaveDefinition:    ScopeAdmin,
	wire.MethodAgentsBackup:            ScopeAdmin,
	wire.MethodAgentsRestore:           ScopeAdmin,
	wire.MethodAgentsFinishMove:        ScopeAdmin,
	wire.MethodAgentsPendingTimers:     ScopeAdmin,
	wire.MethodAgentsApplyTimers:       ScopeAdmin,
	wire.MethodAgentsSetFavorite:       ScopeAdmin,
	// Deleting completed sessions is the owner's setting, applied by their browser.
	wire.MethodTidyGet:              ScopeView,
	wire.MethodTidySet:              ScopeAdmin,
	wire.MethodAgentsReadDefinition: ScopeSteer, // without admin, named agents only
	wire.MethodSessionSubscribe:     ScopeView,
	wire.MethodSessionPage:          ScopeView,
	wire.MethodSessionRecent:        ScopeView,
	wire.MethodSessionRead:          ScopeSteer,
	// Raw CLI traffic can include private agent instructions and tool credentials.
	wire.MethodSessionDebug:   ScopeAdmin,
	wire.MethodSessionInspect: ScopeView,
	// A background command's output, as session.subscribe gives a command card's.
	wire.MethodSessionTaskOutput: ScopeView,
	wire.MethodSessionCommands:   ScopeSteer,
	// Signing a session's tool server in acts on the machine: its CLI keeps the credential.
	wire.MethodSessionMcpSignIn:    ScopeSteer,
	wire.MethodSessionMcpReconnect: ScopeSteer,
	// A tool's view is read like the rest of the conversation. A tool call for a view acts on
	// the machine as the session's own calls do.
	wire.MethodSessionMcpAppView:    ScopeView,
	wire.MethodSessionMcpAppCall:    ScopeSteer,
	wire.MethodSessionWorktreeDraft: ScopeView,
	wire.MethodSubscriptionCancel:   ScopeView,
	wire.MethodCommand:              ScopeSteer,

	// Models and usage limits (internal/host/catalog).
	wire.MethodModelsList: ScopeView,
	wire.MethodUsageRead:  ScopeView,

	wire.MethodClaudeSessionsUpdate: ScopeSteer,
	wire.MethodClaudeSessionsImport: ScopeSteer,
	wire.MethodClaudeSessionsRemove: ScopeSteer,
	wire.MethodHttpLoopbackGet:      ScopeSteer,

	wire.MethodFilesWrite:        ScopeFiles,
	wire.MethodFilesMkdir:        ScopeFiles,
	wire.MethodFilesRemove:       ScopeFiles,
	wire.MethodFilesRename:       ScopeFiles,
	wire.MethodFilesPush:         ScopeFiles,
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
