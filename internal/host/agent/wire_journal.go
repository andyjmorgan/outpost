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
)

// Only the host's session adapters write this journal. The browser's debug
// capture has its own buffer and never reads these files.
type wireJournal struct {
	dir *os.Root

	mu        sync.Mutex
	lastError time.Time
}

func openWireJournal(stateDir string, enabled bool) (*wireJournal, error) {
	state, err := os.OpenRoot(stateDir)
	if err != nil {
		return nil, err
	}
	defer state.Close()
	const name = "wire-logs"
	if enabled {
		if err := state.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	dir, err := state.OpenRoot(name)
	if !enabled && errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &wireJournal{dir: dir}, nil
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

// Keep seven UTC calendar days, including today. An existing journal still
// expires while capture is switched off.
func (j *wireJournal) expire(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		if err := j.prune(time.Now().UTC()); err != nil && ctx.Err() == nil {
			log.Printf("expiring local wire logs: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (j *wireJournal) prune(now time.Time) error {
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
