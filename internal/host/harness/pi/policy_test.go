//go:build unix

package pi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

func TestPolicy(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "project")
	outside := filepath.Join(root, "elsewhere")
	for _, d := range []string{cwd, outside, filepath.Join(cwd, "src")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(cwd, "link")); err != nil {
		t.Fatal(err)
	}
	// A hidden folder can be a link to an ordinary one: both names for it are hidden.
	if err := os.MkdirAll(filepath.Join(cwd, "config", "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("config", filepath.Join(cwd, ".pi")); err != nil {
		t.Fatal(err)
	}
	builtin := func(name string, input any) call {
		c := call{ToolName: name}
		c.Input, _ = json.Marshal(input)
		c.Source.Source, c.Source.Path = "builtin", builtin[name]
		return c
	}
	path := func(name, p string) call { return builtin(name, map[string]string{"path": p}) }
	hinted := func(readOnly, destructive *bool) call {
		c := call{ToolName: "mcp__outpost_local__act", Input: json.RawMessage(`{}`)}
		c.Source.Source, c.Source.Path = "builtin", "builtin:mcp"
		c.Annotations.ReadOnly, c.Annotations.Destructive = readOnly, destructive
		return c
	}
	yes, no := true, false
	foreign := path("read", "a.txt")
	foreign.Source.Source = "cli"
	// Pi's MCP extension is built in too: a tool of its that took a name is not Pi's own.
	posing := path("read", "a.txt")
	posing.Source.Path = "builtin:mcp"
	// Pi reads the member named exactly path, whatever else the call carries.
	twoPaths := builtin("write", nil)
	twoPaths.Input = json.RawMessage(`{"path":` + string(must(json.Marshal(filepath.Join(outside, "a.go")))) + `,"Path":"a.go","content":"x"}`)
	bash := builtin("bash", map[string]string{"command": "ls"})
	for _, tc := range []struct {
		name string
		mode string
		plan bool
		c    call
		want verdict
	}{
		{"read", session.ModeAsk, false, path("read", "a.txt"), allow},
		{"read named by an extension", session.ModeAsk, false, foreign, ask},
		{"codemode", session.ModeAsk, false, builtin("codemode", map[string]string{"code": "1"}), allow},
		{"read-only MCP", session.ModeAsk, false, hinted(&yes, nil), allow},
		{"ask edit", session.ModeAsk, false, path("edit", "a.txt"), ask},
		{"ask bash", session.ModeAsk, false, bash, ask},
		{"plan read", session.ModeFullAccess, true, path("read", "a.txt"), allow},
		{"plan edit", session.ModeFullAccess, true, path("edit", "a.txt"), deny},
		{"plan bash", session.ModeAcceptEdits, true, bash, deny},
		{"plan MCP", session.ModeAuto, true, hinted(nil, &no), deny},
		{"edit inside", session.ModeAcceptEdits, false, path("edit", "src/a.go"), allow},
		{"write new folder", session.ModeAcceptEdits, false, path("write", "new/deep/a.go"), allow},
		{"absolute inside", session.ModeAcceptEdits, false, path("write", filepath.Join(cwd, "a.go")), allow},
		{"at sign", session.ModeAcceptEdits, false, path("edit", "@src/a.go"), allow},
		{"home", session.ModeAcceptEdits, false, path("edit", "~/project/a.go"), allow},
		{"parent", session.ModeAcceptEdits, false, path("edit", "../elsewhere/a.go"), ask},
		{"absolute outside", session.ModeAcceptEdits, false, path("write", filepath.Join(outside, "a.go")), ask},
		{"symlink out", session.ModeAcceptEdits, false, path("write", "link/a.go"), ask},
		{"the folder itself", session.ModeAcceptEdits, false, path("write", "."), ask},
		{"git hooks", session.ModeAcceptEdits, false, path("write", ".git/hooks/pre-commit"), ask},
		{"pi extensions", session.ModeAuto, false, path("write", ".PI/extensions/x.ts"), ask},
		{"linked pi extensions", session.ModeAcceptEdits, false, path("write", ".pi/extensions/x.ts"), ask},
		{"where the pi link leads", session.ModeAcceptEdits, false, path("write", "config/extensions/x.ts"), ask},
		{"agent skills", session.ModeAcceptEdits, false, path("write", "src/.agents/skills/x/SKILL.md"), ask},
		{"unicode space", session.ModeAcceptEdits, false, path("write", "a b.go"), ask},
		{"file URL", session.ModeAcceptEdits, false, path("write", "file:a.go"), ask},
		{"file URL after an at sign", session.ModeAcceptEdits, false, path("write", "@file://"+filepath.Join(outside, "a.go")), ask},
		{"file URL in capitals", session.ModeAcceptEdits, false, path("write", "FILE://"+filepath.Join(outside, "a.go")), ask},
		{"two path members", session.ModeAcceptEdits, false, twoPaths, ask},
		{"another case of path", session.ModeAcceptEdits, false, builtin("write", map[string]string{"Path": "a.go"}), ask},
		{"git with an ignored character", session.ModeAcceptEdits, false, path("write", ".g\u200cit/hooks/pre-commit"), ask},
		{"git with a trailing dot", session.ModeAcceptEdits, false, path("write", ".git./hooks/pre-commit"), ask},
		{"read named by the MCP extension", session.ModeAsk, false, posing, ask},
		{"tool search", session.ModeAsk, false, builtin("tool_search", map[string]string{"query": "x"}), allow},
		{"no path", session.ModeAcceptEdits, false, builtin("write", map[string]string{"content": "x"}), ask},
		{"accept-edits bash", session.ModeAcceptEdits, false, bash, ask},
		{"accept-edits harmless MCP", session.ModeAcceptEdits, false, hinted(nil, &no), ask},
		{"auto harmless MCP", session.ModeAuto, false, hinted(nil, &no), allow},
		{"auto destructive MCP", session.ModeAuto, false, hinted(nil, &yes), ask},
		{"auto unannotated MCP", session.ModeAuto, false, hinted(nil, nil), ask},
		{"auto bash", session.ModeAuto, false, bash, ask},
		{"full access bash", session.ModeFullAccess, false, bash, allow},
		{"full access outside", session.ModeFullAccess, false, path("write", "/etc/x"), allow},
	} {
		got, reason := decide(tc.mode, tc.plan, cwd, root, tc.c)
		if got != tc.want || (got == deny) != (reason == planRefusal) {
			t.Errorf("%s: %v %q", tc.name, got, reason)
		}
	}
	harmless := builtin("bash", map[string]string{"command": "ls"})
	harmless.Annotations.Destructive = &no
	if v, _ := decide(session.ModeAuto, false, cwd, root, harmless); v != ask {
		t.Error("auto ran a shell command that called itself harmless")
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
