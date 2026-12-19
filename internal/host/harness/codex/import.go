package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/liveness"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Importing (session.Importer): the conversations are read through a probe app-server, as the
// catalog's are (`thread/list`, `thread/turns/list`), so listing and reading never touch an open
// session. Neither call takes a thread's writer lock. Taking one over is then Open's ordinary
// resume (thread/resume) or fork (thread/fork).

var _ session.Importer = (*Adapter)(nil)

const (
	importPage      = 100 // thread/list's largest page
	importPages     = 50  // at most this many pages of threads are looked through
	importTurnsPage = 10  // turns per thread/turns/list page; full items can be large
	importTurnPages = 100
)

// threadID is the shape of a Codex thread id (a UUID). It is checked before it names a file.
var threadID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type importThread struct {
	ID         string  `json:"id"`
	Name       *string `json:"name"`
	Preview    string  `json:"preview"`
	Cwd        string  `json:"cwd"`
	Model      *string `json:"model"`
	UpdatedAt  int64   `json:"updatedAt"`
	Originator *string `json:"originator"`
	Parent     *string `json:"parentThreadId"`
	GitInfo    *struct {
		Branch *string `json:"branch"`
	} `json:"gitInfo"`
}

func (a *Adapter) probe() (*runtime, error) { return (&Catalog{Adapter: a}).open() }

// listThreads is one thread/list call. Every provider's threads (modelProviders: [] — left out,
// only the current provider's are listed), from the default interactive sources, not archived,
// most recently updated first.
func listThreads(rt *runtime, params map[string]any) ([]importThread, string, error) {
	params["modelProviders"] = []string{}
	params["archived"] = false
	params["sortKey"] = "updated_at"
	res, err := rt.call("thread/list", params, 30*time.Second)
	if err != nil {
		return nil, "", err
	}
	var body struct {
		Data []importThread `json:"data"`
		Next *string        `json:"nextCursor"`
	}
	if err := json.Unmarshal(res.Result, &body); err != nil {
		return nil, "", fmt.Errorf("Codex's thread list was not understood: %w", err)
	}
	next := ""
	if body.Next != nil {
		next = *body.Next
	}
	return body.Data, next, nil
}

// Importable lists Codex's conversations, newest first. Sub-agents' threads are left out, and
// so are those Outpost started (originator "outpost", its clientInfo name).
func (a *Adapter) Importable(ctx context.Context, q session.ImportQuery) ([]session.Importable, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = importPage
	}
	rt, err := a.probe()
	if err != nil {
		return nil, err
	}
	defer rt.Close()
	home := a.codexHome()
	var out []session.Importable
	cursor := ""
	for page := 0; page < importPages && len(out) < limit; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		params := map[string]any{"limit": importPage}
		if cursor != "" {
			params["cursor"] = cursor
		}
		if s := strings.TrimSpace(q.Search); s != "" {
			params["searchTerm"] = s
		}
		threads, next, err := listThreads(rt, params)
		if err != nil {
			return nil, err
		}
		for _, t := range threads {
			if len(out) == limit {
				break
			}
			if t.Parent != nil && *t.Parent != "" || t.Originator != nil && *t.Originator == "outpost" {
				continue
			}
			if imp, ok := importable(t, home); ok {
				out = append(out, imp)
			}
		}
		if next == "" {
			break
		}
		cursor = next
	}
	return out, ctx.Err()
}

// ImportLookup finds one thread by id. Unlike the list it does not leave out Outpost's own: the
// service knows which of those it still has.
func (a *Adapter) ImportLookup(ctx context.Context, nativeID string) (*session.Importable, error) {
	nativeID = strings.TrimSpace(nativeID)
	if !threadID.MatchString(nativeID) {
		return nil, nil
	}
	rt, err := a.probe()
	if err != nil {
		return nil, err
	}
	defer rt.Close()
	// searchTerm matches titles only, never ids: includedThreadIds finds it.
	threads, _, err := listThreads(rt, map[string]any{"includedThreadIds": []string{nativeID}, "limit": 1})
	if err != nil {
		return nil, err
	}
	for _, t := range threads {
		if t.ID != nativeID || t.Parent != nil && *t.Parent != "" {
			continue
		}
		if imp, ok := importable(t, a.codexHome()); ok {
			return &imp, ctx.Err()
		}
	}
	return nil, ctx.Err()
}

func importable(t importThread, home string) (session.Importable, bool) {
	if !threadID.MatchString(t.ID) {
		return session.Importable{}, false
	}
	title := ""
	if t.Name != nil {
		title = strings.TrimSpace(*t.Name)
	}
	imp := session.Importable{NativeID: t.ID, Title: cmp.Or(title, previewTitle(t.Preview)), Cwd: t.Cwd, Live: live(home, t.ID)}
	if t.Model != nil {
		imp.Model = *t.Model
	}
	if t.GitInfo != nil && t.GitInfo.Branch != nil {
		imp.Branch = *t.GitInfo.Branch
	}
	if t.UpdatedAt > 0 {
		imp.UpdatedAt = time.Unix(t.UpdatedAt, 0).UTC()
	}
	return imp, true
}

// previewTitle is a thread's first prompt as a title: its first line, cut short.
func previewTitle(preview string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(preview), "\n")
	line = strings.TrimSpace(line)
	if r := []rune(line); len(r) > 80 {
		line = strings.TrimSpace(string(r[:79])) + "…"
	}
	return line
}

// live: a Codex process with the thread open holds a lock on
// $CODEX_HOME/thread-writer-locks/<id>.lock. The app-server cannot tell (another process's
// thread is "notLoaded" to it). Where the system cannot tell either (liveness.ErrUnsupported,
// e.g. Windows), it is taken as closed: that is still safe, because Codex refuses a second
// writer ("already has an active writer", -32600), so the import's resume fails rather than
// sharing the thread.
func live(home, id string) bool {
	if home == "" || !threadID.MatchString(id) {
		return false
	}
	locked, err := liveness.Locked(filepath.Join(home, "thread-writer-locks", id+".lock"))
	if errors.Is(err, liveness.ErrUnsupported) {
		return false
	}
	// Another failure to tell is taken as open: never import what may be in use.
	return locked || err != nil
}

// codexHome is the CODEX_HOME the adapter's processes run with (the profile's, when it has one).
func (a *Adapter) codexHome() string {
	env := a.environment()
	home := hostenv.Get(env, "CODEX_HOME")
	if home == "" {
		if h := hostHome(env); h != "" {
			home = filepath.Join(h, ".codex")
		}
	}
	if !filepath.IsAbs(home) {
		return ""
	}
	return home
}

func hostHome(env []string) string {
	if h := hostenv.HomeOf(env); h != "" {
		return h
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return ""
}

type importTurn struct {
	StartedAt   *int64            `json:"startedAt"`
	CompletedAt *int64            `json:"completedAt"`
	Items       []json.RawMessage `json:"items"`
}

// ImportHistory reads the last limit messages, newest turns first a page at a time, so a huge
// thread is never read whole. Only what was said is kept: the person's messages and Codex's
// replies, not reasoning, commands or tool calls.
func (a *Adapter) ImportHistory(ctx context.Context, imp session.Importable, limit int) ([]session.ImportedMessage, error) {
	if !threadID.MatchString(imp.NativeID) {
		return nil, fmt.Errorf("%q is not a Codex thread id", imp.NativeID)
	}
	if limit <= 0 {
		return nil, nil
	}
	rt, err := a.probe()
	if err != nil {
		return nil, err
	}
	defer rt.Close()
	var turns [][]session.ImportedMessage // newest first
	count := 0
	cursor := ""
	for page := 0; page < importTurnPages && count < limit; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		params := map[string]any{"threadId": imp.NativeID, "limit": importTurnsPage, "sortDirection": "desc", "itemsView": "full"}
		if cursor != "" {
			params["cursor"] = cursor
		}
		res, err := rt.call("thread/turns/list", params, 60*time.Second)
		if err != nil {
			return nil, err
		}
		var body struct {
			Data []importTurn `json:"data"`
			Next *string      `json:"nextCursor"`
		}
		if err := json.Unmarshal(res.Result, &body); err != nil {
			return nil, fmt.Errorf("Codex's turns were not understood: %w", err)
		}
		for _, t := range body.Data {
			msgs := turnMessages(t)
			turns = append(turns, msgs)
			count += len(msgs)
		}
		if body.Next == nil || *body.Next == "" {
			break
		}
		cursor = *body.Next
	}
	var out []session.ImportedMessage
	for _, msgs := range slices.Backward(turns) {
		out = append(out, msgs...)
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, ctx.Err()
}

// turnMessages are a turn's messages in order. A turn's items carry no times of their own, so
// each is given the turn's start.
func turnMessages(t importTurn) []session.ImportedMessage {
	var at time.Time
	if t.StartedAt != nil && *t.StartedAt > 0 {
		at = time.Unix(*t.StartedAt, 0).UTC()
	} else if t.CompletedAt != nil && *t.CompletedAt > 0 {
		at = time.Unix(*t.CompletedAt, 0).UTC()
	}
	var out []session.ImportedMessage
	for _, raw := range t.Items {
		var item struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &item) != nil {
			continue
		}
		switch item.Type {
		case "userMessage":
			var parts []string
			for _, c := range item.Content {
				if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
					parts = append(parts, c.Text)
				}
			}
			if text := strings.Join(parts, "\n\n"); text != "" {
				out = append(out, session.ImportedMessage{Role: "user", Text: text, At: at})
			}
		case "agentMessage":
			if strings.TrimSpace(item.Text) != "" {
				out = append(out, session.ImportedMessage{Role: "assistant", Text: item.Text, At: at})
			}
		}
	}
	return out
}
