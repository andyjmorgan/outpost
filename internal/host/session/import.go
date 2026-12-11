package session

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Importing picks up a conversation a harness's CLI had outside Outpost: in a terminal, an
// editor or a script. Only a closed one: a conversation still open in another process is never
// listed or taken. session.import either takes the conversation over (the new session resumes
// the same native conversation) or forks a copy (the original is left as it is).

// Importer is an Adapter that can find conversations started outside Outpost.
type Importer interface {
	// Importable lists the harness's conversations on this machine (for this adapter's
	// profile), newest first, at most q.Limit, and whether each is open in another process.
	// q.Search filters by title or first prompt. Conversations Outpost made itself may be
	// listed; the service leaves out the ones it knows.
	Importable(ctx context.Context, q ImportQuery) ([]Importable, error)
	// ImportLookup finds one conversation by its native id; nil when there is none.
	ImportLookup(ctx context.Context, nativeID string) (*Importable, error)
	// ImportHistory reads a conversation's messages for display, oldest first: the last
	// limit of them. It never opens the conversation for writing.
	ImportHistory(ctx context.Context, imp Importable, limit int) ([]ImportedMessage, error)
}

// ErrImportLive is what an Importer returns when it finds, partway, that the conversation is
// open in another process after all: the import is refused, never carried out without history.
var ErrImportLive = errors.New("this conversation is open in another process; close it there first")

// ImportQuery is what an Importer lists.
type ImportQuery struct {
	Search string
	Limit  int
}

// Importable is one conversation a harness has on this machine.
type Importable struct {
	NativeID  string
	Title     string
	Cwd       string
	Branch    string
	Model     string
	UpdatedAt time.Time
	// Live: open in another process now. Never listed and never imported.
	Live bool
}

// ImportedMessage is one message of an imported conversation, as shown in the new session.
type ImportedMessage struct {
	Role string // user or assistant
	Text string
	At   time.Time
}

const (
	importListLimit    = 100
	importListMax      = 500
	importHistoryLimit = 200
	importListSlack    = 50   // room for conversations open elsewhere
	importListAsk      = 3000 // the most asked of one importer
)

// importers are the adapters for harness, one per profile, that can import.
func (s *Service) importers(harness string) []struct {
	profile string
	imp     Importer
} {
	var out []struct {
		profile string
		imp     Importer
	}
	for ref, a := range s.adapters {
		if ref.Harness != harness {
			continue
		}
		if imp, ok := a.(Importer); ok {
			out = append(out, struct {
				profile string
				imp     Importer
			}{ref.Name, imp})
		}
	}
	slices.SortFunc(out, func(a, b struct {
		profile string
		imp     Importer
	}) int {
		return strings.Compare(a.profile, b.profile)
	})
	return out
}

// known is every native id the store has for harness: Outpost's own conversations.
func (s *Service) known(ctx context.Context, harness string) (map[string]bool, error) {
	all, err := s.store.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, sess := range all {
		if sess.Harness != harness {
			continue
		}
		if sess.NativeID != nil {
			ids[*sess.NativeID] = true
		}
	}
	return ids, nil
}

// ImportList is what sessions.importable answers.
type ImportList struct {
	Sessions []ImportableSession
	Live     int // open in another process, so left out
}

// ImportableSession is a listed conversation and the profile it belongs to.
type ImportableSession struct {
	Importable
	Profile    string
	CwdMissing bool
}

// Importable lists the closed conversations of one harness that Outpost did not make. A
// search that is a native id finds that conversation even when the list would not reach it.
func (s *Service) Importable(ctx context.Context, harness, search string, limit int) (ImportList, error) {
	if harness == "" {
		return ImportList{}, errf("invalid", "choose a harness")
	}
	importers := s.importers(harness)
	if len(importers) == 0 {
		return ImportList{}, errf("unavailable", "this machine cannot import %s sessions", harness)
	}
	if limit <= 0 {
		limit = importListLimit
	}
	limit = min(limit, importListMax)
	known, err := s.known(ctx, harness)
	if err != nil {
		return ImportList{}, err
	}
	search = strings.TrimSpace(search)
	var out ImportList
	seen := map[string]bool{}
	add := func(profile string, imp Importable) {
		if known[imp.NativeID] || seen[profile+"\x00"+imp.NativeID] {
			return
		}
		seen[profile+"\x00"+imp.NativeID] = true
		if imp.Live {
			out.Live++
			return
		}
		out.Sessions = append(out.Sessions, ImportableSession{Importable: imp, Profile: profile, CwdMissing: missingDir(imp.Cwd)})
	}
	var firstErr error
	for _, p := range importers {
		if search != "" && !strings.ContainsAny(search, " \t") {
			if one, err := p.imp.ImportLookup(ctx, search); err == nil && one != nil {
				add(p.profile, *one)
			}
		}
		// Outpost's own and open ones are left out below, so ask for enough to fill the list.
		list, err := p.imp.Importable(ctx, ImportQuery{Search: search, Limit: min(limit+len(known)+importListSlack, importListAsk)})
		if err != nil {
			firstErr = cmp.Or(firstErr, err)
			continue
		}
		for _, imp := range list {
			add(p.profile, imp)
		}
	}
	if firstErr != nil && len(out.Sessions) == 0 && out.Live == 0 {
		return ImportList{}, errf("unavailable", "%s", firstErr.Error())
	}
	slices.SortStableFunc(out.Sessions, func(a, b ImportableSession) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	if len(out.Sessions) > limit {
		out.Sessions = out.Sessions[:limit]
	}
	return out, nil
}

func missingDir(dir string) bool {
	if dir == "" || !filepath.IsAbs(dir) {
		return true
	}
	fi, err := os.Stat(dir)
	return err != nil || !fi.IsDir()
}

// importSession carries out session.import: a new session that takes over (or, with fork, a
// copy of) a closed conversation the harness had outside Outpost, with its recent messages.
func (s *Service) importSession(ctx context.Context, cmd Command, may Allowed) (int64, error) {
	var a struct {
		SessionID string `json:"sessionId"`
		Harness   string `json:"harness"`
		Profile   string `json:"profile"`
		NativeID  string `json:"nativeId"`
		Fork      bool   `json:"fork"`
		Mode      string `json:"mode"`
		Title     string `json:"title"`
	}
	if err := json.Unmarshal(cmd.Args, &a); err != nil {
		return 0, errf("invalid", "bad arguments")
	}
	a.NativeID = strings.TrimSpace(a.NativeID)
	if a.NativeID == "" {
		return 0, errf("invalid", "name the conversation to import")
	}
	adapter := s.adapter(a.Harness, a.Profile)
	if adapter == nil {
		return 0, errf("unavailable", "%q is not available on this machine", a.Harness)
	}
	imp, ok := adapter.(Importer)
	if !ok {
		return 0, errf("unavailable", "this machine cannot import %s sessions", a.Harness)
	}
	if a.Fork && adapter.Capabilities().Fork == "" {
		return 0, errf("unavailable", "this agent cannot fork a conversation")
	}
	if a.Mode == "" {
		a.Mode = ModeFullAccess
	}
	if !validMode(a.Mode) {
		return 0, errf("invalid", "unknown permission mode %q", a.Mode)
	}
	if a.Mode == ModeFullAccess && !may.FullAccess {
		return 0, errNoFullAccess
	}
	if a.SessionID == "" {
		a.SessionID = cmp.Or(cmd.SessionID, newID("ses"))
	}
	// One import of a conversation at a time: two at once would both pass the check below.
	defer s.commands.lock("import\x00" + a.Harness + "\x00" + a.NativeID)()
	known, err := s.known(ctx, a.Harness)
	if err != nil {
		return 0, err
	}
	if known[a.NativeID] && !a.Fork {
		return 0, errf("conflict", "this conversation is already an Outpost session")
	}
	found, err := imp.ImportLookup(ctx, a.NativeID)
	if err != nil {
		return 0, errf("unavailable", "%s", err.Error())
	}
	if found == nil {
		return 0, errf("not_found", "no such conversation on this machine")
	}
	if found.Live {
		return 0, errf("conflict", "this conversation is open in another process; close it there first")
	}
	if missingDir(found.Cwd) {
		return 0, errf("invalid", "this conversation's folder is not on this machine any more")
	}
	cwd := found.Cwd
	if s.Folder != nil {
		if cwd, err = s.Folder(found.Cwd); err != nil {
			return 0, err
		}
	}
	messages, err := imp.ImportHistory(ctx, *found, importHistoryLimit+1)
	if errors.Is(err, ErrImportLive) {
		return 0, errf("conflict", "%s", ErrImportLive.Error())
	}
	if err != nil {
		s.Logf("import %s %s: reading its history: %v", a.Harness, a.NativeID, err)
		messages = nil
	}
	cut := len(messages) > importHistoryLimit
	if cut {
		messages = messages[len(messages)-importHistoryLimit:]
	}

	l := s.session(a.SessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if existing, err := s.store.Session(ctx, a.SessionID); err != nil {
		return 0, err
	} else if existing != nil {
		return 0, errf("conflict", "that session already exists")
	}
	now := time.Now().UTC()
	title := strings.TrimSpace(a.Title)
	titleBy := "user"
	if title == "" {
		title, titleBy = strings.TrimSpace(found.Title), "harness"
	}
	if title == "" {
		title = "Imported session"
	}
	sess := &Session{ID: a.SessionID, Harness: a.Harness, Profile: a.Profile, Title: &title, TitleBy: titleBy, Cwd: cwd, Mode: a.Mode,
		Status: StatusIdle, BackgroundTasks: []BackgroundTask{}, External: adapter.Capabilities().External, CreatedAt: now, UpdatedAt: now}
	if found.Model != "" {
		sess.Model = ptr(found.Model)
	}
	if a.Fork {
		sess.ForkedFrom = &ForkedFrom{Title: cmp.Or(strings.TrimSpace(found.Title), "Untitled session"), NativeID: a.NativeID}
	} else {
		sess.NativeID = ptr(a.NativeID)
	}
	s.seedRepositories(ctx, sess, "")
	w := Write{Receipt: &Receipt{CommandID: cmd.ID, SessionID: sess.ID, Op: cmd.Op}, Creates: []string{sess.ID}}
	w.Copies = importedTurns(sess, a.Harness, a.Fork, cut, messages, now)
	w.Changes = append(w.Changes, sess)
	l.loaded = false
	seq, err := s.commit(ctx, w)
	if err != nil {
		return 0, err
	}
	if a.Fork {
		// Made at once, as a fork of an Outpost session is: the copy then no longer depends
		// on the original staying closed.
		id := sess.ID
		l.effects.push(func() {
			if s.closing.Load() {
				return
			}
			l.mu.Lock()
			_, err := s.runtime(context.Background(), l, id, "")
			l.mu.Unlock()
			if err != nil {
				s.Logf("session %s: forking the imported conversation: %v", id, err)
			}
		})
	}
	return seq, nil
}

// importedTurns are the rows that show an imported conversation: a turn for each message the
// person sent, with the replies after it, and a notice first saying where it came from.
func importedTurns(sess *Session, harness string, fork, cut bool, messages []ImportedMessage, now time.Time) []any {
	var rows []any
	turnOrd, itemOrd := 0, 0
	var turn *Turn
	open := func(at time.Time, trigger string) {
		turnOrd++
		turn = &Turn{ID: newID("trn"), SessionID: sess.ID, Ordinal: turnOrd, Status: TurnCompleted, Trigger: trigger, StartedAt: at, EndedAt: ptr(at)}
		rows = append(rows, turn)
	}
	item := func(typ string, at time.Time, b any) {
		itemOrd++
		rows = append(rows, &Item{ID: newID("itm"), SessionID: sess.ID, TurnID: turn.ID, Ordinal: itemOrd, Type: typ, Status: ItemCompleted,
			StartedAt: at, EndedAt: ptr(at), Body: body(b)})
	}
	first := now
	if len(messages) > 0 && !messages[0].At.IsZero() {
		first = messages[0].At
	}
	open(first, "user")
	verb := "Imported"
	if fork {
		verb = "Forked"
	}
	text := verb + " from " + harnessLabel(harness) + "."
	if cut {
		text += " Earlier messages are not shown; the agent still has them."
	} else if len(messages) == 0 {
		text += " Its earlier messages could not be shown; the agent still has them."
	}
	item("notice", first, map[string]string{"tone": "muted", "text": text})
	started := false
	for _, m := range messages {
		at := m.At
		if at.IsZero() {
			at = first
		}
		if m.Role == "user" {
			if started {
				open(at, "user")
			}
			started = true
			item("user_message", at, map[string]any{"text": m.Text, "images": []string{}, "intent": "message"})
		} else {
			started = true
			item("assistant_message", at, map[string]any{"text": m.Text, "streaming": false})
		}
		if turn.EndedAt.Before(at) {
			turn.EndedAt = ptr(at)
		}
	}
	return rows
}

func harnessLabel(h string) string {
	switch h {
	case HarnessClaude:
		return "Claude Code"
	case HarnessCodex:
		return "Codex"
	case HarnessAntigravity:
		return "Gemini"
	case HarnessGrok:
		return "Grok"
	case HarnessOpenCode:
		return "OpenCode"
	case HarnessPi:
		return "Pi"
	}
	return h
}

func (s *Service) registerImport(r *rpc.Router) {
	r.Handle(wire.MethodSessionsImportable, rpc.Typed(func(c *rpc.Call, p *wire.SessionsImportableParams) (any, error) {
		list, err := s.Importable(c.Ctx, p.Harness, wire.Val(p.Search, ""), int(wire.Val(p.Limit, 0)))
		if err != nil {
			return nil, WireError(err)
		}
		out := wire.SessionsImportableResult{Sessions: []wire.ImportableSession{}, Live: int64(list.Live)}
		for _, x := range list.Sessions {
			out.Sessions = append(out.Sessions, wire.ImportableSession{NativeID: x.NativeID, Profile: optional(x.Profile), Title: x.Title,
				Cwd: x.Cwd, Branch: optional(x.Branch), Model: optional(x.Model), UpdatedAt: x.UpdatedAt.UTC().Format(time.RFC3339), CwdMissing: x.CwdMissing})
		}
		return out, nil
	}), false)
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
