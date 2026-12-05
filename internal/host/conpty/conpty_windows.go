//go:build windows

package conpty

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Console is a program running on a pseudo console.
type Console struct {
	// Process is the program, for Wait.
	Process *os.Process

	in  *os.File // the console's input: what is written here is typed
	out *os.File // the console's output, as VT sequences

	mu     sync.Mutex
	hpc    windows.Handle
	closed bool
}

// Start runs path (argv[0] is its name, as with os/exec) in dir with env (nil: the agent's own
// environment) on a pseudo console of cols by rows.
func Start(path string, argv []string, dir string, env []string, cols, rows uint16) (*Console, error) {
	var inRead, inWrite, outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("conpty: input pipe: %w", err)
	}
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		windows.CloseHandle(inRead)
		windows.CloseHandle(inWrite)
		return nil, fmt.Errorf("conpty: output pipe: %w", err)
	}
	// The console host holds its own copies of its ends: the agent's go once the program has
	// started (or failed to).
	defer windows.CloseHandle(inRead)
	defer windows.CloseHandle(outWrite)
	in := os.NewFile(uintptr(inWrite), "conpty-in")
	out := os.NewFile(uintptr(outRead), "conpty-out")

	var hpc windows.Handle
	if err := windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, inRead, outWrite, 0, &hpc); err != nil {
		in.Close()
		out.Close()
		return nil, fmt.Errorf("conpty: %w", err)
	}
	c := &Console{in: in, out: out, hpc: hpc}
	proc, err := c.spawn(path, argv, dir, env)
	if err != nil {
		c.Hangup()
		in.Close()
		out.Close()
		return nil, err
	}
	c.Process = proc
	return c, nil
}

func (c *Console) spawn(path string, argv []string, dir string, env []string) (*os.Process, error) {
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, fmt.Errorf("conpty: %w", err)
	}
	defer attrs.Delete()
	// The attribute's value is the console handle itself, not a pointer to it.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&c.hpc)), unsafe.Sizeof(c.hpc)); err != nil {
		return nil, fmt.Errorf("conpty: %w", err)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	// Standard handles named but empty: the program takes the pseudo console's, never the agent's
	// own (which may be a log file or nothing at all).
	si.Flags = windows.STARTF_USESTDHANDLES

	app, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	cmdline, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(argv))
	if err != nil {
		return nil, err
	}
	var cwd *uint16
	if dir != "" {
		if cwd, err = windows.UTF16PtrFromString(dir); err != nil {
			return nil, err
		}
	}
	block, err := envBlock(env)
	if err != nil {
		return nil, err
	}
	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)
	if err := windows.CreateProcess(app, cmdline, nil, nil, false, flags, block, cwd, &si.StartupInfo, &pi); err != nil {
		return nil, fmt.Errorf("conpty: starting %s: %w", path, err)
	}
	defer windows.CloseHandle(pi.Thread)
	// pi.Process keeps the pid from being reused until FindProcess holds its own handle.
	defer windows.CloseHandle(pi.Process)
	return os.FindProcess(int(pi.ProcessId))
}

// envBlock is env as CreateProcess takes it: NUL-separated, ending in two NULs. nil inherits the
// agent's environment. SYSTEMROOT is added when missing, as os/exec does: much of Windows fails
// without it.
func envBlock(env []string) (*uint16, error) {
	if env == nil {
		return nil, nil
	}
	hasRoot := false
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "SYSTEMROOT=") {
			hasRoot = true
		}
		if strings.ContainsRune(kv, 0) {
			return nil, fmt.Errorf("conpty: environment entry with NUL: %q", kv)
		}
	}
	if !hasRoot {
		if root, ok := os.LookupEnv("SYSTEMROOT"); ok {
			env = append(env, "SYSTEMROOT="+root)
		}
	}
	var u []uint16
	for _, kv := range env {
		u = append(u, utf16.Encode([]rune(kv))...)
		u = append(u, 0)
	}
	if len(env) == 0 {
		u = append(u, 0)
	}
	u = append(u, 0)
	return &u[0], nil
}

// Read reads the console's output.
func (c *Console) Read(p []byte) (int, error) { return c.out.Read(p) }

// Write types p into the console.
func (c *Console) Write(p []byte) (int, error) { return c.in.Write(p) }

// Resize sets the console's size.
func (c *Console) Resize(cols, rows uint16) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return os.ErrClosed
	}
	return windows.ResizePseudoConsole(c.hpc, windows.Coord{X: int16(cols), Y: int16(rows)})
}

// Hangup closes the pseudo console: the console host flushes what is left and closes the output
// pipe, so Read then ends. Call it once the program has exited. It may wait for the console host
// to finish, so it is best called while the output is still being read.
func (c *Console) Hangup() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	hpc := c.hpc
	c.mu.Unlock()
	windows.ClosePseudoConsole(hpc)
}

// Close closes the agent's ends of both pipes, once the output has been read to the end.
func (c *Console) Close() error {
	err := c.out.Close()
	if ierr := c.in.Close(); err == nil {
		err = ierr
	}
	return err
}
