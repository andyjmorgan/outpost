//go:build windows

package conpty

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func cmdExe(t *testing.T) string {
	t.Helper()
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "cmd.exe")
}

// output reads the console to its end in the background, and reports what came out.
type output struct {
	buf  bytes.Buffer
	done chan struct{}
}

func drain(c *Console) *output {
	o := &output{done: make(chan struct{})}
	go func() {
		defer close(o.done)
		_, _ = io.Copy(&o.buf, c)
	}()
	return o
}

// finish waits for the program, hangs the console up and returns everything it printed.
func (o *output) finish(t *testing.T, c *Console) string {
	t.Helper()
	exited := make(chan error, 1)
	go func() {
		_, err := c.Process.Wait()
		exited <- err
	}()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("waiting for the program: %v", err)
		}
	case <-time.After(20 * time.Second):
		_ = c.Process.Kill()
		t.Fatal("the program did not exit")
	}
	c.Hangup()
	select {
	case <-o.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the output did not end after the hangup")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("closing: %v", err)
	}
	return o.buf.String()
}

// A program's output comes out of the console, with the folder and environment it was given.
func TestAProgramPrintsToTheConsole(t *testing.T) {
	dir := t.TempDir()
	c, err := Start(cmdExe(t), []string{"cmd.exe", "/d", "/c", "echo %OUTPOST_CONPTY_TEST% & cd"}, dir,
		[]string{"OUTPOST_CONPTY_TEST=said-by-the-program"}, 200, 30)
	if err != nil {
		t.Fatal(err)
	}
	got := drain(c).finish(t, c)
	if !strings.Contains(got, "said-by-the-program") {
		t.Errorf("the environment did not arrive: %q", got)
	}
	if !strings.Contains(strings.ToLower(got), strings.ToLower(filepath.Base(dir))) {
		t.Errorf("the program did not start in %s: %q", dir, got)
	}
}

// What is written to the console is typed into the program, and the console can be resized
// while it runs.
func TestTypingReachesTheProgram(t *testing.T) {
	c, err := Start(cmdExe(t), []string{"cmd.exe", "/d", "/q"}, "", nil, 120, 30)
	if err != nil {
		t.Fatal(err)
	}
	out := drain(c)
	if err := c.Resize(100, 40); err != nil {
		t.Errorf("resize: %v", err)
	}
	// The answer is computed, so it is the program's output and not the echo of what was typed.
	if _, err := c.Write([]byte("set /a 6000+789\r\nexit\r\n")); err != nil {
		t.Fatal(err)
	}
	if got := out.finish(t, c); !strings.Contains(got, "6789") {
		t.Errorf("the program did not answer: %q", got)
	}
	if err := c.Resize(80, 24); err == nil {
		t.Error("a closed console was resized")
	}
}

func TestAProgramThatIsNotThere(t *testing.T) {
	if _, err := Start(filepath.Join(t.TempDir(), "none.exe"), []string{"none.exe"}, "", nil, 80, 24); err == nil {
		t.Fatal("started a program that does not exist")
	}
}
