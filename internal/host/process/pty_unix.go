//go:build unix

package process

import (
	"os"
	"os/exec"

	"github.com/creack/pty"
)

// ptyMaster is the agent's side of a child's terminal.
type ptyMaster interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Close() error
	Resize(cols, rows uint16) error
	// Hangup is called once the child has exited. A pty master reads to the end by itself
	// (EIO once the last slave closed): nothing to do.
	Hangup()
}

type unixPTY struct{ *os.File }

func (u unixPTY) Resize(cols, rows uint16) error {
	return pty.Setsize(u.File, &pty.Winsize{Cols: cols, Rows: rows})
}

func (unixPTY) Hangup() {}

// startPTY starts cmd on a new pty of size (its own session, the pty its controlling terminal).
func startPTY(cmd *exec.Cmd, size Size) (ptyMaster, int, func() (*os.ProcessState, error), error) {
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: size.Cols, Rows: size.Rows})
	if err != nil {
		return nil, 0, nil, err
	}
	wait := func() (*os.ProcessState, error) { err := cmd.Wait(); return cmd.ProcessState, err }
	return unixPTY{ptmx}, cmd.Process.Pid, wait, nil
}
