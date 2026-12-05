package peer

import (
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// What another of the owner's machines may do here (CHECK 2) is set by its level, one per
// machine, in the console: view, steer or terminal. Each level is a fixed synthetic caller (so
// handlers that decide by Caller.Scopes, such as full access on a session start, decide the
// same way for it) and an allowlist of methods and session command kinds, each level holding
// the one below. Anything not listed is refused, and TestEveryMethodAndCommandHasASiblingClass
// fails until a new method or command kind is placed.

// SiblingView: list and read sessions, folders and status. Never login links
// (session.subscribe, session.page), files, git or processes.
var SiblingView = set(
	wire.MethodSessionsWatch, wire.MethodSessionsFolders, wire.MethodSessionRecent, wire.MethodSessionInspect,
	wire.MethodSubscriptionCancel, wire.MethodClaudeSessionsList, wire.MethodClaudeSessionsGet,
	wire.MethodClaudeSessionsHostList, wire.MethodHostMetricsSubscribe, wire.MethodHostMetricsUnsubscribe,
	wire.MethodHostMetricsSnapshot, wire.MethodHostMetricsHistory, wire.MethodModelsList, wire.MethodUsageRead,
	wire.MethodToolsCheck, wire.MethodShapesList, wire.MethodHostInfo,
)

// SiblingSteer adds starting, sending to, answering and stopping sessions (including full-access
// ones: an accepted risk) and the agent tools.
var SiblingSteer = set(
	wire.MethodCommand, wire.MethodSessionRead, wire.MethodSessionCommands, wire.MethodSessionWorktreeDraft,
	wire.MethodClaudeSessionsHistory, wire.MethodClaudeSessionsAgentHistory,
	wire.MethodAgentsGetSchedule, wire.MethodAgentsSetSchedule, wire.MethodAgentsSetWake, wire.MethodAgentsCreate,
	wire.MethodAgentsSaveProfile, wire.MethodAgentsReadDefinition,
)

// SiblingTerminal adds terminals, processes, files and git, and the rest a steer key may reach.
var SiblingTerminal = set(
	wire.MethodSessionSubscribe, wire.MethodSessionPage, wire.MethodSessionMcpSignIn, wire.MethodSessionMcpReconnect,
	wire.MethodClaudeSessionsUpdate, wire.MethodClaudeSessionsImport, wire.MethodClaudeSessionsRemove,
	wire.MethodHttpLoopbackGet,
	wire.MethodFilesList, wire.MethodFilesStat, wire.MethodFilesRead, wire.MethodFilesRealpath, wire.MethodFilesPull,
	wire.MethodFilesWrite, wire.MethodFilesMkdir, wire.MethodFilesRemove, wire.MethodFilesPush,
	wire.MethodGitInfo, wire.MethodGitStatus, wire.MethodGitDiff, wire.MethodGitRevs, wire.MethodGitBranches,
	wire.MethodGitWorktreeCreate, wire.MethodGitWorktreeRemove,
	wire.MethodProcessList, wire.MethodTmuxList, wire.MethodProcessSpawn, wire.MethodTerminalOpen,
	wire.MethodProcessStdin, wire.MethodProcessStdinClose, wire.MethodProcessResize, wire.MethodProcessKill,
	wire.MethodProcessReattach, wire.MethodClaudeSpawn, wire.MethodCodexAttach, wire.MethodCodexDetach,
)

// SiblingNever is never reachable from another machine: the account's and the machine's own
// settings (admin), and the control plane's socket methods.
var SiblingNever = set(
	wire.MethodToolsUpdate, wire.MethodAgentsDelete, wire.MethodAgentsSaveDefinition, wire.MethodAgentsSetFavorite, wire.MethodSessionDebug,
	wire.MethodGrantsList, wire.MethodMcpSet, wire.MethodMachinesSet, wire.MethodAuthToken,
)

// Session command kinds (wire.MethodCommand's op) by level. Command kinds need steer at least.
var (
	SiblingSteerCommands = set(
		"session.start", "turn.send", "message.send_now", "message.remove", "turn.interrupt", "request.answer",
		"subagent.send", "subagent.stop", "task.stop", "session.configure", "session.fork", "session.rename",
		"session.reload", "worktree.cancel", "worktree.retry",
	)
	SiblingTerminalCommands = set("session.archive", "session.delete")
)

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, i := range items {
		m[i] = true
	}
	return m
}

// levelRank orders the levels.
func levelRank(level string) int {
	switch level {
	case string(wire.MachineLevelView):
		return 1
	case string(wire.MachineLevelSteer):
		return 2
	case string(wire.MachineLevelTerminal):
		return 3
	}
	return 0
}

// SiblingMethodLevel is the lowest level that may call method, or "" when none may.
func SiblingMethodLevel(method string) string {
	switch {
	case SiblingView[method]:
		return string(wire.MachineLevelView)
	case SiblingSteer[method]:
		return string(wire.MachineLevelSteer)
	case SiblingTerminal[method]:
		return string(wire.MachineLevelTerminal)
	}
	return ""
}

// SiblingCommandLevel is the lowest level that may send a session command of kind op.
func SiblingCommandLevel(op string) string {
	switch {
	case SiblingSteerCommands[op]:
		return string(wire.MachineLevelSteer)
	case SiblingTerminalCommands[op]:
		return string(wire.MachineLevelTerminal)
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
// Caller.Scopes decide by it. Steer carries the terminal scope only so it may start and drive
// full-access sessions (the allowlist keeps it from terminals and files); it never has files.
func SiblingCaller(device, level string) rpc.Caller {
	var scopes []string
	switch level {
	case string(wire.MachineLevelView):
		scopes = []string{ScopeView}
	case string(wire.MachineLevelSteer):
		scopes = []string{ScopeView, ScopeSteer, ScopeTerminal}
	case string(wire.MachineLevelTerminal):
		scopes = []string{ScopeView, ScopeSteer, ScopeFiles, ScopeTerminal}
	}
	return rpc.Caller{ClientID: rpc.CallerSibling + ":" + device, Scopes: scopes, Kind: rpc.CallerSibling, Device: device}
}
