package registry

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUserImageHistoryKeepsFileReferenceWithoutPixelPayload(t *testing.T) {
	path := "/work/.fabric/attachments/test/screenshot.png"
	encoded := strings.Repeat("A", 7*1024*1024)
	message := Message(map[string]any{"type": "user", "uuid": "u1", "message": map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "Attached image saved at: " + path},
		map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": encoded}},
	}}})
	if message == nil {
		t.Fatal("image-only prompt disappeared")
	}
	data, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > 1024 || strings.Contains(string(data), `"data":`) || !strings.Contains(string(data), `"type":"image"`) || !strings.Contains(string(data), path) {
		t.Fatalf("unexpected image history: %s", data)
	}
}

func TestUserImageWithoutSavedFileStillHasAHistoryMarker(t *testing.T) {
	message := Message(map[string]any{"type": "user", "message": map[string]any{"content": []any{
		map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/jpeg", "data": "pixels"}},
	}}})
	if message == nil {
		t.Fatal("native screenshot vanished from history")
	}
	parts := message.Content.([]any)
	if len(parts) != 1 || parts[0].(map[string]any)["source"].(map[string]any)["path"] != "" {
		t.Fatalf("unexpected marker: %v", parts)
	}
}
