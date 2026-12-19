//go:build unix

// They attach a device and a pipe, which are Unix files.

package claudecode

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// png is the start of a PNG file, which is all its type is told by.
var png = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

// An attached image is read only when it is a regular image file within the limit. A device
// that never ends, a pipe nobody writes to, a file that is no image and one that is too large
// are refused without being read into memory, and promptly.
func TestImagesAreRegularBoundedImageFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	shot := write("shot.png", png)
	blocks, err := readImages([]string{shot})
	if err != nil || len(blocks) != 2 {
		t.Fatalf("an ordinary image: %v, %d blocks", err, len(blocks))
	}
	source := blocks[1]["source"].(map[string]any)
	if blocks[0]["text"] != "Attached image saved at: "+shot || source["media_type"] != "image/png" || source["data"] != base64.StdEncoding.EncodeToString(png) {
		t.Fatalf("blocks: %v", blocks)
	}

	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	// Sparse: it claims its size without taking the room.
	huge := filepath.Join(dir, "huge.png")
	f, err := os.Create(huge)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(png); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(session.MaxImageBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	half := filepath.Join(dir, "half.png")
	if f, err = os.Create(half); err != nil {
		t.Fatal(err)
	}
	f.Write(png)
	if err := f.Truncate(session.MaxImageBytes/2 + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()

	for name, paths := range map[string][]string{
		"a device that never ends":   {"/dev/zero"},
		"a pipe nobody writes to":    {pipe},
		"a directory":                {dir},
		"a file that is no image":    {write("key.json", []byte(`{"private":"key"}`))},
		"a script":                   {write("run.sh", []byte("#!/bin/sh\necho hi\n"))},
		"an image over the limit":    {huge},
		"images that add up to it":   {half, half},
		"a refused one after a good": {shot, "/dev/zero"},
		"a file that is not there":   {filepath.Join(dir, "missing.png")},
	} {
		done := make(chan error, 1)
		go func() { _, err := readImages(paths); done <- err }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s was attached", name)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: still reading", name)
		}
	}
	if _, err := readImages([]string{half, shot}); err != nil {
		t.Fatalf("images within the limit together: %v", err)
	}
	if _, err := readImages([]string{huge}); err == nil || !strings.Contains(err.Error(), "32 MiB") {
		t.Fatalf("the limit is not named: %v", err)
	}
}
