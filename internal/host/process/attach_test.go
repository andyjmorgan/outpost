//go:build unix

package process

import (
	"syscall"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func finished(t *testing.T, a *Attachment) {
	t.Helper()
	select {
	case <-a.Finished():
	case <-time.After(patience):
		t.Fatal("the attachment never finished")
	}
}

func TestOutputThenExitReachTheConnection(t *testing.T) {
	m := manager(t)
	c := newConn()
	mux := channel.NewMux(c)
	p := run(t, m, SpawnOptions{}, "exit", "3")
	att, err := p.Attach(mux, nil)
	must(t, err)
	chans := att.Channels()
	if chans.Stdout == nil || chans.Stderr == nil || chans.Stdin != nil || chans.TTY != nil {
		t.Fatalf("channels of a process without stdin: %+v", chans)
	}
	if !p.Attached() || mux.Len() != 2 {
		t.Fatalf("attached %v with %d channels", p.Attached(), mux.Len())
	}
	// Nothing is sent before Start: the answer naming the channels goes first.
	waitExit(t, p)
	output(t, p, Stdout)
	if got := c.all(); len(got) != 0 {
		t.Fatalf("output was sent before the attachment started: %s", c.summary())
	}
	att.Start()
	att.Start() // a second Start does nothing
	finished(t, att)

	out, errOut := c.stream(t, chans.Stdout), c.stream(t, chans.Stderr)
	if out.data != "out\n" || !out.eof || out.eofAt != 4 || out.base != 0 || out.failed != "" {
		t.Fatalf("stdout carried %+v", out)
	}
	if errOut.data != "err\n" || !errOut.eof || errOut.eofAt != 4 || errOut.failed != "" {
		t.Fatalf("stderr carried %+v", errOut)
	}
	exits := c.exits()
	if len(exits) != 1 || exits[0].ID != p.ID || exits[0].ExitCode != 3 || exits[0].Signal != nil || exits[0].PID != int64(p.PID) ||
		wire.Val(exits[0].Offsets.Stdout, -1) != 4 || wire.Val(exits[0].Offsets.Stderr, -1) != 4 {
		t.Fatalf("process.exited: %+v", exits)
	}
	// The exit is reported after both streams ended, and it is the last thing said.
	if last := c.all(); last[len(last)-1].method != wire.MethodProcessExited {
		t.Fatalf("the connection carried %s", c.summary())
	}
	if p.Attached() || mux.Len() != 0 {
		t.Fatalf("after the exit: attached %v, %d channels open", p.Attached(), mux.Len())
	}

	// A signal is named in the report.
	c2 := newConn()
	killed := run(t, m, SpawnOptions{}, "wait")
	att, err = killed.Attach(channel.NewMux(c2), nil)
	must(t, err)
	att.Start()
	c2.until(t, "the child's first output", func() bool { return c2.stream(t, att.Channels().Stdout).data == "ready\n" })
	must(t, killed.Signal(syscall.SIGKILL))
	finished(t, att)
	if exits := c2.exits(); len(exits) != 1 || exits[0].ExitCode != -1 || wire.Val(exits[0].Signal, "") != "KILL" {
		t.Fatalf("process.exited after a kill: %+v", exits)
	}
}

func TestInputArrivesOnceThroughTheStdinChannel(t *testing.T) {
	m := manager(t)
	c := newConn()
	mux := channel.NewMux(c)
	p := run(t, m, SpawnOptions{Stdin: true}, "cat")
	att, err := p.Attach(mux, nil)
	must(t, err)
	chans := att.Channels()
	if chans.Stdin == nil {
		t.Fatal("no stdin channel")
	}
	att.Start()
	send := func(offset int64, s string) {
		mux.HandleData(wire.StreamDataParams{Channel: *chans.Stdin, Offset: offset, Data: b64(s)})
	}
	acked := func(n int64) {
		t.Helper()
		c.until(t, "stdin to be acknowledged", func() bool { return c.stream(t, chans.Stdin).acked == n })
	}
	send(0, "rm a\n")
	acked(5)
	send(0, "rm a\n") // a client resending after it lost track
	send(2, " a\nrm b\n")
	acked(10)
	// Input aimed at an output channel fails that channel and never reaches the child. The
	// other channels of the attachment carry on.
	mux.HandleData(wire.StreamDataParams{Channel: *chans.Stderr, Offset: 0, Data: b64("rm c\n")})
	if st := c.stream(t, chans.Stderr); st.failed == "" || mux.Get(*chans.Stderr) != nil {
		t.Fatalf("stderr after being sent input: %+v", st)
	}
	send(10, "ls\n")
	acked(13)
	if p.StdinPos() != 13 {
		t.Fatalf("the child was written %d bytes", p.StdinPos())
	}
	mux.HandleEOF(wire.StreamEOFParams{Channel: *chans.Stdin, Offset: 13})
	finished(t, att)
	waitExit(t, p)
	if got := c.stream(t, chans.Stdout); got.data != "rm a\nrm b\nls\neof after 13\n" || !got.eof {
		t.Fatalf("the child read %+v", got)
	}
	if code, _, _ := p.ExitStatus(); code != 0 {
		t.Fatalf("the child exited with %d", code)
	}
}

// A process is not tied to the socket that started it: when the connection goes the attachment
// ends, nothing is killed, and the next connection can pick the output up from any offset.
func TestAProcessOutlivesItsConnection(t *testing.T) {
	m := manager(t)
	c := newConn()
	mux := channel.NewMux(c)
	p := run(t, m, SpawnOptions{Stdin: true}, "cat")
	att, err := p.Attach(mux, nil)
	must(t, err)
	att.Start()
	mux.HandleData(wire.StreamDataParams{Channel: *att.Channels().Stdin, Offset: 0, Data: b64("one\n")})
	c.until(t, "the echo", func() bool { return c.stream(t, att.Channels().Stdout).data == "one\n" })
	mux.Close()
	finished(t, att)
	if !p.Running() || !p.HasStdin() {
		t.Fatal("closing the connection ended the process or its input")
	}
	if p.Attached() || p.Info().Attached {
		t.Fatal("the process still counts as attached to a closed connection")
	}
	if len(c.exits()) != 0 {
		t.Fatal("process.exited was sent for a running process")
	}
	// An attachment cannot be made on the dead connection.
	if _, err := p.Attach(mux, nil); err == nil {
		t.Fatal("attached to a closed connection")
	}

	// The next connection replays from where the client says it had got to, and is told where
	// stdin stands, so input it sends again is not applied again.
	c2 := newConn()
	mux2 := channel.NewMux(c2)
	att, err = p.Attach(mux2, &wire.ProcessOffsets{Stdout: wire.Ptr[int64](2)})
	must(t, err)
	if o := att.Offsets(); wire.Val(o.Stdout, -1) != 2 || wire.Val(o.Stderr, -1) != 0 || wire.Val(o.Stdin, -1) != 4 {
		t.Fatalf("offsets of the new attachment: %+v", o)
	}
	att.Start()
	in := att.Channels().Stdin
	mux2.HandleData(wire.StreamDataParams{Channel: *in, Offset: 0, Data: b64("one\ntwo\n")})
	mux2.HandleEOF(wire.StreamEOFParams{Channel: *in, Offset: 8})
	finished(t, att)
	if got := c2.stream(t, att.Channels().Stdout); got.base != 2 || got.data != "e\ntwo\neof after 8\n" || !got.eof {
		t.Fatalf("the second connection saw %+v", got)
	}
	if exits := c2.exits(); len(exits) != 1 || exits[0].ExitCode != 0 || wire.Val(exits[0].Offsets.Stdin, -1) != 8 {
		t.Fatalf("process.exited on the second connection: %+v", exits)
	}
}

// One connection at a time: when a second attaches, the first one's channels fail and carry
// nothing more in either direction.
func TestReattachingTakesTheProcessFromTheEarlierConnection(t *testing.T) {
	m := manager(t)
	first, second := newConn(), newConn()
	mux1, mux2 := channel.NewMux(first), channel.NewMux(second)
	p := run(t, m, SpawnOptions{Stdin: true}, "cat")

	old, err := p.Attach(mux1, nil)
	must(t, err)
	old.Start()
	oldChans := old.Channels()
	mux1.HandleData(wire.StreamDataParams{Channel: *oldChans.Stdin, Offset: 0, Data: b64("one\n")})
	first.until(t, "the echo on the first connection", func() bool { return first.stream(t, oldChans.Stdout).data == "one\n" })

	att, err := p.Attach(mux2, &wire.ProcessOffsets{Stdout: wire.Ptr[int64](4)})
	must(t, err)
	finished(t, old)
	for name, id := range map[string]*int64{"stdout": oldChans.Stdout, "stderr": oldChans.Stderr, "stdin": oldChans.Stdin} {
		if mux1.Get(*id) != nil {
			t.Fatalf("the first connection's %s channel is still open", name)
		}
	}
	if mux1.Len() != 0 {
		t.Fatalf("%d channels left on the first connection", mux1.Len())
	}
	att.Start()
	chans := att.Channels()
	if *chans.Stdin == *oldChans.Stdin || *chans.Stdout == *oldChans.Stdout {
		t.Fatal("the new attachment reuses a channel id")
	}

	// The first connection is still up, and still talking. None of it reaches the child.
	before := len(first.all())
	mux1.HandleData(wire.StreamDataParams{Channel: *oldChans.Stdin, Offset: 4, Data: b64("from the old connection\n")})
	mux1.HandleEOF(wire.StreamEOFParams{Channel: *oldChans.Stdin, Offset: 28})
	mux2.HandleData(wire.StreamDataParams{Channel: *chans.Stdin, Offset: 4, Data: b64("two\n")})
	mux2.HandleEOF(wire.StreamEOFParams{Channel: *chans.Stdin, Offset: 8})
	finished(t, att)
	if got := second.stream(t, chans.Stdout); got.data != "two\neof after 8\n" || got.base != 4 || !got.eof {
		t.Fatalf("the second connection saw %+v", got)
	}
	if exits := second.exits(); len(exits) != 1 || exits[0].ExitCode != 0 {
		t.Fatalf("process.exited on the second connection: %+v", exits)
	}
	// And nothing more went to the first: no output, no exit report.
	if got := first.all(); len(got) != before || len(first.exits()) != 0 {
		t.Fatalf("the first connection was sent more after losing the process: %s", first.summary())
	}
	if got := first.stream(t, oldChans.Stdout); got.data != "one\n" || got.eof {
		t.Fatalf("the first connection's stdout: %+v", got)
	}
}

// The connection that loses a process is told so on each of its channels (stream.error
// "reattached"), rather than being left waiting on channels that have quietly stopped.
func TestTheEarlierConnectionIsToldItWasReplaced(t *testing.T) {
	m := manager(t)
	p := run(t, m, SpawnOptions{}, "wait")
	waitFor(t, p, Stdout, "ready")
	var prev *Attachment
	var prevConn *conn
	for i := range 500 {
		c := newConn()
		att, err := p.Attach(channel.NewMux(c), nil)
		must(t, err)
		att.Start()
		if prev != nil {
			finished(t, prev)
			for name, id := range map[string]*int64{"stdout": prev.Channels().Stdout, "stderr": prev.Channels().Stderr} {
				if st := prevConn.stream(t, id); st.failed != "reattached" {
					t.Fatalf("round %d: the replaced connection's %s channel ended without a word: %+v", i, name, st)
				}
			}
		}
		prev, prevConn = att, c
	}
}

func TestAttachRefusesOffsetsItCannotReplay(t *testing.T) {
	m := manager(t)
	m.RingBytes = 64
	p := run(t, m, SpawnOptions{}, "fill", "1000")
	waitExit(t, p)
	output(t, p, Stdout)
	first, end, _ := p.Ring(Stdout).Bounds()
	if end != 1000 || first == 0 || first > 1000-64+8 {
		t.Fatalf("the ring holds %d to %d", first, end)
	}
	mux := channel.NewMux(newConn())
	for _, tc := range []struct {
		what   string
		stdout int64
		code   int
	}{
		{"an offset already dropped", 0, wire.CodeConflict},
		{"an offset just before the oldest byte", first - 1, wire.CodeConflict},
		{"a negative offset", -1, wire.CodeConflict},
		{"an offset past the end", 1001, wire.CodeBadParams},
		{"an offset far past the end", 1 << 50, wire.CodeBadParams},
	} {
		_, err := p.Attach(mux, &wire.ProcessOffsets{Stdout: &tc.stdout})
		wantCode(t, err, tc.code, tc.what)
		if mux.Len() != 0 || p.Attached() {
			t.Fatalf("%s left %d channels open", tc.what, mux.Len())
		}
	}
	_, err := p.Attach(mux, &wire.ProcessOffsets{Stdout: wire.Ptr(first), Stderr: wire.Ptr[int64](1)})
	wantCode(t, err, wire.CodeBadParams, "a stderr offset past the end")

	// What is still buffered replays exactly.
	c := newConn()
	att, err := p.Attach(channel.NewMux(c), &wire.ProcessOffsets{Stdout: wire.Ptr(first)})
	must(t, err)
	att.Start()
	finished(t, att)
	want := "0123456789"
	got := c.stream(t, att.Channels().Stdout)
	if got.base != first || int64(len(got.data)) != end-first || !got.eof || got.eofAt != end {
		t.Fatalf("replay from %d: %d bytes from %d, eof %v at %d", first, len(got.data), got.base, got.eof, got.eofAt)
	}
	for i := range got.data {
		if got.data[i] != want[(int(first)+i)%10] {
			t.Fatalf("byte %d of the replay is %q", int(first)+i, got.data[i])
		}
	}
}
