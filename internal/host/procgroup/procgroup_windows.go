//go:build windows

package procgroup

import (
	"errors"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func attr(cmd *exec.Cmd) *syscall.SysProcAttr {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	return cmd.SysProcAttr
}

// Own starts cmd in a process group of its own, with no console window. Call it before Start,
// and Started after it.
func Own(cmd *exec.Cmd) {
	attr(cmd).CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW
}

// OwnSession is Own: Windows has no sessions or controlling terminals to leave.
func OwnSession(cmd *exec.Cmd) { Own(cmd) }

// jobs are the Job Objects of the children still running, by pid. A pid is not reused while its
// entry exists: the watcher holds a handle to the process until it has exited.
var jobs sync.Map // int -> windows.Handle

// Started puts cmd, which has just started, in a Job Object of its own. A failure leaves it
// outside one: Stop and Kill then walk the process tree instead.
func Started(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = Adopt(cmd.Process.Pid)
	}
}

// Adopt puts the running process pid in a Job Object of its own, closed once the process has
// exited. It is Started for a process not started through os/exec (a pseudo console's).
func Adopt(pid int) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return err
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		windows.CloseHandle(job)
		return err
	}
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		windows.CloseHandle(proc)
		windows.CloseHandle(job)
		return err
	}
	jobs.Store(pid, job)
	go func() {
		_, _ = windows.WaitForSingleObject(proc, windows.INFINITE)
		jobs.Delete(pid)
		// Anything the child left running goes with the job, as it would at a service stop.
		windows.CloseHandle(job)
		windows.CloseHandle(proc)
	}()
	return nil
}

// Stop is Kill: a process without a console window has no polite way to be asked to end.
func Stop(pid int) error { return Kill(pid) }

// Kill ends pid and everything it started: its Job Object when it has one, else the tree of
// processes that descend from it.
func Kill(pid int) error {
	if pid <= 0 {
		return errors.New("no such process")
	}
	if job, ok := jobs.Load(pid); ok {
		if err := windows.TerminateJobObject(job.(windows.Handle), 1); err == nil {
			return nil
		}
	}
	return killTree(pid)
}

// killTree terminates pid and its descendants, children first found by parent pid. A child must
// have started after its parent, so a pid reused since is not mistaken for one.
func killTree(pid int) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return terminate(pid)
	}
	children := map[int][]int{}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		p, pp := int(entry.ProcessID), int(entry.ParentProcessID)
		if p != pp {
			children[pp] = append(children[pp], p)
		}
	}
	windows.CloseHandle(snap)
	var walk func(p int, born int64, depth int)
	walk = func(p int, born int64, depth int) {
		if depth > 64 {
			return
		}
		for _, c := range children[p] {
			if t, ok := created(c); ok && t >= born {
				walk(c, t, depth+1)
				_ = terminate(c)
			}
		}
	}
	born, _ := created(pid)
	walk(pid, born, 0)
	return terminate(pid)
}

func terminate(pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 1)
}

// created is when pid started, in 100 ns ticks.
func created(pid int) (int64, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return 0, false
	}
	return int64(c.HighDateTime)<<32 | int64(c.LowDateTime), true
}

// Alive reports whether a process with this pid is still running.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// Access denied means it exists, and is someone else's.
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}

// stillActive is the exit code GetExitCodeProcess reports for a process still running.
const stillActive = 259
