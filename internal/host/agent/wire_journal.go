package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/config"
)

// Only the host's session adapters write this journal. The browser's debug
// capture has its own buffer and never reads these files.
type wireJournal struct {
	stateDir  string
	mu        sync.Mutex
	dir       *os.Root
	enabled   bool
	closed    bool
	lastError time.Time
}

// openDir runs with mu held. Pruning opens only an existing directory.
func (j *wireJournal) openDir(create bool) error {
	if j.dir != nil {
		return nil
	}
	state, err := os.OpenRoot(j.stateDir)
	if err != nil {
		return err
	}
	defer state.Close()
	const name = "wire-logs"
	if create {
		if err := state.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	j.dir, err = state.OpenRoot(name)
	if !create && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (j *wireJournal) setEnabled(enabled bool) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return fs.ErrClosed
	}
	if enabled {
		if err := j.openDir(true); err != nil {
			return err
		}
	}
	j.enabled = enabled
	return nil
}

func (j *wireJournal) close() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.closed, j.enabled = true, false
	if j.dir != nil {
		_ = j.dir.Close()
		j.dir = nil
	}
}

var wireFilenameID = regexp.MustCompile(`^[a-z0-9_-]{1,200}$`)

type journalEntry struct {
	At        time.Time `json:"at"`
	SessionID string    `json:"sessionId"`
	Direction string    `json:"direction"`
	Raw       string    `json:"raw"`
	RawBase64 []byte    `json:"rawBase64,omitempty"` // exact bytes of malformed UTF-8
}

func (j *wireJournal) record(id, direction string, line []byte) {
	if id == "" {
		return // Catalog probes have no session.
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.enabled {
		return
	}
	now := time.Now().UTC()
	// Preserve ordinary session IDs in filenames. Other client-supplied IDs
	// must stay distinct even on a case-insensitive filesystem.
	key := id
	if !wireFilenameID.MatchString(id) {
		key = fmt.Sprintf("~%x", sha256.Sum256([]byte(id)))
	}
	name := now.Format(time.DateOnly) + "." + key + ".jsonl"
	f, err := j.dir.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		entry := journalEntry{At: now, SessionID: id, Direction: direction, Raw: string(line)}
		if !utf8.Valid(line) {
			entry.RawBase64 = line
		}
		err = json.NewEncoder(f).Encode(entry)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil && now.Sub(j.lastError) >= time.Minute {
		log.Printf("local wire log: %v", err)
		j.lastError = now
	}
}

// Apply the file before any sessions start, then follow edits for the lifetime
// of the host. A partially written file leaves the last valid setting in place.
func (j *wireJournal) watch(ctx context.Context, fallback bool) {
	var lastError string
	reload := func() {
		enabled, err := config.WireLog(j.stateDir, fallback)
		if err == nil {
			err = j.setEnabled(enabled)
		}
		if err == nil {
			lastError = ""
		} else if err.Error() != lastError && ctx.Err() == nil {
			lastError = err.Error()
			log.Printf("local wire log: %v", err)
		}
	}
	reload()
	go func() {
		settings := time.NewTicker(time.Second)
		expiry := time.NewTicker(time.Hour)
		defer settings.Stop()
		defer expiry.Stop()
		prune := func() {
			if err := j.prune(time.Now().UTC()); err != nil && ctx.Err() == nil {
				log.Printf("expiring local wire logs: %v", err)
			}
		}
		prune()
		for {
			select {
			case <-ctx.Done():
				return
			case <-settings.C:
				reload()
			case <-expiry.C:
				prune()
			}
		}
	}()
}

// Keep seven UTC calendar days, including today, even when capture is off.
func (j *wireJournal) prune(now time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil
	}
	if err := j.openDir(false); err != nil || j.dir == nil {
		return err
	}
	files, err := fs.ReadDir(j.dir.FS(), ".")
	if err != nil {
		return err
	}
	oldest := now.AddDate(0, 0, -6).Format(time.DateOnly)
	for _, file := range files {
		name := file.Name()
		day, _, ok := strings.Cut(name, ".")
		if !ok || day >= oldest || !file.Type().IsRegular() || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if _, err := time.Parse(time.DateOnly, day); err != nil {
			continue
		}
		if err := j.dir.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
