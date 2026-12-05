//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShapeLinesCarryTheRecordingVersionOncePerVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shapes.jsonl")
	// A line from before lines were stamped stays readable.
	if err := os.WriteFile(path, []byte(`{"where":"claude old","shape":{"a":"string"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return at }
	v1 := &shapeLog{path: path, version: "v0.1.1", now: clock}
	v1.record("claude new", json.RawMessage(`{"b":1,"a":"x"}`))
	v1.record("claude new", json.RawMessage(`{"a":"y","b":2}`)) // the same outline
	// A restart on the same version does not write it again; an upgrade does.
	(&shapeLog{path: path, version: "v0.1.1", now: clock}).record("claude new", json.RawMessage(`{"a":"z","b":3}`))
	(&shapeLog{path: path, version: "v0.1.2", now: clock}).record("claude new", json.RawMessage(`{"a":"z","b":3}`))

	got := v1.list()
	if len(got) != 3 {
		raw, _ := os.ReadFile(path)
		t.Fatalf("lines: %d\n%s", len(got), raw)
	}
	if got[0].Where != "claude old" || got[0].AgentVersion != "" || got[0].RecordedAt != "" {
		t.Fatalf("old line: %+v", got[0])
	}
	for i, v := range []string{"v0.1.1", "v0.1.2"} {
		sh := got[i+1]
		if sh.Where != "claude new" || string(sh.Shape) != `{"a":"string","b":"number"}` || sh.AgentVersion != v || sh.RecordedAt != "2026-12-03T09:00:00Z" {
			t.Fatalf("line %d: %+v", i+1, sh)
		}
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), `"x"`) {
		t.Fatalf("a value reached the file: %s", raw)
	}
}
