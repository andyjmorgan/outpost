// Package fence keeps paths inside the user's home directory unless a call says otherwise
// (`allowOutsideHome: true`, which the web client sends for a session's folder and its terminals).
package fence

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Fence resolves request paths against one home directory.
type Fence struct {
	// Home as given (paths are reported under it) and its canonical form (for the check).
	Home, realHome string
	// protected are directories no request may reach, even with allowOutside.
	protected []protectedDir
}

// protectedDir is one directory the fence refuses, as given and in its canonical form.
type protectedDir struct{ path, real string }

// codeForbidden answers a path the fence will never hand out.
const codeForbidden = 403

// New returns a fence for home.
func New(home string) Fence {
	home = filepath.Clean(home)
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		real = home
	}
	return Fence{Home: home, realHome: real}
}

// Protect returns a copy of f that also refuses every path inside dirs (and the directories
// themselves), whatever allowOutside says. The agent's state directory goes here: it holds the
// machine's private key and the records of which client keys it trusts, so a client that could
// read it could impersonate the machine, and one that could write it could trust itself.
func (f Fence) Protect(dirs ...string) Fence {
	out := f
	out.protected = append([]protectedDir(nil), f.protected...)
	for _, d := range dirs {
		if d == "" {
			continue
		}
		d = filepath.Clean(d)
		if abs, err := filepath.Abs(d); err == nil {
			d = abs
		}
		out.protected = append(out.protected, protectedDir{path: d, real: realish(d)})
	}
	return out
}

// Resolve expands ~, makes p absolute (relative to home) and, unless allowOutside, refuses a path
// that is, or through a symlink leads, outside home. The returned path keeps its symlinks.
func (f Fence) Resolve(p string, allowOutside bool) (string, error) {
	if p == "" {
		return "", wire.Errorf(wire.CodeBadParams, "path must be a non-empty string")
	}
	if strings.ContainsRune(p, 0) {
		return "", wire.Errorf(wire.CodeBadParams, "path contains a NUL byte")
	}
	switch {
	case p == "~":
		p = f.Home
	case strings.HasPrefix(p, "~/"):
		p = filepath.Join(f.Home, p[2:])
	case !filepath.IsAbs(p):
		p = filepath.Join(f.Home, p)
	}
	p = filepath.Clean(p)
	// Before anything looks at the disk: a path on another machine is fetched by looking.
	if f.remote(p) {
		return "", elsewhere(p)
	}
	if err := f.guard(p); err != nil {
		return "", err
	}
	if allowOutside {
		return p, nil
	}
	if !within(f.Home, p) && !within(f.realHome, p) {
		return "", outside(p)
	}
	if real := realish(p); !within(f.realHome, real) && !within(f.Home, real) {
		return "", outside(p)
	}
	return p, nil
}

// guard refuses p when it is, or through a symlink leads, inside a protected directory. The
// path is compared as written and with its symlinks resolved, and each existing directory on
// the resolved path is also compared by identity, so a differently cased name on a
// case-insensitive disk or a bind mount of the directory cannot slip past a string compare.
func (f Fence) guard(p string) error {
	if len(f.protected) == 0 {
		return nil
	}
	real := realish(p)
	for _, d := range f.protected {
		if within(d.path, p) || within(d.real, p) || within(d.path, real) || within(d.real, real) {
			return protected(p)
		}
	}
	// By identity last, and with the directories above the path looked up once for all of the
	// protected ones: most of those do not exist (another system's, or an app not installed).
	var above []os.FileInfo
	for _, d := range f.protected {
		want, err := os.Stat(d.real)
		if err != nil {
			continue
		}
		if above == nil {
			above = ancestors(real)
		}
		for _, st := range above {
			if os.SameFile(st, want) {
				return protected(p)
			}
		}
	}
	return nil
}

// ancestors are dir and every directory above it that exists.
func ancestors(dir string) []os.FileInfo {
	out := []os.FileInfo{}
	for cur := dir; ; cur = filepath.Dir(cur) {
		if st, err := os.Stat(cur); err == nil {
			out = append(out, st)
		}
		if parent := filepath.Dir(cur); parent == cur {
			return out
		}
	}
}

// driveRooted reports whether p, a Windows path, starts at a drive letter (C:\ or C:/) and so
// names a disk of this machine. Everything else that is absolute there is a UNC path
// (\\server\share, which Windows fetches from that server, signing in to it as the user) or a
// device path (\\?\, \\.\, \??\), which reaches the same places under another spelling.
func driveRooted(p string) bool {
	if len(p) < 3 || p[1] != ':' || (p[2] != '\\' && p[2] != '/') {
		return false
	}
	return ('a' <= p[0] && p[0] <= 'z') || ('A' <= p[0] && p[0] <= 'Z')
}

// elsewhere answers a path that is not on a disk of this machine.
func elsewhere(p string) error {
	return &wire.Error{Code: wire.CodeBadParams, Message: "path is not on a drive of this machine: " + p,
		Data: map[string]string{"reason": "notLocal", "path": p}}
}

// Encloses refuses p when a protected directory lies inside it, so removing p would remove
// that directory too. p is a path Resolve returned.
func (f Fence) Encloses(p string) error {
	real := realish(p)
	for _, d := range f.protected {
		if within(p, d.path) || within(real, d.real) || within(p, d.real) || within(real, d.path) || sameAsAncestor(real, d.real) {
			return protected(p)
		}
	}
	return nil
}

// sameAsAncestor reports whether dir, or any directory above it, is the same file as target.
func sameAsAncestor(target, dir string) bool {
	want, err := os.Stat(target)
	if err != nil {
		return false
	}
	for cur := dir; ; cur = filepath.Dir(cur) {
		if st, err := os.Stat(cur); err == nil && os.SameFile(st, want) {
			return true
		}
		if parent := filepath.Dir(cur); parent == cur {
			return false
		}
	}
}

func protected(p string) error {
	return &wire.Error{Code: codeForbidden, Message: "path is inside the agent's own state directory, which no client may reach: " + p,
		Data: map[string]string{"reason": "protected", "path": p}}
}

func outside(p string) error {
	return &wire.Error{Code: wire.CodeBadParams, Message: "path is outside the home directory: " + p,
		Data: map[string]string{"reason": "outsideHome", "path": p}}
}

func within(root, p string) bool {
	if p == root {
		return true
	}
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// realish resolves the symlinks of the longest existing prefix of p and appends the rest.
func realish(p string) string {
	rest := ""
	cur := p
	for {
		real, err := filepath.EvalSymlinks(cur)
		if err == nil {
			if rest == "" {
				return real
			}
			return filepath.Join(real, rest)
		}
		if !errors.Is(err, os.ErrNotExist) {
			// Unreadable: judge the path as written.
			return p
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}
