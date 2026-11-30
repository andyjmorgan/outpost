package registry

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Transcript reading limits (as claude_shim.py).
const (
	headBytes     = 256 * 1024
	tailBytes     = 256 * 1024
	TextLimit     = 4000
	HistoryBudget = 1024 * 1024
)

// The CLI's own bookkeeping (a slash command and its local output, the notification it injects
// when a background task ends and it wakes itself), not a prompt.
var noise = []string{"<command-name>", "<command-message>", "<local-command-", "<command-args>", "<task-notification>"}

func isNoise(s string) bool {
	for _, n := range noise {
		if strings.HasPrefix(s, n) {
			return true
		}
	}
	return false
}

func cutRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func decode(line []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	return v, true
}

// transcriptCache holds TranscriptInfo's last read of each path, keyed by its size and mtime:
// hostList and every session view read the transcripts on each call.
var transcriptCache = struct {
	sync.Mutex
	m map[string]cachedInfo
}{m: map[string]cachedInfo{}}

type cachedInfo struct {
	size int64
	mod  time.Time
	info wire.ClaudeHostSession
}

// TranscriptInfo reads cwd, CLI version, git branch, the first prompt and the title of a
// transcript (its head, and a bounded tail for the latest title). Lines that are not JSON, or
// shapes it does not know, are skipped. Summary carries the title (custom-title, then ai-title,
// then summary, the latest of each); Preview the first real prompt. Reads are cached by path,
// size and mtime.
func TranscriptInfo(path string) *wire.ClaudeHostSession {
	info := &wire.ClaudeHostSession{SessionID: strings.TrimSuffix(filepath.Base(path), ".jsonl")}
	f, err := os.Open(path)
	if err != nil {
		return info
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return info
	}
	transcriptCache.Lock()
	c, ok := transcriptCache.m[path]
	transcriptCache.Unlock()
	if ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		out := c.info
		return &out
	}
	info.UpdatedAt = wire.Ptr(st.ModTime().UTC().Format("2006-01-02T15:04:05Z"))
	readTranscriptInfo(f, st.Size(), info)
	transcriptCache.Lock()
	transcriptCache.m[path] = cachedInfo{size: st.Size(), mod: st.ModTime(), info: *info}
	transcriptCache.Unlock()
	out := *info
	return &out
}

// titles are the title lines a transcript carries, the latest of each kind.
type titles struct{ custom, ai, summary string }

func (t *titles) see(m map[string]any) {
	pick := func(dst *string, key string) {
		if s, ok := m[key].(string); ok && strings.TrimSpace(s) != "" {
			*dst = strings.TrimSpace(s)
		}
	}
	switch m["type"] {
	case "custom-title":
		pick(&t.custom, "customTitle")
	case "ai-title":
		pick(&t.ai, "aiTitle")
	case "summary":
		pick(&t.summary, "summary")
	}
}

// best is the title by precedence: a /rename (custom-title), then the CLI's own (ai-title),
// then an older CLI's summary line; "" when the transcript has none.
func (t titles) best() string {
	for _, s := range []string{t.custom, t.ai, t.summary} {
		if s != "" {
			return s
		}
	}
	return ""
}

// readTranscriptInfo reads the head (metadata, the first prompt, titles) and, past the head, a
// bounded tail, so the latest title of a long session is the one seen.
func readTranscriptInfo(f *os.File, size int64, info *wire.ClaudeHostSession) {
	var t titles
	head, _ := io.ReadAll(io.LimitReader(f, headBytes))
	lines := bytes.Split(head, []byte("\n"))
	if int64(len(head)) < size && len(lines) > 0 {
		lines = lines[:len(lines)-1] // cut mid-line
	}
	for _, raw := range lines {
		v, ok := decode(raw)
		m, isMap := v.(map[string]any)
		if !ok || !isMap {
			continue
		}
		for key, dst := range map[string]**string{"cwd": &info.Cwd, "version": &info.Version, "gitBranch": &info.GitBranch} {
			if s, ok := m[key].(string); ok && s != "" && *dst == nil {
				*dst = wire.Ptr(s)
			}
		}
		if info.Preview == nil && m["type"] == "user" && !truthy(m["isMeta"]) && !truthy(m["isSidechain"]) {
			if msg, ok := m["message"].(map[string]any); ok {
				if p := prompt(msg["content"]); p != "" {
					info.Preview = wire.Ptr(cutRunes(p, 200))
				}
			}
		}
		t.see(m)
	}
	if done := int64(len(head)); size > done {
		from := max(done, size-tailBytes)
		buf := make([]byte, size-from)
		n, _ := f.ReadAt(buf, from)
		tail := bytes.Split(buf[:n], []byte("\n"))
		if from > done && len(tail) > 0 {
			tail = tail[1:] // cut mid-line
		}
		for _, raw := range tail {
			if !bytes.Contains(raw, []byte(`itle"`)) && !bytes.Contains(raw, []byte(`"summary"`)) {
				continue
			}
			if v, ok := decode(raw); ok {
				if m, isMap := v.(map[string]any); isMap {
					t.see(m)
				}
			}
		}
	}
	if s := t.best(); s != "" {
		info.Summary = wire.Ptr(cutRunes(s, 200))
	}
}

// prompt is a user message's prompt: the string, or the first text block, that does not start
// with "<" (the CLI's command blocks, system reminders, IDE context); "" when none qualifies.
func prompt(content any) string {
	switch c := content.(type) {
	case string:
		if t := strings.TrimSpace(c); t != "" && !strings.HasPrefix(t, "<") {
			return t
		}
	case []any:
		for _, b := range c {
			if m, ok := b.(map[string]any); ok && m["type"] == "text" {
				s, _ := m["text"].(string)
				if t := strings.TrimSpace(s); t != "" && !strings.HasPrefix(t, "<") {
					return t
				}
			}
		}
	}
	return ""
}

// TranscriptTitle is the name a transcript gives its session: its title, else its first real
// prompt; "" when it has neither.
func TranscriptTitle(info *wire.ClaudeHostSession) string {
	if s := wire.Val(info.Summary, ""); s != "" {
		return s
	}
	return wire.Val(info.Preview, "")
}

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case json.Number:
		return t.String() != "0"
	}
	return true
}

// cut returns a JSON value with every string cut at TextLimit characters.
func cut(v any) any {
	switch t := v.(type) {
	case string:
		if r := []rune(t); len(r) > TextLimit {
			return string(r[:TextLimit]) + "… [truncated]"
		}
		return t
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = cut(x)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = cut(x)
		}
		return out
	}
	return v
}

// block is one content block in the live stream's shape, or nil for one the room does not show.
func block(b any) map[string]any {
	m, ok := b.(map[string]any)
	if !ok {
		return nil
	}
	switch m["type"] {
	case "text":
		if s, ok := m["text"].(string); ok && s != "" {
			return map[string]any{"type": "text", "text": cut(s)}
		}
	case "thinking":
		if s, ok := m["thinking"].(string); ok && s != "" {
			return map[string]any{"type": "thinking", "thinking": cut(s)}
		}
	case "tool_use":
		id, ok1 := m["id"].(string)
		name, ok2 := m["name"].(string)
		if ok1 && ok2 {
			input, isMap := m["input"].(map[string]any)
			if !isMap {
				input = map[string]any{}
			}
			return map[string]any{"type": "tool_use", "id": id, "name": name, "input": cut(input)}
		}
	case "tool_result":
		id, ok := m["tool_use_id"].(string)
		if !ok {
			return nil
		}
		var content any
		switch c := m["content"].(type) {
		case []any:
			parts := []any{}
			for _, x := range c {
				if xm, ok := x.(map[string]any); ok && xm["type"] == "text" {
					if s, ok := xm["text"].(string); ok {
						parts = append(parts, map[string]any{"type": "text", "text": cut(s)})
					}
				}
			}
			content = parts
		case string:
			content = cut(c)
		case nil:
			content = ""
		default:
			data, _ := json.Marshal(c)
			content = cutRunes(string(data), TextLimit)
		}
		return map[string]any{"type": "tool_result", "tool_use_id": id, "content": content, "is_error": truthy(m["is_error"])}
	}
	return nil
}

// Message turns one transcript line into a history message, or nil for a line that is not one
// (summaries, snapshots, meta and sidechain entries, slash-command bookkeeping, unknown shapes).
// A sidechain entry in the session's own transcript (older CLIs wrote sub-agents inline) names no
// spawning tool_use, so it is left out; sub-agents' own transcripts are read by TranscriptHistory.
// UUID is the line's own ("" without one) and Position is not set: TranscriptHistory gives both.
func Message(line any) *wire.ClaudeHistoryMessage {
	return message(line, false)
}

func message(line any, subagent bool) *wire.ClaudeHistoryMessage {
	m, ok := line.(map[string]any)
	if !ok || (m["type"] != "user" && m["type"] != "assistant") {
		return nil
	}
	if truthy(m["isMeta"]) || (!subagent && truthy(m["isSidechain"])) || truthy(m["isCompactSummary"]) {
		return nil
	}
	msg, ok := m["message"].(map[string]any)
	if !ok {
		return nil
	}
	role, _ := m["type"].(string)
	if r, ok := msg["role"].(string); ok && (r == "user" || r == "assistant") {
		role = r
	}
	out := &wire.ClaudeHistoryMessage{Role: role}
	switch raw := msg["content"].(type) {
	case string:
		t := strings.TrimSpace(raw)
		if t == "" || isNoise(t) {
			return nil
		}
		out.Content = cut(raw)
	case []any:
		blocks := []any{}
		var texts []string
		imagePath := ""
		for _, b := range raw {
			// Native image bytes stay in Claude's transcript. History uses their saved file
			// reference so a screenshot cannot overrun the host's 1 MiB reply budget.
			if part, ok := b.(map[string]any); ok && role == "user" {
				if part["type"] == "image" {
					if source, ok := part["source"].(map[string]any); ok {
						media, _ := source["media_type"].(string)
						if media == "image/png" || media == "image/jpeg" || media == "image/gif" || media == "image/webp" {
							blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{"type": "file", "path": imagePath, "media_type": media}})
						}
					}
					imagePath = ""
					continue
				}
				imagePath = ""
				if text, ok := part["text"].(string); part["type"] == "text" && ok && strings.HasPrefix(text, "Attached image saved at: ") {
					imagePath = strings.TrimPrefix(text, "Attached image saved at: ")
					if len(imagePath) > 4096 {
						imagePath = ""
					}
				}
			}
			if kept := block(b); kept != nil {
				blocks = append(blocks, kept)
				if kept["type"] == "text" {
					s, _ := kept["text"].(string)
					texts = append(texts, s)
				}
			}
		}
		if len(blocks) == 0 {
			return nil
		}
		if role == "user" && len(texts) == len(blocks) {
			all := true
			for _, t := range texts {
				if !isNoise(strings.TrimLeft(t, " \t\r\n")) {
					all = false
				}
			}
			if all {
				return nil
			}
		}
		out.Content = blocks
	default:
		return nil
	}
	if s, ok := m["timestamp"].(string); ok {
		out.At = wire.Ptr(s)
	}
	if s, ok := m["uuid"].(string); ok {
		out.UUID = s
	}
	if s, ok := msg["model"].(string); ok && role == "assistant" {
		out.Model = wire.Ptr(s)
	}
	return out
}
