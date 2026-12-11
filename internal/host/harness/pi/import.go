package pi

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Importing (session.Importer): the conversations Pi wrote outside Outpost, read straight from
// its session files and never written to. Pi keeps one JSONL file a conversation, under
// <agent dir>/sessions/--<folder>--/<time>_<id>.jsonl, or flat in a session folder of the
// person's choosing. The first line is a header naming the conversation and its folder; the
// rest is a tree of entries (id, parentId), and the conversation's current branch is the path
// from the last entry written back to the root, as Pi reopens it.

var _ session.Importer = (*Adapter)(nil)

const (
	importDefaultLimit = 100
	importMaxReads     = 2000      // session files read for one list, at most
	importHeadBytes    = 256 << 10 // decoded from the start for the first prompt
	importHeadMax      = 4 << 20   // and further, only while the first prompt is still not found
	importTailBytes    = 256 << 10 // decoded at the end for the latest activity
	importMaxLine      = 32 << 20  // longer lines (pasted images) are read past
	importRecentWrite  = 10 * time.Second
	importCacheMax     = 5000
)

// sessionID is the shape Pi allows for a conversation id. It is checked before it names a file.
var sessionID = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$`)

func (a *Adapter) env() []string {
	if a.Env != nil {
		return a.Env()
	}
	return os.Environ()
}

// expand is a path Pi reads from a setting: ~ is the home folder. A relative path is relative
// to the folder Pi starts in, so it names no one place: "".
func expand(p, home string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home == "" {
			return ""
		}
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		return ""
	}
	return filepath.Clean(p)
}

// sessionFiles are where this adapter's Pi keeps its conversations, as Pi works it out:
// PI_CODING_AGENT_SESSION_DIR, else the sessionDir setting, each a flat folder of files; else
// a folder per working folder under <agent dir>/sessions. The agent dir is PI_CODING_AGENT_DIR,
// else ~/.pi/agent.
func (a *Adapter) sessionFiles(name string) []string {
	env := a.env()
	home := hostenv.HomeOf(env)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	agentDir := ""
	if d := hostenv.Get(env, "PI_CODING_AGENT_DIR"); d != "" {
		agentDir = expand(d, home)
	} else if home != "" {
		agentDir = filepath.Join(home, ".pi", "agent")
	}
	if d := hostenv.Get(env, "PI_CODING_AGENT_SESSION_DIR"); d != "" {
		if dir := expand(d, home); dir != "" {
			return glob(filepath.Join(dir, name))
		}
		return nil
	}
	if agentDir == "" {
		return nil
	}
	if data, err := os.ReadFile(filepath.Join(agentDir, "settings.json")); err == nil {
		var s struct {
			SessionDir string `json:"sessionDir"`
		}
		if json.Unmarshal(data, &s) == nil && strings.TrimSpace(s.SessionDir) != "" {
			if dir := expand(s.SessionDir, home); dir != "" {
				return glob(filepath.Join(dir, name))
			}
			return nil
		}
	}
	return glob(filepath.Join(agentDir, "sessions", "*", name))
}

func glob(pattern string) []string {
	paths, _ := filepath.Glob(pattern)
	return paths
}

type sessionFile struct {
	path string
	fi   os.FileInfo
}

func statFiles(paths []string) []sessionFile {
	files := make([]sessionFile, 0, len(paths))
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			files = append(files, sessionFile{p, fi})
		}
	}
	return files
}

// Importable lists the conversations newest first. Only the newest files are read, until the
// limit is filled (a search may read more, up to importMaxReads).
func (a *Adapter) Importable(ctx context.Context, q session.ImportQuery) ([]session.Importable, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = importDefaultLimit
	}
	files := statFiles(a.sessionFiles("*.jsonl"))
	slices.SortFunc(files, func(x, y sessionFile) int { return y.fi.ModTime().Compare(x.fi.ModTime()) })
	search := strings.ToLower(strings.TrimSpace(q.Search))
	live := openFolders()
	now := time.Now()
	out := []session.Importable{}
	for i, f := range files {
		if len(out) >= limit || i >= importMaxReads {
			break
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		info := fileInfo(f.path, f.fi)
		if !info.importable() {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(info.name), search) && !strings.Contains(strings.ToLower(info.firstPrompt), search) {
			continue
		}
		out = append(out, info.importableAt(f.fi, live, now))
	}
	return out, nil
}

// ImportLookup finds the conversation with this id; nil when there is none.
func (a *Adapter) ImportLookup(ctx context.Context, nativeID string) (*session.Importable, error) {
	path, fi, info := a.find(nativeID, "")
	if path == "" {
		return nil, ctx.Err()
	}
	imp := info.importableAt(fi, openFolders(), time.Now())
	return &imp, ctx.Err()
}

// find is the newest file whose header names the conversation id, and the working folder cwd
// unless that is "": an id the person chose (pi --session-id daily) may be in use in several
// folders. Pi names the file <time>_<id>.jsonl; one the person named themselves
// (pi --session notes.jsonl) is found by reading every file's first line, as Pi does.
func (a *Adapter) find(id, cwd string) (string, os.FileInfo, importInfo) {
	id = strings.TrimSpace(id)
	if !sessionID.MatchString(id) {
		return "", nil, importInfo{}
	}
	if path, fi, info := newest(id, cwd, statFiles(a.sessionFiles("*_"+id+".jsonl"))); path != "" {
		return path, fi, info
	}
	var named []sessionFile
	for _, f := range statFiles(a.sessionFiles("*.jsonl")) {
		if headerID(f.path) == id {
			named = append(named, f)
		}
	}
	return newest(id, cwd, named)
}

// headerID is the conversation id in a session file's first line, read alone: "" without one.
func headerID(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	line, _, _, _ := readLine(bufio.NewReaderSize(io.LimitReader(f, 64<<10), 4<<10))
	var info importInfo
	info.header(line)
	return info.id
}

func newest(id, cwd string, files []sessionFile) (string, os.FileInfo, importInfo) {
	var best string
	var bestFi os.FileInfo
	var bestInfo importInfo
	for _, f := range files {
		info := fileInfo(f.path, f.fi)
		if info.id != id || !info.importable() || cwd != "" && folderKey(info.cwd) != folderKey(cwd) {
			continue
		}
		if bestFi == nil || f.fi.ModTime().After(bestFi.ModTime()) {
			best, bestFi, bestInfo = f.path, f.fi, info
		}
	}
	return best, bestFi, bestInfo
}

// ImportHistory reads the messages on the conversation's current branch and keeps the last
// limit: the person's prompts and Pi's replies, a run of replies joined into one. Tool calls
// and their results, reasoning, summaries and other branches are left out.
func (a *Adapter) ImportHistory(ctx context.Context, imp session.Importable, limit int) ([]session.ImportedMessage, error) {
	path, _, _ := a.find(imp.NativeID, imp.Cwd)
	if path == "" {
		return nil, errors.New("no session file for this conversation")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readHistory(ctx, f, limit)
}

// -- session file entries -------------------------------------------------------------

// entry is the part of a session file line import reads.
type entry struct {
	Type      string         `json:"type"`
	ID        string         `json:"id"`
	ParentID  *string        `json:"parentId"`
	Timestamp string         `json:"timestamp"`
	Cwd       string         `json:"cwd"`  // the header's
	Name      *string        `json:"name"` // session_info's
	Message   *importMessage `json:"message"`
}

type importMessage struct {
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	Timestamp float64         `json:"timestamp"` // Unix milliseconds
}

// text is a message's text: the string, or its text blocks joined by sep (not images,
// reasoning or tool calls).
func (m *importMessage) text(sep string) string {
	if m == nil || len(m.Content) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(m.Content, &s) == nil {
		return strings.TrimSpace(s)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(m.Content, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if t := strings.TrimSpace(b.Text); b.Type == "text" && t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, sep)
}

// at is when a message was written: its own time, else its entry's.
func (e *entry) at() time.Time {
	if e.Message != nil && e.Message.Timestamp > 0 {
		return time.UnixMilli(int64(e.Message.Timestamp)).UTC()
	}
	t, _ := time.Parse(time.RFC3339Nano, e.Timestamp)
	return t.UTC()
}

// said is a message the person or Pi wrote: user or assistant, with text.
func (e *entry) said() (role, text string) {
	if e.Type != "message" || e.Message == nil || (e.Message.Role != "user" && e.Message.Role != "assistant") {
		return "", ""
	}
	return e.Message.Role, e.Message.text("\n\n")
}

// -- listing ------------------------------------------------------------------------------

type importInfo struct {
	id, cwd     string
	created     time.Time
	name        string // the latest session_info's, which a later one may clear
	firstPrompt string
	active      time.Time
	messages    bool
}

// importable: a readable header with a folder, and something said.
func (i *importInfo) importable() bool { return i.id != "" && i.cwd != "" && i.messages }

// importableAt names no model: which one applies depends on the branch, and Pi restores it
// itself when it reopens the conversation.
func (i *importInfo) importableAt(fi os.FileInfo, live map[string]bool, now time.Time) session.Importable {
	// As Pi's own list: the last message, else when it began, else the file's time.
	updated := i.active
	if updated.IsZero() {
		updated = i.created
	}
	if updated.IsZero() {
		updated = fi.ModTime().UTC()
	}
	return session.Importable{NativeID: i.id, Title: cutTitle(cmp.Or(i.name, i.firstPrompt)), Cwd: i.cwd,
		UpdatedAt: updated, Live: now.Sub(fi.ModTime()) < importRecentWrite || live[folderKey(i.cwd)]}
}

func cutTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 200 {
		return string(r[:200])
	}
	return s
}

// header reads the first line: a session header naming the conversation, or nothing.
func (i *importInfo) header(line []byte) bool {
	var e entry
	if json.Unmarshal(line, &e) != nil || e.Type != "session" || !sessionID.MatchString(e.ID) {
		return false
	}
	i.id, i.cwd = e.ID, e.Cwd
	if t, err := time.Parse(time.RFC3339Nano, e.Timestamp); err == nil {
		i.created = t.UTC()
	}
	return true
}

func (i *importInfo) see(line []byte, head bool) {
	// Most lines are tool output: only the kinds read here are decoded.
	if !bytes.Contains(line, []byte(`"type":"message"`)) && !bytes.Contains(line, []byte(`"type":"session_info"`)) {
		return
	}
	var e entry
	if json.Unmarshal(line, &e) != nil {
		return
	}
	switch e.Type {
	case "session_info":
		i.name = ""
		if e.Name != nil {
			i.name = strings.TrimSpace(*e.Name)
		}
	case "message":
		if e.Message == nil || e.Message.Role != "user" && e.Message.Role != "assistant" {
			return
		}
		i.messages = true
		if at := e.at(); at.After(i.active) {
			i.active = at
		}
		if head && e.Message.Role == "user" && i.firstPrompt == "" {
			i.firstPrompt = e.Message.text(" ")
		}
	}
}

// importCache keeps each file's info by its size and mtime: a list reads the newest files every
// time.
var importCache = struct {
	sync.Mutex
	m map[string]cachedImport
}{m: map[string]cachedImport{}}

type cachedImport struct {
	size int64
	mod  time.Time
	info importInfo
}

// fileInfo reads a session file once: the header, the start (the first prompt) and the end (the
// latest message) are decoded, and between them only the lines that name the conversation.
func fileInfo(path string, fi os.FileInfo) importInfo {
	importCache.Lock()
	c, ok := importCache.m[path]
	importCache.Unlock()
	if ok && c.size == fi.Size() && c.mod.Equal(fi.ModTime()) {
		return c.info
	}
	info := readInfo(path, fi.Size())
	importCache.Lock()
	if len(importCache.m) >= importCacheMax {
		clear(importCache.m)
	}
	importCache.m[path] = cachedImport{size: fi.Size(), mod: fi.ModTime(), info: info}
	importCache.Unlock()
	return info
}

func readInfo(path string, size int64) importInfo {
	var info importInfo
	f, err := os.Open(path)
	if err != nil {
		return info
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 64<<10)
	var done int64
	first := true
	for {
		line, n, _, err := readLine(br)
		done += n
		if first {
			if len(bytes.TrimSpace(line)) == 0 && err == nil {
				continue
			}
			if !info.header(line) {
				return importInfo{}
			}
			first = false
		} else {
			info.see(line, true)
		}
		if err != nil || done >= importHeadMax || done >= importHeadBytes && info.firstPrompt != "" {
			break
		}
	}
	if first {
		return importInfo{}
	}
	for {
		middle := done < size-importTailBytes
		line, n, cut, err := readLine(br)
		done += n
		// Most of a long file is tool output, which is not decoded: only a name given there.
		if !cut && (!middle || bytes.Contains(line, []byte(`"type":"session_info"`))) {
			info.see(line, false)
		}
		if err != nil {
			break
		}
	}
	return info
}

// readLine reads one line without its newline, and how many bytes it took; a line longer than
// importMaxLine is read past and returned cut to its first bytes.
func readLine(br *bufio.Reader) (line []byte, n int64, cut bool, err error) {
	var buf []byte
	for {
		part, rerr := br.ReadSlice('\n')
		n += int64(len(part))
		if !cut {
			if len(buf)+len(part) > importMaxLine {
				cut = true
				buf = append(buf, part[:min(len(part), max(0, 4096-len(buf)))]...)
			} else {
				buf = append(buf, part...)
			}
		}
		if errors.Is(rerr, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimRight(buf, "\r\n"), n, cut, rerr
	}
}

// -- history --------------------------------------------------------------------------------

// The start of an entry's line as Pi writes it: {"type":…,"id":…,"parentId":…. A line too
// long to decode is still placed in the tree by it.
var (
	lineID     = regexp.MustCompile(`^\{"type":"[^"]*","id":"([^"]+)"`)
	lineParent = regexp.MustCompile(`^\{"type":"[^"]*","id":"[^"]+","parentId":(?:null|"([^"]+)")`)
)

// readHistory reads the file twice: the tree first, to find the current branch (the path from
// the last entry back to the root), then the messages on it, in the order they were written.
func readHistory(ctx context.Context, f io.ReadSeeker, limit int) ([]session.ImportedMessage, error) {
	if limit <= 0 {
		return []session.ImportedMessage{}, nil
	}
	parents := map[string]string{}
	leaf := ""
	err := eachLine(ctx, f, func(line []byte, whole bool) {
		var id, parent string
		if whole {
			var e struct {
				Type     string  `json:"type"`
				ID       string  `json:"id"`
				ParentID *string `json:"parentId"`
			}
			if json.Unmarshal(line, &e) != nil || e.Type == "session" || e.ID == "" {
				return
			}
			id = e.ID
			if e.ParentID != nil {
				parent = *e.ParentID
			}
		} else {
			m := lineID.FindSubmatch(line)
			if m == nil {
				return
			}
			id = string(m[1])
			if p := lineParent.FindSubmatch(line); p != nil {
				parent = string(p[1])
			}
		}
		parents[id] = parent
		leaf = id
	})
	if err != nil {
		return nil, err
	}
	// A version 1 file (before the tree, which Pi migrates when it next opens it) has no ids:
	// every message is on its one line of conversation.
	var branch map[string]bool
	if leaf != "" {
		branch = map[string]bool{}
		for id := leaf; id != "" && !branch[id]; id = parents[id] {
			branch[id] = true
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	var out []session.ImportedMessage
	lastAssistant := false
	err = eachLine(ctx, f, func(line []byte, whole bool) {
		if !whole || !bytes.Contains(line, []byte(`"type":"message"`)) {
			return
		}
		var e entry
		if json.Unmarshal(line, &e) != nil || branch != nil && !branch[e.ID] {
			return
		}
		role, text := e.said()
		if text == "" {
			return
		}
		if role == "assistant" && lastAssistant && len(out) > 0 {
			out[len(out)-1].Text += "\n\n" + text
		} else {
			out = append(out, session.ImportedMessage{Role: role, Text: text, At: e.at()})
		}
		lastAssistant = role == "assistant"
		// Keep at most a little over limit: the last one may still grow.
		if len(out) > 2*limit+64 {
			out = slices.Clone(out[len(out)-limit-1:])
		}
	})
	if err != nil {
		return nil, err
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	if out == nil {
		out = []session.ImportedMessage{}
	}
	return out, nil
}

// eachLine calls fn with each line; whole is false for one cut short at importMaxLine.
func eachLine(ctx context.Context, r io.Reader, fn func(line []byte, whole bool)) error {
	br := bufio.NewReaderSize(r, 1<<20)
	for n := 0; ; n++ {
		if n%1000 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		line, _, cut, err := readLine(br)
		if len(line) > 0 {
			fn(line, !cut)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
