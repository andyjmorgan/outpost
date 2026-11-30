// Package fence keeps paths inside the user's home directory unless a call says otherwise
// (`allowOutsideHome: true`, which the control plane sets from a workspace's cwd roots).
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
}

// New returns a fence for home.
func New(home string) Fence {
	home = filepath.Clean(home)
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		real = home
	}
	return Fence{Home: home, realHome: real}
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
