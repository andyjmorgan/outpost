package antigravity

import (
	"encoding/json"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Antigravity keeps its to-do list with its update_steps tool, the whole list in each call,
// and sends no ACP plan update. A call that went through is shown as the plan. One that
// failed, was cut off or has another shape stays a tool call.
func (f *flavour) ToolCall(s *acp.State, _ string, t *acp.Tool, _ json.RawMessage) bool {
	if t.Name != "update_steps" {
		return false
	}
	var in struct {
		Steps []struct{ Status, Title string }
	}
	if json.Unmarshal(t.Input, &in) != nil || len(in.Steps) == 0 {
		return false
	}
	switch t.Status {
	case session.ItemRunning:
		// Not shown until it is known to have gone through, which is at once.
		return true
	case session.ItemCompleted:
	default:
		return false
	}
	steps := make([]acp.PlanStep, 0, len(in.Steps))
	for _, step := range in.Steps {
		if step.Status == "done" {
			step.Status = "completed"
		}
		steps = append(steps, acp.PlanStep{Text: step.Title, Status: step.Status})
	}
	s.Plan(steps)
	return true
}
