package agent

import (
	"bufio"
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// shapeLog records the outline of every message shape an adapter did not know, once each, in
// <state>/shapes.jsonl. An outline is key paths and value types and never a value, so it holds
// nothing from a session. This is the local half of the shape flywheel (docs/contract.md,
// section 13); clients read the file through shapes.list.
//
// Each line carries the agent version that recorded it and when, so a report says which build
// met the shape rather than which build happens to pass it on. A shape is recorded once per agent
// version: a shape that still turns up after an upgrade gets a fresh line under the new version,
// and one that was fixed stops gaining lines.
type shapeLog struct {
	mu      sync.Mutex
	path    string
	version string
	seen    map[string]bool // version, where and outline; nil until the file has been read
	now     func() time.Time
}

// outline replaces every value in v with the name of its type.
func outline(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = outline(val)
		}
		return out
	case []any:
		if len(x) == 0 {
			return []any{}
		}
		return []any{outline(x[0])}
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	default:
		return "null"
	}
}

func (s *shapeLog) record(where string, raw json.RawMessage) {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return
	}
	shape, _ := json.Marshal(outline(v)) // map keys are sorted, so equal shapes are equal bytes
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		// What earlier runs recorded, so a restart does not write the same line again.
		s.seen = map[string]bool{}
		for _, sh := range s.read() {
			s.seen[shapeKey(sh.AgentVersion, sh.Where, sh.Shape)] = true
		}
	}
	key := shapeKey(s.version, where, shape)
	if s.seen[key] {
		return
	}
	s.seen[key] = true
	log.Printf("unknown shape: %s (recorded in %s)", where, s.path)
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	line, _ := json.Marshal(Shape{Where: where, Shape: shape, AgentVersion: s.version, RecordedAt: now().UTC().Format(time.RFC3339Nano)})
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

// shapeKey identifies a recorded outline for one agent version. The outline is compacted first,
// so a line read back from the file matches the bytes record would write.
func shapeKey(version, where string, shape json.RawMessage) string {
	var v any
	if json.Unmarshal(shape, &v) == nil {
		shape, _ = json.Marshal(v)
	}
	return version + "\x00" + where + "\x00" + string(shape)
}

// Shape is one recorded outline: where it turned up, its structure, and the agent version that
// recorded it and when. Lines written before those two were kept have neither.
type Shape struct {
	Where        string          `json:"where"`
	Shape        json.RawMessage `json:"shape"`
	AgentVersion string          `json:"agentVersion,omitempty"`
	RecordedAt   string          `json:"recordedAt,omitempty"`
}

const maxShapes = 500

// list reads the recorded outlines back, newest last.
func (s *shapeLog) list() []Shape {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.read()
	if len(out) > maxShapes {
		out = out[len(out)-maxShapes:]
	}
	return out
}

// read returns every line of the file. The caller holds mu.
func (s *shapeLog) read() []Shape {
	out := []Shape{}
	f, err := os.Open(s.path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var sh Shape
		if json.Unmarshal(sc.Bytes(), &sh) == nil && sh.Where != "" {
			out = append(out, sh)
		}
	}
	return out
}

// register serves shapes.list: the outlines this machine has recorded. A client whose account
// has chosen to share them passes them on; the machine never sends them anywhere itself.
func (s *shapeLog) register(r *rpc.Router) {
	r.Handle(wire.MethodShapesList, func(*rpc.Call) (any, error) {
		return wire.ShapesListResult{Shapes: wire.Each(s.list(), func(sh Shape) wire.RecordedShape {
			return wire.RecordedShape{Where: sh.Where, Shape: sh.Shape, AgentVersion: wire.Opt(sh.AgentVersion), RecordedAt: wire.Opt(sh.RecordedAt)}
		})}, nil
	}, false)
}
