package registry

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc64"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// ErrNoSuchMessage is TranscriptHistory's answer to a before that names no message.
var ErrNoSuchMessage = errors.New("no message has that uuid")

const (
	// HistoryIndexBudget is the memory the history indexes kept between calls may take together,
	// by their own estimate (the entries, their strings and the order): about 130 bytes a message.
	HistoryIndexBudget = 32 * 1024 * 1024
	// fingerprintBytes is how many bytes before the end of what was indexed are kept, to tell a
	// file that only grew from one that was rewritten.
	fingerprintBytes = 256
	entryBytes       = 48
)

var crcTable = crc64.MakeTable(crc64.ECMA)

// source is one transcript file of a session: its own, or a sub-agent's (parent is the Agent
// tool_use that spawned it; its sidechain entries are kept and tagged with it).
type source struct {
	standaloneAgent bool // read just this agent, including its sidechain messages
	path            string
	parent          string
}

// entry is one message in a transcript's index: where its line is, when it sorts and its uuid.
// An index holds no content, so a history call's memory follows the page, not the transcript.
type entry struct {
	at   string // its transcript time, or the latest one before it in its own file when it has none or an earlier one
	uuid string
	off  int64
	size int
}

// message is the history message of the line at off in this file, or nil when the line is not
// one. Indexing and reading a page back both go through here, so they agree on what a message is.
func (s source) message(line []byte, off int64) *wire.ClaudeHistoryMessage {
	v, ok := decode(line)
	if !ok {
		return nil
	}
	msg := message(v, s.standaloneAgent || s.parent != "")
	if msg == nil {
		return nil
	}
	if s.parent != "" {
		msg.ParentToolUseID = wire.Ptr(s.parent)
	}
	if msg.UUID == "" {
		msg.UUID = standInUUID(filepath.Base(s.path), off)
	}
	return msg
}

// standInUUID is the uuid of a message line that carries none: a hash of its transcript file's
// base name and its byte offset in UUID shape (version 8), so it is the same on every call.
func standInUUID(base string, off int64) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d", base, off))
	b := sum[:16]
	b[6] = b[6]&0x0f | 0x80
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// fileIndex is the index of one transcript file: an entry per message of its whole lines, in
// file order, and what is needed to go on from where the last read stopped.
type fileIndex struct {
	info    os.FileInfo // the file as it was at the last read
	end     int64       // past the last whole line read
	tail    []byte      // the fingerprintBytes before end
	sum     uint64      // the CRC-64 of the bytes before end
	last    string      // the at of the last entry
	entries []entry
	strings int64 // the bytes of the entries' strings
	resets  int   // times the file was indexed again from its start
}

// refresh reads the whole lines the file gained since the last call. A last line without its
// newline (the CLI is writing it) is left for the call that finds it whole, and end stays before
// it. A file that is not the one indexed with more appended is indexed again from its start, see
// continuedBy. changed says the entries may not be the last call's; ok is false when the file
// cannot be read.
func (x *fileIndex) refresh(src source) (changed, ok bool) {
	f, err := os.Open(src.path)
	if err != nil {
		return false, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false, false
	}
	if x.info != nil && !x.continuedBy(f, st) {
		*x = fileIndex{resets: x.resets + 1}
		changed = true
	}
	x.info = st
	if _, err := f.Seek(x.end, io.SeekStart); err != nil {
		return changed, true
	}
	rd := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := rd.ReadBytes('\n')
		if err != nil {
			break
		}
		if msg := src.message(line, x.end); msg != nil {
			if at := wire.Val(msg.At, ""); at > x.last {
				x.last = at
				x.strings += int64(len(at))
			}
			x.entries = append(x.entries, entry{at: x.last, uuid: msg.UUID, off: x.end, size: len(line)})
			x.strings += int64(len(msg.UUID))
			changed = true
		}
		x.end += int64(len(line))
		x.sum = crc64.Update(x.sum, crcTable, line)
		if len(line) >= fingerprintBytes {
			x.tail = append(x.tail[:0], line[len(line)-fingerprintBytes:]...)
		} else {
			x.tail = append(x.tail, line...)
			x.tail = x.tail[:copy(x.tail, x.tail[max(0, len(x.tail)-fingerprintBytes):])]
		}
	}
	return changed, true
}

// continuedBy says whether the file now at the path is the one indexed, with at most more
// appended: the same file (device and inode), not shorter than what was read, and with the same
// bytes before end. Those bytes are checked by their last fingerprintBytes, or all of them when
// the file kept its size but not its modification time: it was rewritten at the same size, or a
// write appending to it is halfway (Linux sets the modification time before the size), and only
// the bytes tell which.
func (x *fileIndex) continuedBy(f *os.File, st os.FileInfo) bool {
	if !os.SameFile(x.info, st) || st.Size() < x.end {
		return false
	}
	if st.Size() == x.info.Size() && !st.ModTime().Equal(x.info.ModTime()) {
		h := crc64.New(crcTable)
		n, err := io.Copy(h, io.NewSectionReader(f, 0, x.end))
		return err == nil && n == x.end && h.Sum64() == x.sum
	}
	got := make([]byte, len(x.tail))
	_, err := f.ReadAt(got, x.end-int64(len(got)))
	return err == nil && bytes.Equal(got, x.tail)
}

// ref is one message of a session's history: an entry of one of its sources.
type ref struct{ file, entry int32 }

// sessionIndex is the whole history of a session in order: the files it comes from, the index
// of each, and the messages of all of them sorted. See refresh for the order.
type sessionIndex struct {
	mu      sync.Mutex // one call at a time reads the session's files into the index
	files   map[string]*fileIndex
	sources []source  // the session's own transcript, then its sub-agents' by name
	lists   [][]entry // the entries of each source
	order   []ref

	// Under the cache's lock.
	used  uint64
	bytes int64
}

// refresh brings the index up to the session's files as they are now: its own transcript and its
// sub-agents' (subagentSources, listed on every call: a sub-agent's file is indexed while its
// meta names a parent, under the parent the meta names now). False when the session's own
// transcript cannot be read.
//
// The order is by transcript time across files; within a file it is the file's own order, so a
// message without a time, or with one earlier than a message before it (the CLI writes a queued
// prompt late, with the time it was typed), sorts with the one before it. Ties keep the session's
// own messages first, then the sub-agents' files by name. Lines appended to a file therefore
// never move the messages already in it.
func (s *sessionIndex) refresh(src source) bool {
	listed := []source{src}
	if !src.standaloneAgent {
		listed = append(listed, subagentSources(src.path)...)
	}
	files := make(map[string]*fileIndex, len(listed))
	sources := make([]source, 0, len(listed))
	changed := false
	for i, src := range listed {
		x := s.files[src.path]
		if x == nil {
			x = &fileIndex{}
		}
		fileChanged, ok := x.refresh(src)
		if !ok {
			if i == 0 {
				return false
			}
			continue
		}
		changed = changed || fileChanged
		files[src.path] = x
		sources = append(sources, src)
	}
	same := slices.EqualFunc(sources, s.sources, func(a, b source) bool { return a.path == b.path })
	lists := make([][]entry, len(sources))
	for f, src := range sources {
		lists[f] = files[src.path].entries
	}
	s.files, s.sources, s.lists = files, sources, lists
	if !changed && same {
		return true
	}
	s.order = s.order[:0]
	for f := range lists {
		for e := range lists[f] {
			s.order = append(s.order, ref{int32(f), int32(e)})
		}
	}
	slices.SortStableFunc(s.order, func(a, b ref) int {
		return strings.Compare(lists[a.file][a.entry].at, lists[b.file][b.entry].at)
	})
	return true
}

// line is one message of a page: where to read it and its position in the history.
type line struct {
	src      source
	uuid     string
	off      int64
	size     int
	position int
}

// window is the page asked for, before its lines are read: the last limit messages, or with
// before the limit messages just before the one with that uuid.
func (s *sessionIndex) window(limit int, before string) ([]line, error) {
	end := len(s.order)
	if before != "" {
		if end = slices.IndexFunc(s.order, func(r ref) bool { return s.lists[r.file][r.entry].uuid == before }); end < 0 {
			return nil, ErrNoSuchMessage
		}
	}
	start := max(0, end-limit)
	lines := make([]line, 0, end-start)
	for i := start; i < end; i++ {
		r := s.order[i]
		e := s.lists[r.file][r.entry]
		lines = append(lines, line{src: s.sources[r.file], uuid: e.uuid, off: e.off, size: e.size, position: i})
	}
	return lines, nil
}

// size is what the index takes, by estimate.
func (s *sessionIndex) size() int64 {
	total := int64(cap(s.order)) * 8
	for _, x := range s.files {
		total += int64(cap(x.entries))*entryBytes + x.strings + int64(cap(x.tail))
	}
	return total
}

// historyCache keeps the history index of the sessions last asked for, so a call reads only what
// their transcripts gained since the one before and then the lines of its page. The zero value
// is ready. Indexes are dropped least recently used first once they take more than the budget
// together; the one a call is answering from always stays, so a session whose index alone is
// over the budget is still read once and not on every call.
type historyCache struct {
	mu       sync.Mutex
	sessions map[string]*sessionIndex // by the session's transcript path
	clock    uint64
	bytes    int64
	budget   int64 // HistoryIndexBudget when 0
}

// TranscriptHistory returns a page of a session's history, oldest first, and whether messages
// older than the page's first exist. The history is the session's own messages and its
// sub-agents' (from <session>/subagents/agent-<id>.jsonl, each with the Agent tool_use that
// spawned it as parentToolUseId) in one order, see sessionIndex.refresh; a message's Position is
// its index there, whatever the page. The page is the last limit messages, or with before the
// limit messages just before the one with that uuid (ErrNoSuchMessage when there is none), cut
// from its old end to fit the 1 MiB budget: filled newest first, and never short of its newest
// message. It reads the transcripts whole; a Registry keeps their index between calls.
func TranscriptHistory(path string, limit int, before string) ([]wire.ClaudeHistoryMessage, bool, error) {
	return new(historyCache).page(source{path: path}, limit, before)
}

// page is TranscriptHistory from the cached index, brought up to the files first: the answer is
// the one a cache that never saw the session gives.
func (c *historyCache) page(src source, limit int, before string) ([]wire.ClaudeHistoryMessage, bool, error) {
	path := src.path
	s := c.session(path)
	s.mu.Lock()
	ok := s.refresh(src)
	var lines []line
	var err error
	if ok {
		lines, err = s.window(limit, before)
	}
	size := s.size()
	s.mu.Unlock()
	if !ok {
		c.forget(path, s)
		if before != "" {
			return nil, false, ErrNoSuchMessage
		}
		return []wire.ClaudeHistoryMessage{}, false, nil
	}
	c.settle(path, s, size)
	if err != nil {
		return nil, false, err
	}
	page, truncated := readPage(lines)
	return page, truncated, nil
}

// readPage reads a window's lines back, newest first and one transcript open at a time, until
// the 1 MiB budget is spent; the page always holds its newest message.
func readPage(lines []line) ([]wire.ClaudeHistoryMessage, bool) {
	page := make([]wire.ClaudeHistoryMessage, 0, len(lines))
	if len(lines) == 0 {
		return page, false
	}
	var f *os.File
	open := ""
	defer func() {
		if f != nil {
			f.Close()
		}
	}()
	read := func(l line) *wire.ClaudeHistoryMessage {
		if l.src.path != open {
			if f != nil {
				f.Close()
			}
			var err error
			if f, err = os.Open(l.src.path); err != nil {
				f, open = nil, ""
				return nil
			}
			open = l.src.path
		}
		data := make([]byte, l.size)
		if _, err := f.ReadAt(data, l.off); err != nil {
			return nil
		}
		return l.src.message(data, l.off)
	}
	budget, first := HistoryBudget, lines[len(lines)-1].position+1
	for i := len(lines) - 1; i >= 0; i-- {
		msg := read(lines[i])
		if msg == nil || msg.UUID != lines[i].uuid {
			continue // the file changed under the index
		}
		msg.Position = int64(lines[i].position)
		data, _ := json.Marshal(msg)
		if len(data) > budget && len(page) > 0 {
			break
		}
		budget -= len(data)
		page = append(page, *msg)
		first = lines[i].position
	}
	slices.Reverse(page)
	return page, first > 0
}

// session is the index kept for a transcript path, or a new one.
func (c *historyCache) session(path string) *sessionIndex {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[path]
	if s == nil {
		if c.sessions == nil {
			c.sessions = map[string]*sessionIndex{}
		}
		s = &sessionIndex{}
		c.sessions[path] = s
	}
	c.clock++
	s.used = c.clock
	return s
}

// settle records what a session's index takes now and drops the least recently used others
// while all of them together are over the budget.
func (c *historyCache) settle(path string, s *sessionIndex, size int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sessions[path] != s {
		return // dropped meanwhile: the call answers from an index nobody else holds
	}
	c.bytes += size - s.bytes
	s.bytes = size
	budget := c.budget
	if budget == 0 {
		budget = HistoryIndexBudget
	}
	for c.bytes > budget && len(c.sessions) > 1 {
		oldest := ""
		for p, other := range c.sessions {
			if other != s && (oldest == "" || other.used < c.sessions[oldest].used) {
				oldest = p
			}
		}
		c.bytes -= c.sessions[oldest].bytes
		delete(c.sessions, oldest)
	}
}

// forget drops the index kept for a path: s when it is still the one, any when s is nil.
func (c *historyCache) forget(path string, s *sessionIndex) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if kept := c.sessions[path]; kept != nil && (s == nil || kept == s) {
		c.bytes -= kept.bytes
		delete(c.sessions, path)
	}
}

// forgetSession drops the indexes kept for a session id whose transcript is gone.
func (c *historyCache) forgetSession(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for path, kept := range c.sessions {
		if filepath.Base(path) == id+".jsonl" {
			c.bytes -= kept.bytes
			delete(c.sessions, path)
		}
	}
}

// subagentSources lists the session's sub-agent transcripts: <session>/subagents/agent-<id>.jsonl,
// each beside an agent-<id>.meta.json naming the spawning toolUseId. One without that id cannot
// be placed under its Agent call and is left out.
func subagentSources(path string) []source {
	dir := filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents")
	files, _ := filepath.Glob(filepath.Join(dir, "agent-*.jsonl"))
	var out []source
	for _, file := range files {
		data, err := os.ReadFile(strings.TrimSuffix(file, ".jsonl") + ".meta.json")
		if err != nil {
			continue
		}
		var meta struct {
			ToolUseID string `json:"toolUseId"`
		}
		if json.Unmarshal(data, &meta) != nil || meta.ToolUseID == "" {
			continue
		}
		out = append(out, source{path: file, parent: meta.ToolUseID})
	}
	return out
}
