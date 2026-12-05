//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/config"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

func TestWireJournalWithoutBrowser(t *testing.T) {
	for _, tc := range []struct {
		harness, fixture string
		enabled          bool
	}{{"claude", "claudecode", false}, {"claude", "claudecode", true}, {"codex", "codex", true}} {
		name := tc.harness
		if !tc.enabled {
			name += "-disabled"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			state := filepath.Join(home, ".outpost")
			bin, err := filepath.Abs(filepath.Join("../harness", tc.fixture, "testdata/fakecli"))
			if err != nil {
				t.Fatal(err)
			}
			env := []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin", "FAKE_CODEX_LOG=" + home + "/cli.log", "FAKE_CLAUDE_LOG=" + home + "/cli.log"}
			a := New(Options{Home: home, StateDir: state, WireLog: tc.enabled, Env: func() []string { return env }})
			defer a.Shutdown(time.Second)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			sub, _, _, err := a.Sessions2.Watch(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer sub.Close()
			id := "ses_test"
			args, _ := json.Marshal(map[string]string{"sessionId": id, "harness": tc.harness, "cwd": home, "mode": session.ModeAsk, "prompt": "journal-test-prompt"})
			if _, err := a.Sessions2.Execute(ctx, session.Command{ID: "start", Op: "session.start", Args: args}); err != nil {
				t.Fatal(err)
			}
			var last session.Session
			for last.Status != session.StatusWaiting {
				select {
				case event := <-sub.C:
					if err := json.Unmarshal(event.Entity, &last); err != nil {
						t.Fatal(err)
					}
				case <-ctx.Done():
					t.Fatalf("stand-in CLI stopped at %s", last.Status)
				}
			}
			dir := filepath.Join(state, "wire-logs")
			if !tc.enabled {
				if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("disabled journal: stat returned %v", err)
				}
				return
			}
			files, err := filepath.Glob(filepath.Join(dir, "*."+id+".jsonl"))
			if err != nil || len(files) == 0 {
				t.Fatalf("missing capture: files=%v err=%v", files, err)
			}
			var startup, prompt, reply bool
			for _, name := range files {
				st, err := os.Stat(name)
				if err != nil || st.Mode().Perm() != 0o600 {
					t.Fatalf("capture permissions: %v, %v", st, err)
				}
				data, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				for line := range bytes.Lines(data) {
					var entry journalEntry
					if err := json.Unmarshal(line, &entry); err != nil || entry.SessionID != id || entry.At.IsZero() {
						t.Fatalf("invalid capture entry: %s", line)
					}
					startup = startup || entry.Direction == "out" && bytes.Contains(line, []byte("initialize"))
					prompt = prompt || entry.Direction == "out" && bytes.Contains(line, []byte("journal-test-prompt"))
					reply = reply || entry.Direction == "in" && json.Valid([]byte(entry.Raw))
				}
			}
			if !startup || !prompt || !reply {
				t.Fatalf("incomplete capture: startup=%t prompt=%t reply=%t", startup, prompt, reply)
			}
		})
	}
}

func TestWireJournalLiveSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.SettingsFile)
	if err := config.SetWireLog(dir, false); err != nil {
		t.Fatal(err)
	}
	j := &wireJournal{stateDir: dir}
	ctx, cancel := context.WithCancel(t.Context())
	defer j.close()
	defer cancel()
	j.watch(ctx, true)
	waitFor := func(enabled bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			j.mu.Lock()
			got := j.enabled
			j.mu.Unlock()
			if got == enabled {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("wire log did not switch to %t", enabled)
	}
	waitFor(false)
	j.record("same_session", "out", []byte("before"))
	if err := config.SetWireLog(dir, true); err != nil {
		t.Fatal(err)
	}
	waitFor(true)
	j.record("same_session", "in", []byte("during"))
	if err := os.WriteFile(path, []byte(`{"wireLog": false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(false)
	j.record("same_session", "out", []byte("after"))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	waitFor(true) // Removing the override restores the startup flag.
	files, err := os.ReadDir(filepath.Join(dir, "wire-logs"))
	if err != nil || len(files) != 1 {
		t.Fatalf("unexpected capture files: %v, %v", files, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "wire-logs", files[0].Name()))
	var entry journalEntry
	if err != nil || json.Unmarshal(data, &entry) != nil || entry.Raw != "during" {
		t.Fatalf("unexpected capture: %q, %v", data, err)
	}
}

func TestWireJournalPreservesMalformedFrames(t *testing.T) {
	state := t.TempDir()
	j := &wireJournal{stateDir: state}
	if err := j.setEnabled(true); err != nil {
		t.Fatal(err)
	}
	defer j.close()
	j.record("", "in", []byte("catalog probe"))
	raw := []byte{0xff, '\r', '\t'}
	j.record("../odd/session", "in", raw)
	files, err := fs.ReadDir(j.dir.FS(), ".")
	if err != nil || len(files) != 1 {
		t.Fatalf("capture files: %v, %v", files, err)
	}
	data, err := j.dir.ReadFile(files[0].Name())
	if err != nil {
		t.Fatal(err)
	}
	var entry journalEntry
	if err := json.Unmarshal(data, &entry); err != nil || entry.SessionID != "../odd/session" || !bytes.Equal(entry.RawBase64, raw) {
		t.Fatalf("malformed frame lost: %s (%v)", data, err)
	}
}

func TestWireJournalRetention(t *testing.T) {
	j := &wireJournal{stateDir: t.TempDir()}
	if err := j.setEnabled(true); err != nil {
		t.Fatal(err)
	}
	defer j.close()
	now := time.Now().UTC()
	keep := now.AddDate(0, 0, -6).Format(time.DateOnly) + ".ses_x.jsonl"
	old := now.AddDate(0, 0, -7).Format(time.DateOnly) + ".ses_x.jsonl"
	for _, name := range []string{keep, old} {
		if err := j.dir.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := j.prune(now); err != nil {
		t.Fatal(err)
	}
	if _, err := j.dir.Stat(old); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expired file: stat returned %v", err)
	}
	if _, err := j.dir.Stat(keep); err != nil {
		t.Fatal(err)
	}
}
