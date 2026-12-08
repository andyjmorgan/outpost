package claudecode

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// The web client's gallery draws a control for every shape (web/src/pages/GalleryPage.tsx). Its data is made here,
// from the recorded transcripts (testdata/recorded) run through the translator, so the controls are looked at with
// what the CLI really sends. UPDATE_GALLERY=1 rewrites the file; otherwise this test fails when
// the translator's output has moved on from it.
func TestGalleryFixtures(t *testing.T) {
	type item struct {
		ID           string          `json:"id"`
		ParentItemID *string         `json:"parentItemId"`
		Type         string          `json:"type"`
		Status       string          `json:"status"`
		Body         json.RawMessage `json:"body"`
	}
	type request struct {
		ID        string             `json:"id"`
		Kind      string             `json:"kind"`
		Title     string             `json:"title"`
		Detail    json.RawMessage    `json:"detail"`
		Options   []session.Option   `json:"options"`
		Questions []session.Question `json:"questions"`
	}
	type recording struct {
		Name     string    `json:"name"`
		Items    []item    `json:"items"`
		Requests []request `json:"requests"`
	}
	files, err := filepath.Glob(filepath.Join("testdata", "recorded", "*.ndjson"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no recordings: %v", err)
	}
	var all []recording
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".ndjson")
		rec := recording{Name: name, Items: []item{}, Requests: []request{}}
		at := map[string]int{}
		for _, e := range run(t, name).events {
			switch {
			case e.Kind == session.EventItem && e.Item != nil:
				it := item{ID: name + ":" + e.Item.Key, Type: e.Item.Type, Status: e.Item.Status, Body: clip(e.Item.Body)}
				if e.Item.ParentKey != "" {
					p := name + ":" + e.Item.ParentKey
					it.ParentItemID = &p
				}
				if i, ok := at[e.Item.Key]; ok {
					rec.Items[i] = it // the whole item, as it now stands
				} else {
					at[e.Item.Key] = len(rec.Items)
					rec.Items = append(rec.Items, it)
				}
			case e.Kind == session.EventRequestOpened && e.Request != nil:
				r := e.Request
				rec.Requests = append(rec.Requests, request{ID: name + ":" + r.Key, Kind: r.Kind, Title: r.Title, Detail: clip(r.Detail),
					Options: r.Options, Questions: append([]session.Question{}, r.Questions...)})
			}
		}
		all = append(all, rec)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(all); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "..", "..", "..", "web", "src", "session", "recorded.json")
	if os.Getenv("UPDATE_GALLERY") != "" {
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	have, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(have, buf.Bytes()) {
		t.Fatalf("web/src/session/recorded.json is out of date; run: UPDATE_GALLERY=1 go test ./internal/host/harness/claudecode -run TestGalleryFixtures")
	}
}

// clip shortens long strings inside a body: the gallery shows shapes, not whole outputs.
func clip(raw json.RawMessage) json.RawMessage {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			if r := []rune(x); len(r) > 1500 {
				return string(r[:1500]) + "…"
			}
		case map[string]any:
			for k, e := range x {
				x[k] = walk(e)
			}
		case []any:
			for i, e := range x {
				x[i] = walk(e)
			}
		}
		return v
	}
	out, err := json.Marshal(walk(v))
	if err != nil {
		return raw
	}
	return out
}
