//go:build windows

package process

import (
	"os"
	"os/exec"

	"github.com/andyjmorgan/outpost/internal/host/conpty"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
)

// ptyMaster is the agent's side of a child's terminal: on Windows, a pseudo console.
type ptyMaster interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Close() error
	Resize(cols, rows uint16) error
	// Hangup is called once the child has exited: it closes the pseudo console, so its output
	// ends.
	Hangup()
}

// startPTY starts cmd's program on a new pseudo console of size, in a job of its own.
func startPTY(cmd *exec.Cmd, size Size) (ptyMaster, int, func() (*os.ProcessState, error), error) {
	c, err := conpty.Start(cmd.Path, cmd.Args, cmd.Dir, cmd.Env, size.Cols, size.Rows)
	if err != nil {
		return nil, 0, nil, err
	}
	pid := c.Process.Pid
	_ = procgroup.Adopt(pid)
	return c, pid, c.Process.Wait, nil
}
