package grok

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// A goal (/goal) is an objective Grok works toward across turns: the turn that set it, then
// turns Grok starts by itself (goalTurn) until the goal is complete, paused or cleared. Two
// notifications describe it, and both are sent each time it changes:
//
//   - _x.ai/agent_host/goal has the objective, a status (active, paused, complete), how many
//     turns Grok has added (continuations) and, when the goal stopped, how (ended.end: complete,
//     paused, cleared). The first one arrives before the goal has an id;
//   - _x.ai/session_notification goal_updated has the goal's id, a finer status (user_paused,
//     back_off_paused, no_progress_paused, infra_paused, blocked and budget_limited beside active
//     and complete), the phase of the work (executing, idle) and counts of deliverables, rounds,
//     time and tokens.
//
// One goal item holds what both say and is kept up to date where it first appeared. Each end is
// a goal_end item of its own, where the goal stopped: a paused goal can be resumed, and is then
// the same goal and the same item.
type goal struct {
	key       string
	shown     string // the item as last reported, "" before it has been
	objective string
	status    string
	phase     string
	verifying bool // Grok is checking a claim that the goal is complete
	done      int  // deliverables
	total     int
	worked    int // rounds
	verified  int
	turns     int // continuations
	elapsed   int64
	tokens    int64
	budget    int64
	over      bool // complete or cleared: the same objective set again is another goal
}

// goalTurn is the name of the turn Grok runs to go on with its goal, or "" for any other prompt
// id. Grok names it as running like a steered message's (remote-turn-<id>) and sends its updates
// under notifications-goal-<id>.
func goalTurn(promptID string) string {
	if id, ok := strings.CutPrefix(promptID, "notifications-goal-"); ok && id != "" {
		return remoteTurn + id
	}
	return ""
}

// goalFor is the goal a notification with this objective and status is about.
func (f *flavour) goalFor(objective, status string) *goal {
	g := f.goal
	if g != nil && (objective == "" || g.objective == objective) && !(g.over && status == "active") {
		return g
	}
	if objective == "" {
		return nil
	}
	// The same words make the same key, so that an agent restarted in the middle of a goal goes
	// on with the item it had.
	sum := sha256.Sum256([]byte(objective))
	key := "goal:" + hex.EncodeToString(sum[:8])
	if n := f.goals[objective]; n > 0 {
		key += ":" + strconv.Itoa(n)
	}
	f.goals[objective]++
	f.goal = &goal{key: key, objective: objective}
	return f.goal
}

// goalState reads _x.ai/agent_host/goal.
func (f *flavour) goalState(s *acp.State, params json.RawMessage) {
	var p struct {
		Goal *struct {
			Objective, Status string
			Continuations     int
			WorkedMs          int64 `json:"workedMs"`
			TokensUsed        int64 `json:"tokensUsed"`
		}
		Ended *struct {
			End, Objective string
			WorkedMs       int64 `json:"workedMs"`
			Continuations  int
		}
	}
	_ = json.Unmarshal(params, &p)
	var g *goal
	switch {
	case p.Goal != nil:
		if g = f.goalFor(p.Goal.Objective, p.Goal.Status); g == nil {
			return
		}
		// goal_updated says which kind of pause it is. This says only that it is one.
		if !(p.Goal.Status == "paused" && strings.HasSuffix(g.status, "paused")) {
			g.status = p.Goal.Status
		}
		g.turns = max(g.turns, p.Goal.Continuations)
		g.elapsed, g.tokens = max(g.elapsed, p.Goal.WorkedMs), max(g.tokens, p.Goal.TokensUsed)
	case p.Ended != nil:
		// A goal that was cleared is gone: only how it ended is left.
		if g = f.goalFor(p.Ended.Objective, ""); g == nil {
			return
		}
		g.status = p.Ended.End
	default:
		return
	}
	if e := p.Ended; e != nil {
		g.turns, g.elapsed = max(g.turns, e.Continuations), max(g.elapsed, e.WorkedMs)
		g.over = e.End == "complete" || e.End == "cleared"
		g.verifying = false
		f.goalEnds = append(f.goalEnds, object{"end": e.End, "objective": g.objective, "elapsedMs": g.elapsed, "continuations": g.turns})
	}
	f.showGoal(s)
}

// goalProgress reads the goal_updated kind of _x.ai/session_notification.
func (f *flavour) goalProgress(s *acp.State, update json.RawMessage) {
	var u struct {
		Objective, Status, Phase string
		TokensUsed               int64 `json:"tokens_used"`
		ElapsedMs                int64 `json:"elapsed_ms"`
		Budget                   int64 `json:"token_budget"`
		Total                    int   `json:"total_deliverables"`
		Done                     int   `json:"completed_deliverables"`
		Worked                   int   `json:"total_worker_rounds"`
		Verified                 int   `json:"total_verify_rounds"`
		Verifying                bool  `json:"verifying_completion"`
	}
	_ = json.Unmarshal(update, &u)
	g := f.goalFor(u.Objective, u.Status)
	if g == nil {
		return
	}
	if u.Status != "" {
		g.status = u.Status
	}
	g.phase, g.verifying = u.Phase, u.Verifying && u.Status == "active"
	g.done, g.total, g.worked, g.verified = u.Done, u.Total, u.Worked, u.Verified
	g.elapsed, g.tokens, g.budget = max(g.elapsed, u.ElapsedMs), max(g.tokens, u.TokensUsed), max(g.budget, u.Budget)
	f.showGoal(s)
}

// showGoal reports the goal's item as it now stands, and the ends not yet reported. An item
// can only first appear in a turn: what arrives between turns is shown when the next one begins.
func (f *flavour) showGoal(s *acp.State) {
	g := f.goal
	if g == nil || (g.shown == "" || len(f.goalEnds) > 0) && !s.Active() {
		return
	}
	status := session.ItemInterrupted
	switch g.status {
	case "active":
		status = session.ItemRunning
	case "complete":
		status = session.ItemCompleted
	}
	body := object{"objective": g.objective, "status": g.status, "continuations": g.turns, "elapsedMs": g.elapsed, "tokensUsed": g.tokens}
	if g.phase != "" {
		body["phase"] = g.phase
	}
	if g.verifying {
		body["verifying"] = true
	}
	if g.total > 0 {
		body["deliverables"] = object{"done": g.done, "total": g.total}
	}
	if g.worked > 0 || g.verified > 0 {
		body["rounds"] = object{"worked": g.worked, "verified": g.verified}
	}
	if g.budget > 0 {
		body["tokenBudget"] = g.budget
	}
	raw, _ := json.Marshal(body)
	if now := status + " " + string(raw); now != g.shown {
		if g.shown == "" {
			s.FinishText()
		}
		g.shown = now
		s.Item(g.key, "", "goal", status, body)
	}
	for _, end := range f.goalEnds {
		s.FinishText()
		s.Item("goal-end:"+wire.NewUUID(), "", "goal_end", session.ItemCompleted, end)
	}
	f.goalEnds = nil
}
