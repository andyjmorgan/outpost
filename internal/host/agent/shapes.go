package agent

import (
	"encoding/json"
	"log"
	"os"
	"sync"
)

// shapeLog records the outline of every message shape an adapter did not know, once each, in
// <state>/shapes.jsonl. An outline is key paths and value types and never a value, so it holds
// nothing from a session. This is the local half of the shape flywheel (docs/contract.md,
// section 13); `outpost-host shapes` prints the file.
type shapeLog struct {
	mu   sync.Mutex
	path string
	seen map[string]bool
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
	key := where + "\x00" + string(shape)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen[key] {
		return
	}
	s.seen[key] = true
	log.Printf("unknown shape: %s (recorded in %s)", where, s.path)
	line, _ := json.Marshal(map[string]any{"where": where, "shape": json.RawMessage(shape)})
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}
