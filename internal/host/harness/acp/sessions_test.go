package acp

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestHistoryMergesBySpeaker(t *testing.T) {
	var h History
	add := func(sid, kind, text string) {
		u := Object{"sessionUpdate": kind}
		if text != "" {
			u["content"] = Object{"type": "text", "text": text}
		}
		raw, _ := json.Marshal(Object{"sessionId": sid, "update": u})
		h.Update("s", raw)
	}
	add("s", "user_message_chunk", "  ")
	add("s", "user_message_chunk", "Hello ")
	add("s", "user_message_chunk", "there")
	add("s", "agent_thought_chunk", "thinking")
	add("s", "agent_message_chunk", "One.\n")
	add("s", "tool_call", "")
	add("s", "agent_message_chunk", "\nTwo.")
	add("other", "agent_message_chunk", "not ours")
	add("s", "user_message_chunk", "Next")
	add("s", "agent_message_chunk", "   ")
	got := h.Last(0)
	want := []string{"user:Hello there", "assistant:One.\n\nTwo.", "user:Next"}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i, m := range got {
		if m.Role+":"+m.Text != want[i] {
			t.Fatalf("%d: %q", i, m.Role+":"+m.Text)
		}
	}
	if last := h.Last(2); len(last) != 2 || last[1].Text != "Next" {
		t.Fatalf("last: %+v", last)
	}
}

func TestValidSessionID(t *testing.T) {
	for id, want := range map[string]bool{"3d4fe57d-8dd2-46d4-8c0b-0eaa2bdc757e": true, "a_b.c": true, "": false, ".hidden": false,
		"../x": false, "a/b": false, `a\b`: false, "a b": false} {
		if ValidSessionID(id) != want {
			t.Errorf("%q: want %v", id, want)
		}
	}
}

func TestHistoryKeepsOnlyTheNewestWhileReplaying(t *testing.T) {
	h := History{Keep: 3}
	for i := range 100 {
		kind := "user_message_chunk"
		if i%2 == 1 {
			kind = "agent_message_chunk"
		}
		h.Update("s", json.RawMessage(fmt.Sprintf(`{"sessionId":"s","update":{"sessionUpdate":%q,"content":{"type":"text","text":"m%d"}}}`, kind, i)))
		if len(h.msgs) > 2*3+2 {
			t.Fatalf("held %d messages", len(h.msgs))
		}
	}
	got := h.Last(3)
	if len(got) != 3 || got[0].Text != "m97" || got[2].Text != "m99" {
		t.Fatalf("%+v", got)
	}
}
