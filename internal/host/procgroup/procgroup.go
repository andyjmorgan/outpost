// Package procgroup starts a child in a group of its own, so the agent can stop it together with
// everything it started, and tells whether a process is still there.
//
// On Linux and macOS the group is a process group (or a session) led by the child, and stopping
// it signals the negative pid: what the agent has always done.
//
// Windows has no process groups in that sense. There the child is started with
// CREATE_NEW_PROCESS_GROUP and CREATE_NO_WINDOW (the agent runs without a console of its own, and
// a console program must not open a window), and Started puts it in a Job Object of its own the
// moment it has started. Whatever it starts afterwards joins the job, so stopping the group
// terminates the job: the whole tree goes, as it would with a signal to the group. The job is set
// to kill what is left in it when its last handle closes, so the tree also ends if the agent dies,
// as systemd and launchd end a stopped service's children. The job is closed once the child
// itself has exited. A process the child started in the instant between its start and Started is
// outside the job; Stop and Kill then fall back to walking the process tree by parent pid.
//
// Windows has no polite request to end a process without a console window to send it to, so
// Stop is Kill there.
package procgroup

import "os/exec"

// Start starts cmd in a group of its own (Own, then Started).
func Start(cmd *exec.Cmd) error {
	Own(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	Started(cmd)
	return nil
}

// Run starts cmd in a group of its own and waits for it.
func Run(cmd *exec.Cmd) error {
	if err := Start(cmd); err != nil {
		return err
	}
	return cmd.Wait()
}

// CancelWith makes ending cmd's context end its whole group with stop (Stop or Kill) rather
// than the child alone. Call it before Start.
func CancelWith(cmd *exec.Cmd, stop func(pid int) error) {
	cmd.Cancel = func() error { return stop(cmd.Process.Pid) }
}
