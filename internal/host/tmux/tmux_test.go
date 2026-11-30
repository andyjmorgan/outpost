package tmux

import (
	"testing"
)

func TestParseSortsNewestFirstAndSkipsJunk(t *testing.T) {
	out := "1\t0\t1794771000\t1794770000\tolder\n" +
		"3\t2\t1794771627\t1794771600\tmain work\n" +
		"not a line\n" +
		"x\t0\t1\t1\tbadwindows\n" +
		"2\t1\t1794771627\t1794771500\twith\ttab\n\n"
	got := Parse(out)
	if len(got) != 3 {
		t.Fatalf("parsed %d: %+v", len(got), got)
	}
	// Same activity: by name; a tab in the name survives (the name is the last field).
	if got[0].Name != "main work" || got[1].Name != "with\ttab" || got[2].Name != "older" {
		t.Fatalf("order: %q %q %q", got[0].Name, got[1].Name, got[2].Name)
	}
	if got[0].Windows != 3 || got[0].Attached != 2 || got[0].Activity != "2026-11-15T19:40:27Z" ||
		got[0].Created == nil || *got[0].Created != "2026-11-15T19:40:00Z" {
		t.Fatalf("fields: %+v", got[0])
	}
	if s := Parse(""); s == nil || len(s) != 0 {
		t.Fatalf("empty output: %+v", s)
	}
}

func TestNoServerMessages(t *testing.T) {
	for _, msg := range []string{
		"no server running on /tmp/tmux-1000/default\n",
		"error connecting to /tmp/tmux-1000/shape-test-1 (No such file or directory)\n",
	} {
		if !NoServer(msg) {
			t.Errorf("not a no-server message: %q", msg)
		}
	}
	if NoServer("unknown option -- z\n") {
		t.Error("a real error read as no server")
	}
}
