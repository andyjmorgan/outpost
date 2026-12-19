package claudecode

import (
	"encoding/base64"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// readImages reads the files a message names as images into content blocks.
func readImages(paths []string) ([]map[string]any, error) {
	imgs, err := session.ReadImages(paths)
	if err != nil {
		return nil, err
	}
	var blocks []map[string]any
	for _, img := range imgs {
		blocks = append(blocks,
			map[string]any{"type": "text", "text": "Attached image saved at: " + img.Path},
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": img.MIME, "data": base64.StdEncoding.EncodeToString(img.Data)}})
	}
	return blocks, nil
}
