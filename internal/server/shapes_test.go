package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func sharedShapes(t *testing.T, h *harness, owner string) []ReportedShape {
	t.Helper()
	_, body := h.do("GET", "/api/v1/shapes", owner, "")
	var got struct{ Shapes []ReportedShape }
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return got.Shapes
}

func TestOneOutlineIsOneRowHoweverItIsSpelled(t *testing.T) {
	h := newHarness(t)
	h.do("PUT", "/api/v1/preferences", "web:alice", `{"shapeTelemetry":true}`)
	spellings := []string{
		`{"type":"string","depth":"number","parts":[{"id":"string"}]}`,
		`{"parts":[{"id":"string"}],"depth":"number","type":"string"}`,
		"{ \"depth\" : \"number\",\n  \"type\": \"string\",\t\"parts\": [ { \"id\": \"string\" } ] }",
	}
	for _, sp := range spellings {
		if code, body := h.do("POST", "/api/v1/shapes", "web:alice", `{"shapes":[{"where":"item hologram","shape":`+sp+`}]}`); code != 200 || !strings.Contains(body, `"recorded":1`) {
			t.Fatalf("reporting %s: %d %s", sp, code, body)
		}
	}
	got := sharedShapes(t, h, "web:alice")
	if len(got) != 1 {
		t.Fatalf("one outline became %d rows: %+v", len(got), got)
	}
	if want := `{"depth":"number","parts":[{"id":"string"}],"type":"string"}`; string(got[0].Shape) != want {
		t.Fatalf("stored outline %s, want %s", got[0].Shape, want)
	}
	if got[0].ID != shapeID("item hologram", got[0].Shape) {
		t.Fatalf("id %s is not the canonical outline's", got[0].ID)
	}
}

func TestRowsCarryTheRecordingVersionAndReReportsChangeNothing(t *testing.T) {
	h := newHarness(t)
	h.do("PUT", "/api/v1/preferences", "web:alice", `{"shapeTelemetry":true}`)
	// What a machine's shapes.jsonl holds: one line from before lines were stamped, then the same
	// outline recorded by two agent versions.
	file := `{"agentVersion":"v9.9.9","shapes":[
		{"where":"claude system/informational","shape":{"type":"string"}},
		{"where":"claude control_request","shape":{"x":"string"},"agentVersion":"v0.1.100","recordedAt":"2026-11-30T10:00:00Z"},
		{"where":"claude control_request","shape":{"x":"string"},"agentVersion":"v0.1.200","recordedAt":"2026-12-01T10:00:00.5Z"}]}`
	for range 3 { // three page loads
		if code, _ := h.do("POST", "/api/v1/shapes", "web:alice", file); code != 200 {
			t.Fatalf("report: %d", code)
		}
	}
	byWhere := map[string]ReportedShape{}
	for _, s := range sharedShapes(t, h, "web:alice") {
		byWhere[s.Where] = s
	}
	if len(byWhere) != 2 {
		t.Fatalf("rows: %+v", byWhere)
	}
	old := byWhere["claude system/informational"]
	if old.Count != 1 || old.AgentVersion != "" {
		t.Fatalf("an unstamped line: count %d version %q; the reporter's version is not the recorder's", old.Count, old.AgentVersion)
	}
	cr := byWhere["claude control_request"]
	first, _ := time.Parse(time.RFC3339, "2026-11-30T10:00:00Z")
	last, _ := time.Parse(time.RFC3339Nano, "2026-12-01T10:00:00.5Z")
	if cr.Count != 2 || cr.AgentVersion != "v0.1.200" || !cr.FirstSeen.Equal(first) || !cr.LastSeen.Equal(last) {
		t.Fatalf("two recordings: %+v", cr)
	}
	// An older recording arriving late (another machine) counts, but does not take the version.
	h.do("POST", "/api/v1/shapes", "web:alice", `{"shapes":[{"where":"claude control_request","shape":{"x":"string"},"agentVersion":"v0.1.50","recordedAt":"2026-11-01T00:00:00Z"}]}`)
	for _, s := range sharedShapes(t, h, "web:alice") {
		if s.Where == "claude control_request" && (s.Count != 3 || s.AgentVersion != "v0.1.200" || !s.FirstSeen.Before(first)) {
			t.Fatalf("a late, older recording: %+v", s)
		}
	}
	// An unstamped line of the same outline (a machine on an older agent) counts once and leaves
	// the version alone.
	unstamped := `{"shapes":[{"where":"claude control_request","shape":{"x":"string"}}]}`
	h.do("POST", "/api/v1/shapes", "web:alice", unstamped)
	h.do("POST", "/api/v1/shapes", "web:alice", unstamped)
	for _, s := range sharedShapes(t, h, "web:alice") {
		if s.Where == "claude control_request" && (s.Count != 4 || s.AgentVersion != "v0.1.200") {
			t.Fatalf("an unstamped line after stamped ones: %+v", s)
		}
	}
}

func TestCollapseKeepsOneRowPerOutline(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rows := []storedShape{
		{Owner: "a", ID: "x1", Where: "w", Shape: json.RawMessage(`{"b":"string","a":"number"}`), AgentVersion: "v2", FirstSeen: t0.Add(time.Hour), LastSeen: t0.Add(5 * time.Hour)},
		{Owner: "a", ID: "x2", Where: "w", Shape: json.RawMessage(`{"a": "number", "b": "string"}`), AgentVersion: "v1", FirstSeen: t0, LastSeen: t0.Add(2 * time.Hour)},
		{Owner: "a", ID: "x3", Where: "w", Shape: json.RawMessage(`{"a":"number","b":"string"}`), AgentVersion: "v3", FirstSeen: t0.Add(2 * time.Hour), LastSeen: t0.Add(9 * time.Hour)},
		{Owner: "a", ID: "y", Where: "other", Shape: json.RawMessage(`{"a":"number","b":"string"}`), FirstSeen: t0, LastSeen: t0},
		{Owner: "b", ID: "x1", Where: "w", Shape: json.RawMessage(`{"a":"number","b":"string"}`), FirstSeen: t0, LastSeen: t0},
	}
	got := collapse(rows)
	if len(got) != 3 {
		t.Fatalf("rows: %+v", got)
	}
	var w ReportedShape
	for _, c := range got {
		if c.Owner == "a" && c.Row.Where == "w" {
			w = c.Row
		}
	}
	if w.ID != shapeID("w", json.RawMessage(`{"a":"number","b":"string"}`)) || string(w.Shape) != `{"a":"number","b":"string"}` ||
		w.Count != 1 || !w.FirstSeen.Equal(t0) || !w.LastSeen.Equal(t0.Add(9*time.Hour)) || w.AgentVersion != "v1" {
		t.Fatalf("collapsed: %+v", w)
	}
}
