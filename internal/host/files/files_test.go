//go:build unix

// They make symbolic links, which Windows allows only with extra privileges.

package files

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Every file method refuses the agent's state directory: a view key must not read the host's
// private key, and a files key must not rewrite the records of which keys are trusted.
func TestFileMethodsRefuseTheStateDirectory(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".config", "outpost-host")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(state, "noise.json")
	if err := os.WriteFile(key, []byte(`{"private":"secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(state, filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	s := &Service{Fence: fence.New(home).Protect(state)}
	yes := wire.Ptr(true)
	data := base64.StdEncoding.EncodeToString([]byte(`{"peers":[]}`))
	sum := "0000000000000000000000000000000000000000000000000000000000000000"
	for _, path := range []string{key, "link/noise.json", "~/.config/outpost-host/peers.json"} {
		calls := map[string]func() error{
			"list": func() error {
				_, err := s.List(nil, &wire.FilesListParams{Path: filepath.Dir(path), AllowOutsideHome: yes})
				return err
			},
			"stat": func() error { _, err := s.Stat(nil, &wire.FilesPathParams{Path: path}); return err },
			"read": func() error {
				_, err := s.Read(nil, &wire.FilesReadParams{Path: path, AllowOutsideHome: yes})
				return err
			},
			"realpath": func() error { _, err := s.Realpath(nil, &wire.FilesPathParams{Path: path}); return err },
			"pull":     func() error { _, err := s.Pull(nil, &wire.FilesPullParams{Path: path}); return err },
			"write":    func() error { _, err := s.Write(nil, &wire.FilesWriteParams{Path: path, Data: data}); return err },
			"mkdir":    func() error { _, err := s.Mkdir(nil, &wire.FilesMkdirParams{Path: path + ".d"}); return err },
			"remove":   func() error { _, err := s.Remove(nil, &wire.FilesRemoveParams{Path: path}); return err },
			"push": func() error {
				_, err := s.Push(nil, &wire.FilesPushParams{Path: path, Size: 1, Sha256: sum})
				return err
			},
		}
		for name, call := range calls {
			var we *wire.Error
			if err := call(); !errors.As(err, &we) || we.Code != 403 {
				t.Errorf("%s %s: %v; want refused", name, path, err)
			}
		}
	}
	// A directory that holds the state directory cannot be removed either.
	for _, p := range []string{"~/.config", filepath.Join(home, ".config")} {
		if _, err := s.Remove(nil, &wire.FilesRemoveParams{Path: p, Recursive: yes}); err == nil {
			t.Errorf("remove %s: allowed", p)
		}
	}
	if got, err := os.ReadFile(key); err != nil || string(got) != `{"private":"secret"}` {
		t.Fatalf("the key changed: %q %v", got, err)
	}
	// The rest of the home is untouched by the rule.
	if _, err := s.Write(nil, &wire.FilesWriteParams{Path: "~/.config/other.json", Data: data}); err != nil {
		t.Fatalf("write beside the state directory: %v", err)
	}
	if _, err := s.Remove(nil, &wire.FilesRemoveParams{Path: "~/.config/other.json"}); err != nil {
		t.Fatalf("remove beside the state directory: %v", err)
	}
}
