package codex

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// The web client's gallery draws real sessions as well as examples (web/src/pages/GalleryPage.tsx). This writes
// the Codex ones, from the recordings run through the translator. UPDATE_GALLERY=1 rewrites the
// file; otherwise the test fails when the translator's output has moved on from it.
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
	var all []recording
	for _, name := range []string{"approve", "decline", "patch", "subagent", "image"} {
		r := run(t, name)
		rec := recording{Name: "codex " + name, Items: []item{}, Requests: []request{}}
		for _, key := range r.order {
			it := r.items[key]
			row := item{ID: name + ":" + key, Type: it.Type, Status: it.Status, Body: it.Body}
			if it.ParentKey != "" {
				parent := name + ":" + it.ParentKey
				row.ParentItemID = &parent
			}
			rec.Items = append(rec.Items, row)
		}
		for _, e := range r.kinds(session.EventRequestOpened) {
			q := e.Request
			rec.Requests = append(rec.Requests, request{ID: name + ":" + q.Key, Kind: q.Kind, Title: q.Title, Detail: q.Detail,
				Options: q.Options, Questions: append([]session.Question{}, q.Questions...)})
		}
		all = append(all, rec)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(all); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "..", "..", "..", "web", "src", "session", "recorded-codex.json")
	if os.Getenv("UPDATE_GALLERY") != "" {
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	have, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(have, buf.Bytes()) {
		t.Fatalf("web/src/session/recorded-codex.json is out of date; run: UPDATE_GALLERY=1 go test ./internal/host/harness/codex -run TestGalleryFixtures")
	}
}
