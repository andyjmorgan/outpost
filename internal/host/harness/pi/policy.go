package pi

import (
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// call is a tool call the bridge asks about.
type call struct {
	ToolCallID  string          `json:"toolCallId"`
	ToolName    string          `json:"toolName"`
	Input       json.RawMessage `json:"input"`
	Parent      string          `json:"parentToolCallId"`
	Annotations struct {
		ReadOnly    *bool `json:"readOnlyHint"`
		Destructive *bool `json:"destructiveHint"`
	} `json:"annotations"`
	Source struct {
		Path   string `json:"path"`
		Source string `json:"source"`
	} `json:"sourceInfo"`
}

// builtin is where Pi says each of its own tools comes from. An extension's tool that took one
// of these names comes from somewhere else.
var builtin = map[string]string{
	"read": "builtin:read", "grep": "builtin:grep", "find": "builtin:find", "ls": "builtin:ls",
	"edit": "builtin:edit", "write": "builtin:write", "bash": "builtin:bash", "powershell": "builtin:powershell",
	"codemode": "builtin:codemode", "tool_search": "builtin:tool-search",
}

// core reports whether the call is to one of Pi's own tools of these names, not an
// extension's tool that took the name.
func (c call) core(names ...string) bool {
	return slices.Contains(names, c.ToolName) && c.Source.Source == "builtin" && c.Source.Path == builtin[c.ToolName]
}

// target is the path a file tool was given: the member named exactly path, as Pi reads it.
func target(input json.RawMessage) (string, bool) {
	var in map[string]json.RawMessage
	var p string
	if json.Unmarshal(input, &in) != nil || in["path"] == nil || json.Unmarshal(in["path"], &p) != nil {
		return "", false
	}
	return p, true
}

// readOnly: Pi's tools that only look, the tools that run other tools (each call they make
// is asked about by itself), and any tool that says it only reads.
func (c call) readOnly() bool {
	return c.core("read", "grep", "find", "ls", "codemode", "tool_search") ||
		c.Annotations.ReadOnly != nil && *c.Annotations.ReadOnly
}

type verdict int

const (
	allow verdict = iota
	deny
	ask
)

const planRefusal = "Outpost is in plan mode, so only tools that read are allowed. Do not try to make changes: present your plan to the user instead."

// decide is what the session's mode and plan say about a call, in the session's folder cwd.
// Plan wins over any mode. Whatever no rule allows is put to the person.
func decide(mode string, plan bool, cwd, home string, c call) (verdict, string) {
	switch {
	case plan && c.readOnly():
		return allow, ""
	case plan:
		return deny, planRefusal
	case c.readOnly(), mode == session.ModeFullAccess:
		return allow, ""
	case mode != session.ModeAcceptEdits && mode != session.ModeAuto:
		return ask, ""
	case c.core("edit", "write"):
		if p, ok := target(c.Input); ok && inside(cwd, home, p) {
			return allow, ""
		}
	case mode == session.ModeAuto && !c.core("bash", "powershell") && c.Annotations.Destructive != nil && !*c.Annotations.Destructive:
		return allow, ""
	}
	return ask, ""
}

// hidden are folders whose files can run code later without anyone being asked: a repository's
// hooks, Pi's project extensions, agent skills.
var hidden = []string{".git", ".pi", ".agents"}

// inside reports whether p, as Pi's file tools resolve it, names a file in cwd, following the
// symlinks in the part of the path that exists, and not in a hidden folder.
func inside(cwd, home, p string) bool {
	// Pi rewrites these (odd spaces, file: addresses, and on Windows a shell's /c/ paths): leave
	// them to the person.
	bare := strings.ToLower(strings.TrimPrefix(p, "@"))
	if p == "" || strings.ContainsFunc(p, func(r rune) bool { return r > 0x7f && isSpace(r) }) || strings.HasPrefix(bare, "file:") {
		return false
	}
	if goruntime.GOOS == "windows" && (strings.HasPrefix(bare, "/") || strings.HasPrefix(bare, `\`) || strings.HasPrefix(bare, "~")) {
		return false
	}
	root, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return false
	}
	full := resolve(cwd, home, p)
	existing, rest := full, ""
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return false
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
	real, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return false
	}
	final := filepath.Join(real, rest)
	rel, err := filepath.Rel(root, final)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	// Hidden by the name it was asked for, by the name it has once links are followed, or by
	// being where a hidden folder that is itself a link leads.
	asked, err := filepath.Rel(filepath.Clean(cwd), full)
	if err != nil {
		asked = full
	}
	if hiddenIn(asked) || hiddenIn(rel) {
		return false
	}
	for _, h := range hidden {
		if led, err := filepath.EvalSymlinks(filepath.Join(root, h)); err == nil {
			if in, err := filepath.Rel(led, final); err == nil && in != ".." && !strings.HasPrefix(in, ".."+string(filepath.Separator)) && !filepath.IsAbs(in) {
				return false
			}
		}
	}
	return true
}

// hiddenIn reports whether a part of path names a hidden folder, or is a name Windows could
// read as another file's: a short name, a stream, a device path.
func hiddenIn(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if slices.ContainsFunc(hidden, func(h string) bool { return strings.EqualFold(h, plain(part)) }) {
			return true
		}
		if goruntime.GOOS == "windows" && strings.ContainsAny(part, "~:") {
			return true
		}
	}
	return false
}

// plain is a file name as the file systems that fold names see it: without the characters
// some ignore, and without the dots and spaces Windows drops from its end.
func plain(name string) string {
	name = strings.Map(func(r rune) rune {
		if r > 0x7f {
			return -1
		}
		return r
	}, name)
	return strings.TrimRight(name, ". ")
}

// isSpace is a space Pi turns into an ordinary one.
func isSpace(r rune) bool {
	return r == 0xa0 || r == 0x1680 || r >= 0x2000 && r <= 0x200a || r == 0x202f || r == 0x205f || r == 0x3000 || r == 0xfeff
}
