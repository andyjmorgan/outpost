package claudecode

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
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Importing: the conversations Claude Code wrote outside Outpost, read from its transcripts
// (<config>/projects/<encoded cwd>/<uuid>.jsonl) and never written to.

var _ session.Importer = (*Adapter)(nil)

const (
	importDefaultLimit = 100
	importMaxReads     = 2000 // transcripts read for one list, at most
	importHeadBytes    = 256 << 10
	importTailBytes    = 256 << 10
	importMaxLine      = 32 << 20 // longer history lines (pasted images) are skipped
	importRecentWrite  = 10 * time.Second
	importCacheMax     = 5000
)

// configDir is the CLI's config directory for this adapter's profile.
func (a *Adapter) configDir() string {
	env := a.environment()
	return cmp.Or(lookup(env, "CLAUDE_CONFIG_DIR"), filepath.Join(hostenv.HomeOf(env), ".claude"))
}

// Importable lists the transcripts newest first. Only the newest are read, until the limit is
// filled (a search may read more, up to importMaxReads).
func (a *Adapter) Importable(ctx context.Context, q session.ImportQuery) ([]session.Importable, error) {
	dir := a.configDir()
	limit := q.Limit
	if limit <= 0 {
		limit = importDefaultLimit
	}
	paths, err := filepath.Glob(filepath.Join(dir, "projects", "*", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	type file struct {
		path string
		fi   os.FileInfo
	}
	files := make([]file, 0, len(paths))
	for _, p := range paths {
		if !uuidRE.MatchString(strings.TrimSuffix(filepath.Base(p), ".jsonl")) {
			continue
		}
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			files = append(files, file{p, fi})
		}
	}
	slices.SortFunc(files, func(x, y file) int { return y.fi.ModTime().Compare(x.fi.ModTime()) })
	search := strings.ToLower(strings.TrimSpace(q.Search))
	live := liveSessions(dir)
	now := time.Now()
	out := []session.Importable{}
	for i, f := range files {
		if len(out) >= limit || i >= importMaxReads {
			break
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		info := transcriptInfo(f.path, f.fi)
		if !info.importable() {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(info.title()), search) && !strings.Contains(strings.ToLower(info.firstPrompt), search) {
			continue
		}
		out = append(out, info.importableAt(f.path, f.fi, live, now))
	}
	return out, nil
}

// ImportLookup finds the transcript named nativeID; nil when there is none, or none that can be
// imported (no folder, or only a sub-agent's conversation).
func (a *Adapter) ImportLookup(ctx context.Context, nativeID string) (*session.Importable, error) {
	dir := a.configDir()
	path, fi := findTranscript(dir, nativeID)
	if path == "" {
		return nil, nil
	}
	info := transcriptInfo(path, fi)
	if !info.importable() {
		return nil, nil
	}
	imp := info.importableAt(path, fi, liveSessions(dir), time.Now())
	return &imp, nil
}

// ImportHistory streams the transcript and keeps the last limit messages: the person's prompts
// and the assistant's text, a run of assistant replies joined into one.
func (a *Adapter) ImportHistory(ctx context.Context, imp session.Importable, limit int) ([]session.ImportedMessage, error) {
	path, _ := findTranscript(a.configDir(), imp.NativeID)
	if path == "" {
		return nil, errors.New("no transcript for this conversation")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readHistory(ctx, f, limit)
}

func findTranscript(dir, id string) (string, os.FileInfo) {
	if !uuidRE.MatchString(id) {
		return "", nil
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "projects", "*", id+".jsonl"))
	var best string
	var bestFi os.FileInfo
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if bestFi == nil || fi.ModTime().After(bestFi.ModTime()) {
			best, bestFi = p, fi
		}
	}
	return best, bestFi
}

// -- transcript records --------------------------------------------------------

// importRecord is the part of a transcript line import reads.
type importRecord struct {
	Type             string `json:"type"`
	Cwd              string `json:"cwd"`
	GitBranch        string `json:"gitBranch"`
	IsSidechain      bool   `json:"isSidechain"`
	IsMeta           bool   `json:"isMeta"`
	IsCompactSummary bool   `json:"isCompactSummary"`
	CustomTitle      string `json:"customTitle"`
	AITitle          string `json:"aiTitle"`
	LastPrompt       string `json:"lastPrompt"`
	Timestamp        string `json:"timestamp"`
	Message          *struct {
		Role    string          `json:"role"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type textBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// texts is a message's text: the string, or its text blocks (not tool results, thinking or
// tool calls).
func (r *importRecord) texts() []string {
	if r.Message == nil || len(r.Message.Content) == 0 {
		return nil
	}
	var s string
	if json.Unmarshal(r.Message.Content, &s) == nil {
		return []string{s}
	}
	var blocks []textBlock
	if json.Unmarshal(r.Message.Content, &blocks) != nil {
		return nil
	}
	var out []string
	for _, b := range blocks {
		if b.Type == "text" {
			out = append(out, b.Text)
		}
	}
	return out
}

// The CLI's own wrappers in a user message (slash commands and their output, caveats, task
// notifications, reminders, editor context): not something the person wrote.
var userNoise = []string{"<command-name>", "<command-message>", "<command-args>", "<local-command-", "<task-notification>",
	"<system-reminder>", "<ide_", "<user-prompt-submit-hook>", "Caveat: The messages below were generated by the user while running local commands",
	"[Request interrupted by user"}

func noisy(s string) bool {
	for _, n := range userNoise {
		if strings.HasPrefix(s, n) {
			return true
		}
	}
	return false
}

// userText is what the person wrote in a user record; "" for anything else.
func (r *importRecord) userText() string {
	if r.Type != "user" || r.IsMeta || r.IsSidechain || r.IsCompactSummary {
		return ""
	}
	var parts []string
	for _, t := range r.texts() {
		if t = strings.TrimSpace(t); t != "" && !noisy(t) {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n")
}

// assistantText is an assistant record's reply text; "" for tool calls and thinking only.
func (r *importRecord) assistantText() string {
	if r.Type != "assistant" || r.IsSidechain || r.Message == nil || r.Message.Model == "<synthetic>" {
		return ""
	}
	var parts []string
	for _, t := range r.texts() {
		if t = strings.TrimSpace(t); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n")
}

// -- listing -----------------------------------------------------------------------

type importInfo struct {
	cwd, branch, model                  string
	cwds                                []string // every folder it worked in, oldest first, each once
	custom, ai, lastPrompt, firstPrompt string
	main, side                          bool // saw a main-thread / sidechain message
}

func (i *importInfo) importable() bool { return i.cwd != "" && (i.main || !i.side) }

// title by precedence: a /rename, the CLI's own title, the last prompt, the first prompt.
func (i *importInfo) title() string {
	return cmp.Or(i.custom, i.ai, i.lastPrompt, i.firstPrompt)
}

func (i *importInfo) importableAt(path string, fi os.FileInfo, live map[string]liveProc, now time.Time) session.Importable {
	id := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	return session.Importable{NativeID: id, Title: cutTitle(i.title()), Cwd: i.folder(), Branch: i.branch, Model: i.model,
		UpdatedAt: fi.ModTime().UTC(), Live: now.Sub(fi.ModTime()) < importRecentWrite || live[id].running()}
}

// folder is where an imported conversation carries on: the last folder it worked in that is
// still there. A conversation often ends in a worktree Claude made (<repo>/.claude/worktrees/<name>)
// and removed since; its repository is the next best place. The CLI finds a conversation by its
// id from any folder. When none is left, the last folder, which the list shows as gone.
func (i *importInfo) folder() string {
	for k := len(i.cwds) - 1; k >= 0; k-- {
		if isDir(i.cwds[k]) {
			return i.cwds[k]
		}
	}
	for k := len(i.cwds) - 1; k >= 0; k-- {
		if root := worktreeRepo(i.cwds[k]); root != "" && isDir(root) {
			return root
		}
	}
	return i.cwd
}

// worktreeRepo is the repository a Claude worktree folder belongs to, or "" for another folder.
func worktreeRepo(dir string) string {
	dir = filepath.Clean(dir)
	marker := string(filepath.Separator) + filepath.Join(".claude", "worktrees") + string(filepath.Separator)
	if k := strings.Index(dir+string(filepath.Separator), marker); k > 0 {
		return dir[:k]
	}
	return ""
}

func isDir(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir()
}

func cutTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 200 {
		return string(r[:200])
	}
	return s
}

func (i *importInfo) see(line []byte, head bool) {
	var r importRecord
	if json.Unmarshal(line, &r) != nil {
		return
	}
	trim := func(s string) string { return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "⑂")) }
	switch r.Type {
	case "custom-title":
		i.custom = cmp.Or(trim(r.CustomTitle), i.custom)
		return
	case "ai-title":
		i.ai = cmp.Or(trim(r.AITitle), i.ai)
		return
	case "last-prompt":
		i.lastPrompt = cmp.Or(strings.TrimSpace(r.LastPrompt), i.lastPrompt)
		return
	}
	if r.IsSidechain {
		if r.Type == "user" || r.Type == "assistant" {
			i.side = true
		}
		return
	}
	i.cwd = cmp.Or(r.Cwd, i.cwd)
	if r.Cwd != "" && !slices.Contains(i.cwds, r.Cwd) {
		i.cwds = append(i.cwds, r.Cwd)
	}
	i.branch = cmp.Or(r.GitBranch, i.branch)
	switch r.Type {
	case "user":
		i.main = true
		if head && i.firstPrompt == "" {
			if t := r.userText(); t != "" && !strings.HasPrefix(t, "<") {
				i.firstPrompt = t
			}
		}
	case "assistant":
		i.main = true
		if r.Message != nil && r.Message.Model != "" && r.Message.Model != "<synthetic>" {
			i.model = r.Message.Model
		}
	}
}

// importCache keeps each transcript's info by its size and mtime: a list reads the newest
// transcripts every time.
var importCache = struct {
	sync.Mutex
	m map[string]cachedImport
}{m: map[string]cachedImport{}}

type cachedImport struct {
	size int64
	mod  time.Time
	info importInfo
}

// transcriptInfo reads the head (first prompt and the start) and a bounded tail (the latest
// title, folder, branch and model) of a transcript.
func transcriptInfo(path string, fi os.FileInfo) importInfo {
	importCache.Lock()
	c, ok := importCache.m[path]
	importCache.Unlock()
	if ok && c.size == fi.Size() && c.mod.Equal(fi.ModTime()) {
		return c.info
	}
	var info importInfo
	f, err := os.Open(path)
	if err != nil {
		return info
	}
	defer f.Close()
	size := fi.Size()
	head := make([]byte, min(size, importHeadBytes))
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	lines := bytes.Split(head, []byte("\n"))
	if int64(n) < size && len(lines) > 0 {
		lines = lines[:len(lines)-1] // cut mid-line
	}
	for _, l := range lines {
		info.see(l, true)
	}
	if done := int64(n); size > done {
		from := max(done, size-importTailBytes)
		buf := make([]byte, size-from)
		m, _ := f.ReadAt(buf, from)
		tail := bytes.Split(buf[:m], []byte("\n"))
		if from > done && len(tail) > 0 {
			tail = tail[1:] // cut mid-line
		}
		for _, l := range tail {
			info.see(l, false)
		}
	}
	importCache.Lock()
	if len(importCache.m) >= importCacheMax {
		clear(importCache.m)
	}
	importCache.m[path] = cachedImport{size: size, mod: fi.ModTime(), info: info}
	importCache.Unlock()
	return info
}

// -- history ------------------------------------------------------------------------

func readHistory(ctx context.Context, r io.Reader, limit int) ([]session.ImportedMessage, error) {
	if limit <= 0 {
		return []session.ImportedMessage{}, nil
	}
	br := bufio.NewReaderSize(r, 1<<20)
	var out []session.ImportedMessage
	lastAssistant := false
	for n := 0; ; n++ {
		if n%1000 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		line, err := readLine(br)
		if len(line) > 0 && (bytes.Contains(line, []byte(`"type":"user"`)) || bytes.Contains(line, []byte(`"type":"assistant"`))) {
			var rec importRecord
			if json.Unmarshal(line, &rec) == nil && !rec.IsSidechain {
				at, _ := time.Parse(time.RFC3339Nano, rec.Timestamp)
				switch rec.Type {
				case "user":
					if t := rec.userText(); t != "" {
						out = append(out, session.ImportedMessage{Role: "user", Text: t, At: at})
						lastAssistant = false
					}
				case "assistant":
					if t := rec.assistantText(); t != "" {
						if lastAssistant && len(out) > 0 {
							out[len(out)-1].Text += "\n\n" + t
						} else {
							out = append(out, session.ImportedMessage{Role: "assistant", Text: t, At: at})
							lastAssistant = true
						}
					}
				}
			}
		}
		// Keep at most a little over limit: the last one may still grow.
		if len(out) > 2*limit+64 {
			out = slices.Clone(out[len(out)-limit-1:])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	if out == nil {
		out = []session.ImportedMessage{}
	}
	return out, nil
}

// readLine reads one line without its newline; a line longer than importMaxLine is read past
// and returned empty.
func readLine(br *bufio.Reader) ([]byte, error) {
	var buf []byte
	tooLong := false
	for {
		part, err := br.ReadSlice('\n')
		if !tooLong {
			if len(buf)+len(part) > importMaxLine {
				tooLong, buf = true, nil
			} else {
				buf = append(buf, part...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimRight(buf, "\r\n"), err
	}
}

// -- live conversations ----------------------------------------------------------

// liveProc is a CLI's entry in <config>/sessions/<pid>.json.
type liveProc struct {
	pid       int
	procStart string
}

// running: the pid is alive and, where it can be checked, the same process that wrote the file
// (a reused pid has another start time).
func (p liveProc) running() bool {
	if p.pid <= 0 || !procgroup.Alive(p.pid) {
		return false
	}
	if p.procStart == "" {
		return true
	}
	start, ok := procStartOf(p.pid)
	return !ok || start == p.procStart
}

// liveSessions are the conversations the CLI's session files name, by session id.
func liveSessions(dir string) map[string]liveProc {
	out := map[string]liveProc{}
	paths, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var m struct {
			PID       int    `json:"pid"`
			SessionID string `json:"sessionId"`
			ProcStart string `json:"procStart"`
		}
		if json.Unmarshal(data, &m) != nil || m.SessionID == "" {
			continue
		}
		if m.PID == 0 {
			m.PID, _ = strconv.Atoi(strings.TrimSuffix(filepath.Base(p), ".json"))
		}
		lp := liveProc{pid: m.PID, procStart: m.ProcStart}
		// Two files for one session (a pid reused after a crash): a running one wins.
		if prev, ok := out[m.SessionID]; !ok || !prev.running() {
			out[m.SessionID] = lp
		}
	}
	return out
}

// procStartOf is a process's start time in clock ticks since boot (field 22 of
// /proc/<pid>/stat), as the CLI writes it; false where it cannot be read (not Linux).
func procStartOf(pid int) (string, bool) {
	if goruntime.GOOS != "linux" {
		return "", false
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", false
	}
	// The command name (field 2) is in parentheses and may hold spaces; fields resume after
	// the last ')'. Field 3 is the first after it, so field 22 is the 20th.
	i := bytes.LastIndexByte(data, ')')
	if i < 0 {
		return "", false
	}
	fields := strings.Fields(string(data[i+1:]))
	if len(fields) < 20 {
		return "", false
	}
	return fields[19], true
}
