package claudecode

import (
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
)

func TestTheEntrypointIsTheDefaultUnlessTheMachineSetsOne(t *testing.T) {
	for _, c := range []struct {
		name string
		env  []string
		want string
	}{
		{"unset", []string{"PATH=/bin"}, DefaultEntrypoint},
		{"set", []string{"PATH=/bin", EntrypointSetting + "=claude-vscode"}, "claude-vscode"},
		{"an inherited CLI variable is ignored", []string{"CLAUDE_CODE_ENTRYPOINT=cli"}, DefaultEntrypoint},
		{"the setting wins over an inherited one", []string{"CLAUDE_CODE_ENTRYPOINT=cli", EntrypointSetting + "=claude-vscode"}, "claude-vscode"},
		{"empty", []string{EntrypointSetting + "="}, DefaultEntrypoint},
		{"not a name", []string{EntrypointSetting + "=a b\nc"}, DefaultEntrypoint},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := &Adapter{Env: func() []string { return c.env }}
			env := a.environment()
			if got := hostenv.Get(env, "CLAUDE_CODE_ENTRYPOINT"); got != c.want {
				t.Fatalf("CLAUDE_CODE_ENTRYPOINT = %q, want %q", got, c.want)
			}
			if got := hostenv.Get(env, EntrypointSetting); got != "" {
				t.Fatalf("the setting reached the CLI: %q", got)
			}
			n := 0
			for _, kv := range env {
				if strings.HasPrefix(kv, "CLAUDE_CODE_ENTRYPOINT=") {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("CLAUDE_CODE_ENTRYPOINT is set %d times", n)
			}
		})
	}
}

// Recorded from Claude Code 2.1.347 after it published an artifact: it lists its own watch on
// the page as a background task, marked ambient.
func TestTheCLIsOwnHousekeepingIsNotABackgroundTask(t *testing.T) {
	tr := NewTranslator()
	tr.Line([]byte(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"w1","run_id":"r1","task_type":"monitor_ws","description":"live updates for artifact https://claude.ai/artifact/x (auto-armed on publish)","start_time":1797945705717,"ambient":true},{"task_id":"b1","task_type":"local_bash","description":"npm test"}]}`))
	tr.Line([]byte(`{"type":"system","subtype":"task_started","task_id":"w1","run_id":"r1","tool_use_id":"toolu_p","description":"live updates for artifact https://claude.ai/artifact/x (auto-armed on publish)","task_type":"monitor_ws","ambient":true}`))
	if got := tr.Tasks(); len(got) != 1 || got[0].ID != "b1" {
		t.Fatalf("listed: %+v", got)
	}
}
