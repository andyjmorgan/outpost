//go:build unix

package process

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The argv a client sends is the argv the child gets: no shell reads it on the way.
func TestArgumentsReachTheChildVerbatim(t *testing.T) {
	m := manager(t)
	dir := t.TempDir()
	hostile := []string{
		"plain", "two words", "", " lead and trail ", "$HOME", "${PATH}", "$(touch pwned)", "`touch pwned`",
		"a;touch pwned", "a|touch pwned", "a&&touch pwned", "a&", ">pwned", "<pwned", "*", "?", "~", "~root",
		"'single'", `"double"`, `back\slash`, "new\nline", "tab\there", "-rf", "--", "#comment", "!!", "{a,b}",
		"ünïcödé ✓", "%s%n", "\x1b[31mred",
	}
	argv := append(stand("argv"), hostile...)
	p := run(t, m, SpawnOptions{Argv: argv, Cwd: dir})
	var got []string
	must(t, json.Unmarshal([]byte(output(t, p, Stdout)), &got))
	if !reflect.DeepEqual(got, argv) {
		t.Fatalf("the child saw\n%q\nwant\n%q", got, argv)
	}
	waitExit(t, p)
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("running the child created %v in its directory", left)
	}
	// What is reported back is what was asked for.
	if info := p.Info(); !reflect.DeepEqual(info.Argv, argv) || info.Command != self || info.Cwd != dir {
		t.Fatalf("process info names %q in %s", info.Argv, info.Cwd)
	}
	// The caller's slice is not kept: changing it later does not change the record.
	argv[2] = "changed"
	if p.Argv[2] != "argv" {
		t.Fatal("the process shares its argv with the caller")
	}
}

func childEnv(t *testing.T, p *Process) []string {
	t.Helper()
	var env []string
	must(t, json.Unmarshal([]byte(output(t, p, Stdout)), &env))
	return env
}

// Env is the child's whole environment: nothing of the agent's own comes along.
func TestTheChildGetsExactlyTheEnvironmentItIsGiven(t *testing.T) {
	t.Setenv("OUTPOST_TEST_AGENT_SECRET", "hunter2")
	m := manager(t)
	want := []string{"A=1", "EMPTY=", "EQUALS=a=b", "LITERAL=$HOME `id`", "OUTPOST_GIVEN=yes", "SPACED=a b c"}
	got := childEnv(t, run(t, m, SpawnOptions{Env: append([]string(nil), want...)}, "env"))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the child's environment is\n%q\nwant\n%q", got, want)
	}
	// An empty environment is empty, not the agent's.
	if got := childEnv(t, run(t, m, SpawnOptions{Env: []string{}}, "env")); len(got) != 0 {
		t.Fatalf("a child given no variables has %q", got)
	}
}

// exec.Cmd takes a nil Env to mean "inherit mine". Env is documented as the child's whole
// environment, so having no variables must mean the child has none. It is reachable from the
// wire when login links are off: a process.spawn that removes every login variable ends up with
// a nil slice (hostenv.Merge copies an empty list to nil in SpawnAttached).
func TestAnEnvironmentWithNothingInItIsEmpty(t *testing.T) {
	t.Setenv("OUTPOST_TEST_AGENT_SECRET", "hunter2")
	leaked := func(t *testing.T, env []string) {
		t.Helper()
		for _, kv := range env {
			if strings.HasPrefix(kv, "OUTPOST_TEST_AGENT_SECRET=") {
				t.Fatalf("the child was given %s, which only the agent's own environment holds (%d variables in all)", kv, len(env))
			}
		}
	}
	t.Run("Spawn with no Env", func(t *testing.T) {
		p, err := manager(t).Spawn(SpawnOptions{ID: newID(), Argv: stand("env")}) // Env left nil
		must(t, err)
		leaked(t, childEnv(t, p))
	})
	t.Run("process.spawn removing every login variable", func(t *testing.T) {
		s := newService(t, "ONLY=one")
		res, err := s.spawn(t, wire.ProcessSpawnParams{ID: newID(), Argv: stand("env"), Env: map[string]*string{"ONLY": nil}})
		must(t, err)
		var env []string
		must(t, json.Unmarshal([]byte(s.stdout(t, res)), &env))
		leaked(t, env)
	})
}

// A child gets its three standard streams and nothing else the agent has open: not a key file,
// not a socket, not another child's pipe.
func TestTheChildInheritsNoDescriptors(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc/self/fd")
	}
	// What this test process was itself started with stays open in its children (a CI runner
	// leaves pipes of its own), and is not the agent's to close.
	given := map[string]string{}
	if entries, err := os.ReadDir("/proc/self/fd"); err == nil {
		for _, e := range entries {
			if tgt, err := os.Readlink("/proc/self/fd/" + e.Name()); err == nil {
				given[e.Name()] = tgt
			}
		}
	}
	secret, err := os.Create(filepath.Join(t.TempDir(), "host-private-key"))
	must(t, err)
	defer secret.Close()
	r, w, err := os.Pipe()
	must(t, err)
	defer r.Close()
	defer w.Close()
	target := func(f *os.File) string {
		s, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
		must(t, err)
		return s
	}
	mine := map[string]string{target(secret): "the key file", target(r): "the pipe's read end", target(w): "the pipe's write end"}
	holds := func(fds map[string]string) []string {
		var found []string
		for _, tgt := range fds {
			if what, ok := mine[tgt]; ok {
				found = append(found, what)
			}
		}
		sort.Strings(found)
		return found
	}

	// The control: a child handed the descriptors on purpose does report them.
	leaky := exec.Command(self, childArg, "fds")
	leaky.Env = []string{}
	leaky.ExtraFiles = []*os.File{secret, w}
	out, err := leaky.Output()
	must(t, err)
	var fds map[string]string
	must(t, json.Unmarshal(out, &fds))
	if got := holds(fds); !reflect.DeepEqual(got, []string{"the key file", "the pipe's write end"}) {
		t.Fatalf("the control child reports %v of the descriptors it was handed (%v)", got, fds)
	}

	m := manager(t)
	// Another child with pipes of its own is running meanwhile.
	other := run(t, m, SpawnOptions{Stdin: true}, "cat")
	for _, o := range []SpawnOptions{{}, {Stdin: true}} {
		p := run(t, m, o, "fds")
		fds = nil
		must(t, json.Unmarshal([]byte(output(t, p, Stdout)), &fds))
		if got := holds(fds); len(got) != 0 {
			t.Fatalf("the child holds %v", got)
		}
		if o.Stdin {
			if !strings.HasPrefix(fds["0"], "pipe:") {
				t.Fatalf("stdin is %q", fds["0"])
			}
		} else if fds["0"] != "/dev/null" {
			t.Fatalf("stdin is %q, want /dev/null", fds["0"])
		}
		if !strings.HasPrefix(fds["1"], "pipe:") || !strings.HasPrefix(fds["2"], "pipe:") || fds["1"] == fds["2"] {
			t.Fatalf("stdout is %q and stderr is %q", fds["1"], fds["2"])
		}
		// Its standard streams are the only pipes it holds (whatever else is open, its own
		// runtime opened).
		pipes := 0
		for fd, tgt := range fds {
			if strings.HasPrefix(tgt, "pipe:") && (fd == "0" || fd == "1" || fd == "2" || given[fd] != tgt) {
				pipes++
			}
		}
		if want := map[bool]int{false: 2, true: 3}[o.Stdin]; pipes != want {
			t.Fatalf("the child holds %d pipes, want %d: %v", pipes, want, fds)
		}
	}
	must(t, other.CloseStdin())
	// Had another child inherited its stdin pipe, this one would never see the end of it.
	if got := output(t, other, Stdout); got != "eof after 0\n" {
		t.Fatalf("the other child printed %q", got)
	}
}

func TestWorkingDirectory(t *testing.T) {
	m := manager(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	p := run(t, m, SpawnOptions{Cwd: dir}, "cwd")
	if got := strings.TrimSpace(output(t, p, Stdout)); got != dir {
		t.Fatalf("the child ran in %s, want %s", got, dir)
	}
	// A directory that is not there fails the spawn rather than running somewhere else.
	id := newID()
	_, err = m.Spawn(SpawnOptions{ID: id, Argv: stand("cwd"), Env: []string{}, Cwd: filepath.Join(dir, "missing")})
	wantCode(t, err, wire.CodeAgentError, "a missing working directory")
	if _, err := m.Get(id); err == nil {
		t.Fatal("the failed spawn is listed")
	}
}

func TestExitStatusAndOutput(t *testing.T) {
	m := manager(t)
	exits := make(chan *Process, 16)
	m.OnExit(func(p *Process) { exits <- p })

	for _, code := range []int{0, 3, 255} {
		p := run(t, m, SpawnOptions{}, "exit", strconv.Itoa(code))
		waitExit(t, p)
		if got, sig, exited := p.ExitStatus(); got != code || sig != "" || !exited {
			t.Fatalf("exit %d was recorded as %d %q %v", code, got, sig, exited)
		}
		// The two streams stay apart, and both end.
		if out, errOut := output(t, p, Stdout), output(t, p, Stderr); out != "out\n" || errOut != "err\n" {
			t.Fatalf("stdout %q, stderr %q", out, errOut)
		}
		if !reflect.DeepEqual(p.Streams(), []string{Stdout, Stderr}) || p.Ring(TTY) != nil {
			t.Fatalf("streams are %v", p.Streams())
		}
		if p.Running() {
			t.Fatal("an exited process is still running")
		}
		info := p.Info()
		if info.Running || wire.Val(info.ExitCode, -99) != int64(code) || info.ExitedAt == nil || info.PID != int64(p.PID) || info.Kind != KindProcess {
			t.Fatalf("info after exit %d: %+v", code, info)
		}
		if wire.Val(info.Offsets.Stdout, -1) != 4 || wire.Val(info.Offsets.Stderr, -1) != 4 || info.Offsets.Stdin != nil {
			t.Fatalf("offsets after exit: %+v", info.Offsets)
		}
		select {
		case got := <-exits:
			if got != p {
				t.Fatalf("the exit hook was given process %s", got.ID)
			}
		case <-time.After(patience):
			t.Fatal("the exit hook never ran")
		}
		// Signalling an exited process is a no-op: its pid may belong to someone else by now.
		must(t, p.Signal(syscall.SIGKILL))
	}

	// A running process has no exit status; a signalled one names the signal.
	for _, tc := range []struct {
		sig  syscall.Signal
		name string
	}{{syscall.SIGTERM, "TERM"}, {syscall.SIGKILL, "KILL"}, {syscall.SIGINT, "INT"}} {
		p := run(t, m, SpawnOptions{}, "wait")
		waitFor(t, p, Stdout, "ready\n")
		if code, sig, exited := p.ExitStatus(); exited || code != 0 || sig != "" || !p.Running() {
			t.Fatalf("a running process reports %d %q %v", code, sig, exited)
		}
		if info := p.Info(); !info.Running || info.ExitCode != nil || info.ExitedAt != nil {
			t.Fatalf("info while running: %+v", info)
		}
		must(t, p.Signal(tc.sig))
		waitExit(t, p)
		if code, sig, exited := p.ExitStatus(); code != -1 || sig != tc.name || !exited {
			t.Fatalf("after SIG%s: %d %q %v", tc.name, code, sig, exited)
		}
		if got := <-exits; got != p {
			t.Fatalf("the exit hook was given process %s", got.ID)
		}
	}
	select {
	case p := <-exits:
		t.Fatalf("the exit hook ran again for %s", p.ID)
	default:
	}
}

func TestABinaryThatCannotRun(t *testing.T) {
	dir := t.TempDir()
	notExec := filepath.Join(dir, "not-executable")
	must(t, os.WriteFile(notExec, []byte("#!/bin/sh\necho hi\n"), 0o644))
	garbage := filepath.Join(dir, "garbage")
	must(t, os.WriteFile(garbage, []byte("this is not a program\n"), 0o755))
	sub := filepath.Join(dir, "directory")
	must(t, os.Mkdir(sub, 0o755))
	t.Setenv("PATH", dir)

	m := manager(t)
	for _, tc := range []struct {
		what string
		argv []string
		code int
	}{
		{"a name on no PATH", []string{"outpost-no-such-tool"}, wire.CodeBadParams},
		{"a path that is not there", []string{filepath.Join(dir, "missing")}, wire.CodeBadParams},
		{"a file that is not executable", []string{notExec}, wire.CodeBadParams},
		{"a file that is not executable, by name", []string{"not-executable"}, wire.CodeBadParams},
		{"a directory", []string{sub}, wire.CodeBadParams},
		{"a directory, by name", []string{"directory"}, wire.CodeBadParams},
		{"a file the kernel will not run", []string{garbage}, wire.CodeAgentError},
		{"no argv", nil, wire.CodeBadParams},
		{"an empty argv", []string{}, wire.CodeBadParams},
		{"an empty command", []string{"", "arg"}, wire.CodeBadParams},
	} {
		for _, pty := range []*Size{nil, {Cols: 80, Rows: 24}} {
			_, err := m.Spawn(SpawnOptions{ID: "same", Argv: tc.argv, Env: []string{"PATH=" + dir}, PTY: pty})
			wantCode(t, err, tc.code, tc.what)
		}
	}
	_, err := m.Spawn(SpawnOptions{Argv: stand("exit", "0"), Env: []string{}})
	wantCode(t, err, wire.CodeBadParams, "no id")
	if got := m.List(); len(got) != 0 {
		t.Fatalf("%d processes listed after nothing but failures", len(got))
	}
	// A failed spawn does not use up its id.
	p := run(t, m, SpawnOptions{ID: "same"}, "exit", "0")
	waitExit(t, p)
}

// A command name is looked up on the child's PATH, as a shell in that environment would, and
// never in the current directory.
func TestTheChildsPATHDecidesWhichBinaryRuns(t *testing.T) {
	childs, agents, empty := t.TempDir(), t.TempDir(), t.TempDir()
	for _, dir := range []string{childs, agents} {
		must(t, os.Symlink(self, filepath.Join(dir, "tool")))
	}
	must(t, os.Symlink(self, filepath.Join(agents, "agent-only")))
	// Things on the child's PATH that have the right name and cannot run.
	decoys := t.TempDir()
	must(t, os.WriteFile(filepath.Join(decoys, "tool"), []byte("not executable"), 0o644))
	dirDecoy := t.TempDir()
	must(t, os.Mkdir(filepath.Join(dirDecoy, "tool"), 0o755))
	t.Setenv("PATH", agents)

	m := manager(t)
	for _, tc := range []struct {
		what, name, path, want string
	}{
		{"both have it", "tool", childs, filepath.Join(childs, "tool")},
		{"later on the child's PATH", "tool", empty + ":" + childs, filepath.Join(childs, "tool")},
		{"decoys come first", "tool", decoys + ":" + dirDecoy + "::" + childs, filepath.Join(childs, "tool")},
		{"only the agent has it", "agent-only", childs, filepath.Join(agents, "agent-only")},
		{"the child has no PATH", "tool", "", filepath.Join(agents, "tool")},
	} {
		env := []string{"PATH=" + tc.path}
		onChilds := "" // LookPath answers for the child's PATH only
		if strings.HasPrefix(tc.want, childs) {
			onChilds = tc.want
		}
		if got := LookPath(tc.name, env); got != onChilds {
			t.Fatalf("%s: LookPath found %q, want %q", tc.what, got, onChilds)
		}
		p := run(t, m, SpawnOptions{Argv: []string{tc.name, childArg, "argv"}, Env: env})
		if p.path != tc.want {
			t.Fatalf("%s: ran %s, want %s", tc.what, p.path, tc.want)
		}
		// The child still sees the name it was called by.
		var argv []string
		must(t, json.Unmarshal([]byte(output(t, p, Stdout)), &argv))
		if len(argv) != 3 || argv[0] != tc.name {
			t.Fatalf("%s: the child's argv is %q", tc.what, argv)
		}
	}
	if got := LookPath(filepath.Join(childs, "tool"), []string{"PATH=" + childs}); got != "" {
		t.Fatalf("LookPath resolved a name with a slash to %q", got)
	}

	// An empty PATH entry means the current directory to a shell. Not here, on either PATH.
	t.Chdir(childs)
	for _, agentPath := range []string{"", ":", ".", ".:" + empty} {
		t.Setenv("PATH", agentPath)
		for _, childPath := range []string{"", ":", "::" + empty + ":", empty} {
			env := []string{"PATH=" + childPath}
			if got := LookPath("tool", env); got != "" {
				t.Fatalf("LookPath with PATH=%q found %q in the current directory", childPath, got)
			}
			_, err := m.Spawn(SpawnOptions{ID: newID(), Argv: []string{"tool", childArg, "argv"}, Env: env})
			wantCode(t, err, wire.CodeBadParams, "a tool only in the current directory, PATH="+childPath+", agent PATH="+agentPath)
		}
	}
}

func TestAnIDNamesOneProcess(t *testing.T) {
	m := manager(t)
	exits := make(chan string, 64)
	m.OnExit(func(p *Process) { exits <- p.ID })

	p := run(t, m, SpawnOptions{ID: "one"}, "wait")
	_, err := m.Spawn(SpawnOptions{ID: "one", Argv: stand("exit", "0"), Env: []string{}})
	wantCode(t, err, wire.CodeConflict, "the id of a running process")
	must(t, p.Signal(syscall.SIGKILL))
	<-exits
	// Still taken once it has exited: a late reattach must find this process, not another.
	_, err = m.Spawn(SpawnOptions{ID: "one", Argv: stand("exit", "0"), Env: []string{}})
	wantCode(t, err, wire.CodeConflict, "the id of an exited process")
	if got, err := m.Get("one"); err != nil || got != p {
		t.Fatalf("Get after exit: %v", err)
	}
	_, err = m.Get("nobody")
	wantCode(t, err, wire.CodeNotFound, "an unknown id")

	// Many spawns of one id at once: one process.
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			_, err := m.Spawn(SpawnOptions{ID: "contested", Argv: stand("exit", "0"), Env: []string{}})
			results <- err
		})
	}
	wg.Wait()
	close(results)
	won := 0
	for err := range results {
		if err == nil {
			won++
			continue
		}
		wantCode(t, err, wire.CodeConflict, "losing the race for an id")
	}
	if won != 1 {
		t.Fatalf("%d spawns won the same id", won)
	}
	<-exits

	// Only the newest exited processes stay listed.
	m.KeepExited = 2
	for _, id := range []string{"a", "b", "c"} {
		run(t, m, SpawnOptions{ID: id}, "exit", "0")
		<-exits
	}
	for _, id := range []string{"one", "contested", "a"} {
		_, err := m.Get(id)
		wantCode(t, err, wire.CodeNotFound, "evicted process "+id)
	}
	var listed []string
	for _, p := range m.List() {
		listed = append(listed, p.ID)
	}
	if !reflect.DeepEqual(listed, []string{"b", "c"}) {
		t.Fatalf("listed after eviction: %v", listed)
	}
}

// A signal goes to the whole process group, so what the child started dies with it.
func TestASignalReachesEverythingTheChildStarted(t *testing.T) {
	for _, withPTY := range []bool{false, true} {
		m := manager(t)
		o := SpawnOptions{}
		stream := Stdout
		if withPTY {
			o.PTY, stream = &Size{Cols: 80, Rows: 24}, TTY
		}
		p := run(t, m, o, "tree", "wait")
		pid := grandchild(t, waitFor(t, p, stream, "grandchild ", "ready"))
		if pgid, err := syscall.Getpgid(pid); err != nil || pgid != p.PID {
			t.Fatalf("the grandchild is in group %d (%v), the child is %d", pgid, err, p.PID)
		}
		if pgid, _ := syscall.Getpgid(os.Getpid()); pgid == p.PID {
			t.Fatal("the child shares the agent's process group")
		}
		must(t, p.Signal(syscall.SIGKILL))
		waitExit(t, p)
		// The stream ends only when nothing holds its write end: the grandchild is gone too.
		output(t, p, stream)
		if _, sig, _ := p.ExitStatus(); sig != "KILL" {
			t.Fatalf("exit signal %q", sig)
		}
	}
}

func TestShutdown(t *testing.T) {
	t.Run("TERM ends what listens to it", func(t *testing.T) {
		m := manager(t)
		done := run(t, m, SpawnOptions{}, "exit", "0")
		waitExit(t, done)
		a, b := run(t, m, SpawnOptions{}, "wait"), run(t, m, SpawnOptions{PTY: &Size{Cols: 80, Rows: 24}}, "wait")
		waitFor(t, a, Stdout, "ready")
		waitFor(t, b, TTY, "ready")
		m.Shutdown(patience)
		for _, p := range []*Process{a, b} {
			if p.Running() {
				t.Fatalf("process %s is running after Shutdown returned", p.ID)
			}
			if _, sig, _ := p.ExitStatus(); sig != "TERM" {
				t.Fatalf("process %s ended with %q", p.ID, sig)
			}
		}
	})

	t.Run("KILL ends what does not", func(t *testing.T) {
		m := manager(t)
		stubborn, polite := run(t, m, SpawnOptions{}, "ignore"), run(t, m, SpawnOptions{}, "wait")
		waitFor(t, stubborn, Stdout, "ready")
		waitFor(t, polite, Stdout, "ready")
		m.Shutdown(200 * time.Millisecond)
		waitExit(t, stubborn)
		waitExit(t, polite)
		if _, sig, _ := stubborn.ExitStatus(); sig != "KILL" {
			t.Fatalf("the process ignoring TERM ended with %q", sig)
		}
		if _, sig, _ := polite.ExitStatus(); sig != "TERM" {
			t.Fatalf("the process honouring TERM ended with %q", sig)
		}
	})

	t.Run("nothing is left of a group whose leader went quietly", func(t *testing.T) {
		m := manager(t)
		p := run(t, m, SpawnOptions{}, "tree", "ignore")
		pid := grandchild(t, waitFor(t, p, Stdout, "grandchild ", "ready"))
		const grace = 300 * time.Millisecond
		m.Shutdown(grace)
		// The leader died on TERM. Its child ignored it and still holds stdout; only KILL to the
		// group ends it, and that is due once the grace period is over.
		if text, ended := read(t, p, Stdout, grace+3*time.Second, nil); !ended {
			t.Fatalf("pid %d, started by the child, is still running after Shutdown (stdout so far %q)", pid, text)
		}
	})
}

func TestStdin(t *testing.T) {
	m := manager(t)

	t.Run("none unless asked for", func(t *testing.T) {
		p := run(t, m, SpawnOptions{}, "cat")
		if p.HasStdin() {
			t.Fatal("a process spawned without stdin has one")
		}
		_, _, err := p.WriteStdin([]byte("x"), nil)
		wantCode(t, err, wire.CodeConflict, "writing to a process without stdin")
		wantCode(t, p.CloseStdin(), wire.CodeConflict, "closing a stdin that is not there")
		// The child reads end of file at once rather than waiting on the agent's own stdin.
		if got := output(t, p, Stdout); got != "eof after 0\n" {
			t.Fatalf("the child printed %q", got)
		}
		if p.Offsets().Stdin != nil {
			t.Fatal("a process without stdin reports a stdin offset")
		}
	})

	t.Run("each byte is written once", func(t *testing.T) {
		p := run(t, m, SpawnOptions{Stdin: true}, "cat")
		write := func(data string, offset *int64, wantApplied int, wantPos int64) {
			t.Helper()
			applied, pos, err := p.WriteStdin([]byte(data), offset)
			if err != nil || applied != wantApplied || pos != wantPos || p.StdinPos() != wantPos {
				t.Fatalf("write %q at %v: applied %d, position %d, %v", data, wire.Val(offset, -1), applied, pos, err)
			}
		}
		write("rm a\n", nil, 5, 5)
		write("rm a\n", wire.Ptr[int64](0), 0, 5)        // the same bytes again
		write("rm a\nrm b\n", wire.Ptr[int64](0), 5, 10) // again, with more after them
		write("b\n", wire.Ptr[int64](8), 0, 10)
		write("", wire.Ptr[int64](10), 0, 10)
		write("ls\n", wire.Ptr[int64](10), 3, 13)
		for _, bad := range []int64{14, 1 << 40, -1} {
			applied, pos, err := p.WriteStdin([]byte("never"), &bad)
			wantCode(t, err, wire.CodeBadParams, "an offset the stream has not reached")
			if applied != 0 || pos != 13 {
				t.Fatalf("a refused write applied %d bytes, position %d", applied, pos)
			}
		}
		if !p.HasStdin() || wire.Val(p.Offsets().Stdin, -1) != 13 {
			t.Fatalf("stdin offset %v", p.Offsets().Stdin)
		}
		must(t, p.CloseStdin())
		must(t, p.CloseStdin())
		if got := output(t, p, Stdout); got != "rm a\nrm b\nls\neof after 13\n" {
			t.Fatalf("the child read %q", got)
		}
		waitExit(t, p)
		_, _, err := p.WriteStdin([]byte("late"), nil)
		wantCode(t, err, wire.CodeConflict, "writing after stdin closed")
		if p.HasStdin() || p.StdinPos() != 13 {
			t.Fatal("stdin is still open after it was closed")
		}
	})

	t.Run("closed when the process exits", func(t *testing.T) {
		p := run(t, m, SpawnOptions{Stdin: true}, "exit", "0")
		waitExit(t, p)
		_, _, err := p.WriteStdin([]byte("late"), nil)
		wantCode(t, err, wire.CodeConflict, "writing to an exited process")
		if p.HasStdin() {
			t.Fatal("an exited process still has stdin")
		}
	})
}

func TestATerminal(t *testing.T) {
	m := manager(t)
	p := run(t, m, SpawnOptions{Kind: KindTerminal, PTY: &Size{Cols: 80, Rows: 24}, Env: []string{"TERM=dumb"}}, "tty")
	if !p.PTY || !reflect.DeepEqual(p.Streams(), []string{TTY}) || !p.HasStdin() || p.Ring(Stdout) != nil {
		t.Fatalf("a pty process has streams %v", p.Streams())
	}
	waitFor(t, p, TTY, "tty 80x24 TERM=dumb")
	must(t, p.Resize(132, 43))
	_, _, err := p.WriteStdin([]byte("hello\n"), nil)
	must(t, err)
	waitFor(t, p, TTY, `got "hello" at 132x43`)
	if info := p.Info(); !info.Pty || info.Kind != KindTerminal || info.Offsets.TTY == nil || info.Offsets.Stdout != nil || wire.Val(info.Offsets.Stdin, -1) != 6 {
		t.Fatalf("terminal info: %+v", info)
	}
	// Closing a terminal's input is ^D, which ends the child's read.
	must(t, p.CloseStdin())
	waitExit(t, p)
	if text := output(t, p, TTY); !strings.Contains(text, "eof") {
		t.Fatalf("the terminal showed %q", text)
	}
	if code, sig, _ := p.ExitStatus(); code != 0 || sig != "" {
		t.Fatalf("the terminal's child ended with %d %q", code, sig)
	}
	wantCode(t, p.Resize(80, 24), wire.CodeConflict, "resizing an exited terminal")

	plain := run(t, m, SpawnOptions{}, "wait")
	wantCode(t, plain.Resize(80, 24), wire.CodeConflict, "resizing a process without a pty")
}

// A resize may arrive just as the terminal's child exits. Only the race detector sees this one:
// nothing orders Resize's use of the pty's descriptor against the output pump closing it.
func TestResizingATerminalThatIsClosing(t *testing.T) {
	m := manager(t)
	p := run(t, m, SpawnOptions{PTY: &Size{Cols: 80, Rows: 24}}, "wait")
	waitFor(t, p, TTY, "ready")
	must(t, p.Resize(100, 30))
	must(t, p.Signal(syscall.SIGKILL))
	waitExit(t, p)
	output(t, p, TTY)
}

func TestIdleTerminalsAreClosed(t *testing.T) {
	m := manager(t)
	if got := m.SweepIdle(time.Now().Add(1000 * time.Hour)); got != nil {
		t.Fatalf("with no idle limit, the sweep closed %v", got)
	}
	m.TerminalIdle = time.Hour
	term := run(t, m, SpawnOptions{Kind: KindTerminal, PTY: &Size{Cols: 80, Rows: 24}}, "wait")
	proc := run(t, m, SpawnOptions{}, "wait")
	gone := run(t, m, SpawnOptions{Kind: KindTerminal, PTY: &Size{Cols: 80, Rows: 24}}, "exit", "0")
	waitFor(t, term, TTY, "ready")
	waitFor(t, proc, Stdout, "ready")
	waitExit(t, gone)

	// Not yet idle for the hour.
	if got := m.SweepIdle(time.Now().Add(59 * time.Minute)); got != nil {
		t.Fatalf("the sweep closed %v before the limit", got)
	}
	// Past it: only the terminal that is still running goes, and it goes as a closed terminal does.
	if got := m.SweepIdle(time.Now().Add(61 * time.Minute)); !reflect.DeepEqual(got, []string{term.ID}) {
		t.Fatalf("the sweep closed %v, want only %s", got, term.ID)
	}
	waitExit(t, term)
	if _, sig, _ := term.ExitStatus(); sig != "HUP" {
		t.Fatalf("the idle terminal ended with %q", sig)
	}
	if !proc.Running() {
		t.Fatal("the sweep ended a process that is not a terminal")
	}
	// Input counts as activity, so a terminal someone is typing into is not idle.
	busy := run(t, m, SpawnOptions{Kind: KindTerminal, PTY: &Size{Cols: 80, Rows: 24}}, "tty")
	waitFor(t, busy, TTY, "tty 80x24")
	typed := time.Now()
	_, _, err := busy.WriteStdin([]byte("x\n"), nil)
	must(t, err)
	if busy.LastActive().Before(typed) {
		t.Fatalf("last active %v is before the input at %v", busy.LastActive(), typed)
	}
	if got := m.SweepIdle(typed.Add(59 * time.Minute)); got != nil {
		t.Fatalf("the sweep closed %v, 59 minutes after input", got)
	}
}

func TestParseSignal(t *testing.T) {
	for in, want := range map[string]syscall.Signal{
		"": syscall.SIGTERM, "TERM": syscall.SIGTERM, "SIGTERM": syscall.SIGTERM, "term": syscall.SIGTERM, "sigterm": syscall.SIGTERM,
		"15": syscall.SIGTERM, "KILL": syscall.SIGKILL, "9": syscall.SIGKILL, "INT": syscall.SIGINT, "HUP": syscall.SIGHUP,
		"QUIT": syscall.SIGQUIT, "USR1": syscall.SIGUSR1, "USR2": syscall.SIGUSR2, "SIGWINCH": syscall.SIGWINCH,
		"STOP": syscall.SIGSTOP, "CONT": syscall.SIGCONT, "1": syscall.SIGHUP, "64": syscall.Signal(64),
	} {
		got, err := ParseSignal(in)
		if err != nil || got != want {
			t.Fatalf("ParseSignal(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	// Signal 0 only probes, and a negative number would flip which processes kill reaches.
	for _, in := range []string{"0", "-9", "-1", "65", "1000000", "9 ", " 9", "TERM;KILL", "SIG", "NOPE", "9.0", "0x9", "SIGSIGTERM"} {
		if got, err := ParseSignal(in); err == nil {
			t.Fatalf("ParseSignal(%q) = %d, want an error", in, got)
		} else {
			wantCode(t, err, wire.CodeBadParams, "signal "+in)
		}
	}
	for name, sig := range signals {
		if signalName(sig) != name {
			t.Fatalf("signal %d is named %q, want %q", sig, signalName(sig), name)
		}
	}
	if got := signalName(syscall.SIGSEGV); got != strconv.Itoa(int(syscall.SIGSEGV)) {
		t.Fatalf("an unnamed signal is reported as %q", got)
	}
}
