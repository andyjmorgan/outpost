package install

import (
	"encoding/binary"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/andyjmorgan/outpost/internal/host/update"
)

// BinaryPaths are the agent binaries uninstall deletes: the one the service runs, the copy in
// the standard install directory, and extra (the command being run). A unit that runs some
// other program is not included. RemoveBinaries ignores a path whose file name is not the agent.
func BinaryPaths(home string, extra []string) []string {
	var out []string
	if bin, ok := serviceBinary(home); ok {
		out = append(out, bin)
	}
	if dir, ok := agentDir(home); ok {
		out = append(out, filepath.Join(dir, agentFileName()))
	}
	return append(out, extra...)
}

// RemoveBinaries deletes each agent binary, the previous one an update kept beside it, and a
// half-written update in the same directory. A missing file is not an error. On Windows the
// running program cannot be deleted, so it is renamed aside and removed once it has exited.
func RemoveBinaries(paths []string) ([]string, error) {
	seenPath := map[string]bool{}
	seenDir := map[string]bool{}
	var dirs []string
	var notes []string
	var first error
	for _, path := range paths {
		path = filepath.Clean(path)
		if path == "." || !agentName(path) || seenPath[path] {
			continue
		}
		seenPath[path] = true
		note, err := removeOne(path)
		notes, first = appendNote(notes, first, note, err)
		prev := update.PrevPath(path)
		if !seenPath[prev] {
			seenPath[prev] = true
			note, err = removeOne(prev)
			notes, first = appendNote(notes, first, note, err)
		}
		dir := filepath.Dir(path)
		if seenDir[dir] {
			continue
		}
		seenDir[dir] = true
		dirs = append(dirs, dir)
		left, err := removeLeftovers(dir)
		notes = append(notes, left...)
		if err != nil && first == nil {
			first = err
		}
	}
	for _, dir := range dirs {
		note, err := removeEmptyInstallDir(dir)
		notes, first = appendNote(notes, first, note, err)
	}
	return notes, first
}

func appendNote(notes []string, first error, note string, err error) ([]string, error) {
	if err != nil {
		if first == nil {
			first = err
		}
		return notes, first
	}
	if note != "" {
		notes = append(notes, note)
	}
	return notes, first
}

func removeOne(path string) (string, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("removing %s: %w", path, err)
	}
	if fi.IsDir() {
		return "", nil
	}
	if err := removeFile(path); err != nil {
		return "", fmt.Errorf("removing %s: %w", path, err)
	}
	return "removed " + path, nil
}

// leftoverPatterns are names an install or an update leaves beside the agent and never keeps:
// the installer's download, and an update's temporary new, previous and old files.
var leftoverPatterns = []string{
	".outpost-host.new",
	".outpost-host.new.exe",
	".outpost-host.new-*",
	".outpost-host.prev-*",
	".outpost-host.old-*",
}

func removeLeftovers(dir string) ([]string, error) {
	var matches []string
	seen := map[string]bool{}
	for _, pattern := range leftoverPatterns {
		found, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			return nil, err
		}
		for _, path := range found {
			if seen[path] {
				continue
			}
			seen[path] = true
			matches = append(matches, path)
		}
	}
	sort.Strings(matches)
	var notes []string
	var first error
	for _, path := range matches {
		note, err := removeOne(path)
		notes, first = appendNote(notes, first, note, err)
	}
	return notes, first
}

// removeEmptyInstallDir removes the Windows programs directory once the agent is gone. The
// Unix install directory is ~/.local/bin, which holds other programs, so it stays.
func removeEmptyInstallDir(dir string) (string, error) {
	if runtime.GOOS != "windows" ||
		!strings.EqualFold(filepath.Base(dir), "outpost-host") ||
		!strings.EqualFold(filepath.Base(filepath.Dir(dir)), "Programs") {
		return "", nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		return "", nil
	}
	if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("removing %s: %w", dir, err)
	}
	return "removed " + dir, nil
}

func agentName(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	return base == "outpost-host" || base == "outpost-host.exe"
}

func agentFileName() string {
	if runtime.GOOS == "windows" {
		return "outpost-host.exe"
	}
	return "outpost-host"
}

// agentDir is where the install scripts put the agent: ~/.local/bin, or
// %LOCALAPPDATA%\Programs\outpost-host on Windows.
func agentDir(home string) (string, bool) {
	if runtime.GOOS == "windows" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			if home == "" {
				return "", false
			}
			base = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(base, "Programs", "outpost-host"), true
	}
	if home == "" {
		return "", false
	}
	return filepath.Join(home, ".local", "bin"), true
}

// serviceBinary reads the agent binary the installed unit runs.
func serviceBinary(home string) (string, bool) {
	unit, _, err := Paths(home)
	if err != nil {
		return "", false
	}
	data, err := os.ReadFile(unit)
	if err != nil {
		return "", false
	}
	bin, ok := parseServiceBinary(runtime.GOOS, fileText(data))
	if !ok || !agentName(bin) {
		return "", false
	}
	return bin, true
}

func parseServiceBinary(goos, text string) (string, bool) {
	switch goos {
	case "linux":
		return systemdBinary(text)
	case "darwin":
		return launchdBinary(text)
	case "windows":
		return taskBinary(text)
	default:
		return "", false
	}
}

func systemdBinary(text string) (string, bool) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		rest, ok := strings.CutPrefix(line, "ExecStart=")
		if !ok {
			continue
		}
		return unquoteSystemd(rest)
	}
	return "", false
}

// unquoteSystemd reads one word as systemdQuote wrote it, or a bare word.
func unquoteSystemd(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	if s[0] != '"' {
		word, _, _ := strings.Cut(s, " ")
		return word, word != ""
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			}
		case '"':
			return b.String(), true
		case '%':
			if i+1 < len(s) && s[i+1] == '%' {
				i++
			}
			b.WriteByte('%')
		default:
			b.WriteByte(s[i])
		}
	}
	return "", false
}

func launchdBinary(text string) (string, bool) {
	const key = "<key>ProgramArguments</key>"
	i := strings.Index(text, key)
	if i < 0 {
		return "", false
	}
	rest := text[i+len(key):]
	const open, closeTag = "<string>", "</string>"
	a := strings.Index(rest, open)
	b := strings.Index(rest, closeTag)
	if a < 0 || b < a {
		return "", false
	}
	return html.UnescapeString(rest[a+len(open) : b]), true
}

func taskBinary(text string) (string, bool) {
	const open, closeTag = "<Arguments>", "</Arguments>"
	i := strings.Index(text, open)
	if i < 0 {
		return "", false
	}
	rest := text[i+len(open):]
	j := strings.Index(rest, closeTag)
	if j < 0 {
		return "", false
	}
	fields := splitCommandLine(html.UnescapeString(rest[:j]))
	if len(fields) < 2 || fields[0] != "--headless" {
		return "", false
	}
	return fields[1], true
}

// splitCommandLine splits a Windows command line the way CommandLineToArgvW does.
func splitCommandLine(s string) []string {
	var args []string
	var b strings.Builder
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		b.Reset()
		inQuote := false
		for i < len(s) {
			if s[i] == '\\' {
				n := 0
				for i < len(s) && s[i] == '\\' {
					n++
					i++
				}
				if i < len(s) && s[i] == '"' {
					b.WriteString(strings.Repeat(`\`, n/2))
					if n%2 == 1 {
						b.WriteByte('"')
						i++
					}
					continue
				}
				b.WriteString(strings.Repeat(`\`, n))
				continue
			}
			if s[i] == '"' {
				inQuote = !inQuote
				i++
				continue
			}
			if !inQuote && (s[i] == ' ' || s[i] == '\t') {
				break
			}
			b.WriteByte(s[i])
			i++
		}
		args = append(args, b.String())
	}
	return args
}

// fileText is a unit file's text. A Windows task is UTF-16 with a byte order mark; the others
// are the bytes as written.
func fileText(data []byte) string {
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0xfe {
		units := make([]uint16, 0, (len(data)-2)/2)
		for i := 2; i+1 < len(data); i += 2 {
			units = append(units, binary.LittleEndian.Uint16(data[i:]))
		}
		return string(utf16.Decode(units))
	}
	return string(data)
}
