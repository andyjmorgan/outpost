// Package tmux answers tmux.list: the user's tmux sessions, read with `tmux list-sessions -F`.
// It only ever reads: it never starts a server, and never kills, renames or sends keys to a
// session. Attaching is terminal.open with a tmux argv, which the client builds.
//
// There is no tmux on Windows (one inside WSL or MSYS2 is another system's, and its sessions are
// not this agent's to attach): there tmux.list answers that tmux is not installed, as it does on a
// machine without it, and never looks.
package tmux

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/process"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Format is list-sessions' -F: the name last, so a tab in a name cannot shift the other fields.
const Format = "#{session_windows}\t#{session_attached}\t#{session_activity}\t#{session_created}\t#{session_name}"

// listTimeout bounds one tmux ls (a wedged server must not hold the call).
const listTimeout = 5 * time.Second

var socketName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Service lists tmux sessions with the login environment.
type Service struct {
	Env func() []string
}

// Register adds tmux.list to r.
func (s *Service) Register(r *rpc.Router) {
	r.Handle(wire.MethodTmuxList, rpc.Typed(s.List), false)
}

// List answers tmux.list.
func (s *Service) List(c *rpc.Call, p *wire.TmuxListParams) (wire.TmuxListResult, error) {
	socket := wire.Val(p.Socket, "")
	if socket != "" && !socketName.MatchString(socket) {
		return wire.TmuxListResult{}, wire.Errorf(wire.CodeBadParams, "socket must be 1 to 64 letters, digits, _ or -")
	}
	if runtime.GOOS == "windows" {
		return wire.TmuxListResult{Installed: false, Sessions: []wire.TmuxSession{}}, nil
	}
	// $TMUX would point a bare `tmux ls` at whichever server the agent was started inside.
	env := hostenv.Merge(s.Env(), map[string]*string{"TMUX": nil, "TMUX_PANE": nil})
	path := process.LookPath("tmux", env)
	if path == "" {
		var err error
		if path, err = exec.LookPath("tmux"); err != nil {
			return wire.TmuxListResult{Installed: false, Sessions: []wire.TmuxSession{}}, nil
		}
	}
	args := []string{"tmux"}
	if socket != "" {
		args = append(args, "-L", socket)
	}
	args = append(args, "list-sessions", "-F", Format)
	ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args[1:]...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && NoServer(stderr.String()) {
			return wire.TmuxListResult{Installed: true, Sessions: []wire.TmuxSession{}}, nil
		}
		return wire.TmuxListResult{}, wire.Errorf(wire.CodeAgentError, "tmux list-sessions: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return wire.TmuxListResult{Installed: true, Sessions: Parse(stdout.String())}, nil
}

// NoServer reports whether tmux's stderr says there is simply no server (nothing to list).
func NoServer(stderr string) bool {
	return strings.Contains(stderr, "no server running") ||
		strings.Contains(stderr, "error connecting to") ||
		strings.Contains(stderr, "No such file or directory")
}

// Parse reads list-sessions output in Format, newest activity first (then by name). Lines it
// cannot read are skipped.
func Parse(out string) []wire.TmuxSession {
	sessions := []wire.TmuxSession{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		f := strings.SplitN(line, "\t", 5)
		if len(f) != 5 || f[4] == "" {
			continue
		}
		windows, err1 := strconv.ParseInt(f[0], 10, 64)
		attached, err2 := strconv.ParseInt(f[1], 10, 64)
		activity, err3 := strconv.ParseInt(f[2], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		s := wire.TmuxSession{Name: f[4], Windows: windows, Attached: attached, Activity: epoch(activity)}
		if created, err := strconv.ParseInt(f[3], 10, 64); err == nil {
			s.Created = wire.Ptr(epoch(created))
		}
		sessions = append(sessions, s)
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		if sessions[i].Activity != sessions[j].Activity {
			return sessions[i].Activity > sessions[j].Activity
		}
		return sessions[i].Name < sessions[j].Name
	})
	return sessions
}

func epoch(seconds int64) string { return time.Unix(seconds, 0).UTC().Format(time.RFC3339) }
