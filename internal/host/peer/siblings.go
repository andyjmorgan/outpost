package peer

import (
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// What another of the owner's machines may do here (CHECK 2) is set by its level, one per
// machine, in the console: view or steer. Each level is a fixed synthetic caller (so handlers
// that decide by Caller.Scopes decide the same way for it) and an allowlist of methods and
// session command kinds. Anything not listed is refused, and
// TestEveryMethodAndCommandHasASiblingClass fails until a new method or command kind is placed.

// SiblingView: list and read sessions, folders and status. Never login links
// (session.subscribe, session.page), files, git or processes.
var SiblingView = set(
	wire.MethodSessionsWatch, wire.MethodSessionsFolders, wire.MethodSessionRecent, wire.MethodSessionInspect,
	wire.MethodSubscriptionCancel, wire.MethodClaudeSessionsList, wire.MethodClaudeSessionsGet,
	wire.MethodClaudeSessionsHostList, wire.MethodHostMetricsSubscribe, wire.MethodHostMetricsUnsubscribe,
	wire.MethodHostMetricsSnapshot, wire.MethodHostMetricsHistory, wire.MethodModelsList, wire.MethodUsageRead,
	wire.MethodToolsCheck, wire.MethodShapesList, wire.MethodHostInfo,
	wire.MethodQuestionsList, wire.MethodQuestionsRead,
)

// SiblingSteer adds starting, sending to, answering and stopping sessions (including full-access
// ones: an accepted risk) and the agent tools.
var SiblingSteer = set(
	wire.MethodCommand, wire.MethodSessionsImportable, wire.MethodSessionRead, wire.MethodSessionCommands, wire.MethodSessionWorktreeDraft,
	wire.MethodClaudeSessionsHistory, wire.MethodClaudeSessionsAgentHistory,
	wire.MethodAgentsListSchedules, wire.MethodAgentsCreateSchedule, wire.MethodAgentsUpdateSchedule, wire.MethodAgentsDeleteSchedule, wire.MethodAgentsListScheduleRuns, wire.MethodAgentsGetScheduleRun, wire.MethodAgentsCancelScheduleRun, wire.MethodAgentsListWakes,
	wire.MethodAgentsGetSchedule, wire.MethodAgentsSetSchedule, wire.MethodAgentsSetWake, wire.MethodAgentsCreate,
	wire.MethodAgentsSaveProfile, wire.MethodAgentsReadDefinition,
)

// SiblingTerminal is the rest of what steer may reach: terminals, processes, files and git. It
// was a third level once; steering already starts full-access sessions, which is as much.
var SiblingTerminal = set(
	wire.MethodSessionSubscribe, wire.MethodSessionPage, wire.MethodSessionTaskOutput, wire.MethodSessionMcpSignIn, wire.MethodSessionMcpReconnect, wire.MethodSessionMcpAppView, wire.MethodSessionMcpAppCall,
	wire.MethodClaudeSessionsUpdate, wire.MethodClaudeSessionsImport, wire.MethodClaudeSessionsRemove,
	wire.MethodHttpLoopbackGet,
	wire.MethodFilesList, wire.MethodFilesStat, wire.MethodFilesRead, wire.MethodFilesRealpath, wire.MethodFilesPull,
	wire.MethodFilesWrite, wire.MethodFilesMkdir, wire.MethodFilesRemove, wire.MethodFilesRename, wire.MethodFilesPush,
	wire.MethodGitInfo, wire.MethodGitStatus, wire.MethodGitDiff, wire.MethodGitRevs, wire.MethodGitBranches,
	wire.MethodGitWorktreeCreate, wire.MethodGitWorktreeRemove,
	wire.MethodProcessList, wire.MethodTmuxList, wire.MethodProcessSpawn, wire.MethodTerminalOpen,
	wire.MethodProcessStdin, wire.MethodProcessStdinClose, wire.MethodProcessResize, wire.MethodProcessKill,
	wire.MethodProcessReattach, wire.MethodClaudeSpawn, wire.MethodCodexAttach, wire.MethodCodexDetach,
)

// SiblingNever is never reachable from another machine: the account's and the machine's own
// settings (admin), and the control plane's socket methods.
var SiblingNever = set(
	wire.MethodAgentsBackup, wire.MethodAgentsRestore, wire.MethodAgentsFinishMove, wire.MethodAgentsApplyTimers, wire.MethodAgentsPendingTimers,
	wire.MethodHostUpdate,
	wire.MethodToolsUpdate, wire.MethodToolsAutoUpdateSet, wire.MethodAgentsDelete, wire.MethodAgentsSaveDefinition, wire.MethodAgentsSetFavorite, wire.MethodSessionDebug,
	wire.MethodGrantsList, wire.MethodMcpSet, wire.MethodMachinesSet, wire.MethodAuthToken,
	wire.MethodTidyGet, wire.MethodTidySet,
	wire.MethodInboxWatch, wire.MethodInboxMarkSession, wire.MethodInboxUpdateNote,
	// A question is filed and withdrawn only by the agent that asks, on its own machine.
	wire.MethodQuestionsAsk, wire.MethodQuestionsWithdraw,
)

// Session command kinds (wire.MethodCommand's op).
var (
	// SiblingViewCommands reach the machine from one at view: answering or dropping a question.
	// The machine then refuses every caller but the agent the person handed that one question
	// to (session.questionDecider), so the hand-over is the grant and nothing else is.
	SiblingViewCommands  = set("question.answer", "question.drop")
	SiblingSteerCommands = set(
		"session.start", "turn.send", "message.send_now", "message.remove", "turn.interrupt", "request.answer",
		"subagent.send", "subagent.stop", "task.stop", "session.configure", "session.fork", "session.import", "session.rename",
		"session.reload", "worktree.cancel", "worktree.retry", "session.remind",
		// Putting a handed-over question aside is still steering: the hand-over grants only
		// deciding it.
		"question.snooze",
	)
	SiblingTerminalCommands = set("session.archive", "session.delete")
	// SiblingNeverCommands are refused from another machine at any level: only the person's
	// own apps hand a question to an agent.
	SiblingNeverCommands = set("question.delegate")
)

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, i := range items {
		m[i] = true
	}
	return m
}

// machineLevel is level as this machine keeps it: view or steer, or "" for one it does not
// know. Terminal is the old name for what steer now is, still sent by an older relay or browser.
func machineLevel(level string) string {
	switch level {
	case string(wire.MachineLevelView):
		return string(wire.MachineLevelView)
	case string(wire.MachineLevelSteer), string(wire.MachineLevelTerminal):
		return string(wire.MachineLevelSteer)
	}
	return ""
}

// levelRank orders the levels.
func levelRank(level string) int {
	switch machineLevel(level) {
	case string(wire.MachineLevelView):
		return 1
	case string(wire.MachineLevelSteer):
		return 2
	}
	return 0
}

// SiblingMethodLevel is the lowest level that may call method, or "" when none may.
func SiblingMethodLevel(method string) string {
	switch {
	case SiblingView[method]:
		return string(wire.MachineLevelView)
	case SiblingSteer[method], SiblingTerminal[method]:
		return string(wire.MachineLevelSteer)
	}
	return ""
}

// SiblingCommandLevel is the lowest level that may send a session command of kind op.
func SiblingCommandLevel(op string) string {
	if SiblingViewCommands[op] {
		return string(wire.MachineLevelView)
	}
	if SiblingSteerCommands[op] || SiblingTerminalCommands[op] {
		return string(wire.MachineLevelSteer)
	}
	return ""
}

// SiblingAllows reports whether a machine at level may call method (with command kind op).
func SiblingAllows(level, method, op string) bool {
	need := SiblingMethodLevel(method)
	if method == wire.MethodCommand {
		need = SiblingCommandLevel(op)
	}
	return need != "" && levelRank(level) >= levelRank(need)
}

// SiblingCaller is the synthetic caller for a machine at level: handlers that look at
// Caller.Scopes decide by it. Steering is as much as a shell, so it carries every scope but
// admin.
func SiblingCaller(device, level string) rpc.Caller {
	var scopes []string
	switch levelRank(level) {
	case 1:
		scopes = []string{ScopeView}
	case 2:
		scopes = []string{ScopeView, ScopeSteer, ScopeFiles, ScopeTerminal}
	}
	return rpc.Caller{ClientID: rpc.CallerSibling + ":" + device, Scopes: scopes, Kind: rpc.CallerSibling, Device: device}
}
