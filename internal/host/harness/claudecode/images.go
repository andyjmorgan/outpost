package claudecode

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"syscall"
)

// maxImageBytes is the most the images of one message may add up to, as the Gemini adapter
// allows: enough for any picture a model takes, and a bound on what one message costs in memory.
const maxImageBytes = 32 << 20

// readImages reads the files a message names as images into content blocks. Each must be a
// regular file (a device such as /dev/zero never ends, and a pipe never starts), an image of a
// kind the model takes, and together they must fit maxImageBytes: nothing is read past that,
// whatever a file's size claims. Whether a path may be named at all is the session service's
// check (session.AttachmentCheck), made before the message is recorded.
func readImages(paths []string) ([]map[string]any, error) {
	var blocks []map[string]any
	remaining := int64(maxImageBytes)
	for _, path := range paths {
		data, err := readImage(path, remaining)
		if err != nil {
			return nil, err
		}
		mime := http.DetectContentType(data)
		switch mime {
		case "image/jpeg", "image/png", "image/webp", "image/gif":
		default:
			return nil, fmt.Errorf("cannot attach %q: it is not a JPEG, PNG, WebP or GIF image (%s)", path, mime)
		}
		remaining -= int64(len(data))
		blocks = append(blocks,
			map[string]any{"type": "text", "text": "Attached image saved at: " + path},
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": mime, "data": base64.StdEncoding.EncodeToString(data)}})
	}
	return blocks, nil
}

// readImage reads one regular file of at most limit bytes.
func readImage(path string, limit int64) ([]byte, error) {
	// Not blocking: opening a pipe nobody writes to would otherwise wait for good.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("reading an attached image: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("reading an attached image: %w", err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("cannot attach %q: it is not a regular file", path)
	}
	tooBig := errors.New("image attachments exceed 32 MiB")
	if st.Size() > limit {
		return nil, tooBig
	}
	// The size was only a claim: a file that grows, or one that reports none, is still cut off.
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("reading an attached image: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, tooBig
	}
	return data, nil
}
