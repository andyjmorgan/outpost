// Package releasenotes reads the release note every pull request description carries and makes
// a release's notes from them (AGENTS.md "Before you push"). CI refuses a pull request without
// one; the desktop release collects them for its GitHub release and for the update dialog.
package releasenotes

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// MaxLen is the longest note, in characters: it is shown as one line of a dialog.
const MaxLen = 140

// Help says how to write a note. The check prints it under what is wrong.
const Help = `End the pull request description with a release note: what changes for the person
using Outpost, in one line, in their words.

    ## Release note
    Enter in the folder picker's path field opens the typed folder.

Nothing a person would notice (docs, CI, tests, refactors)? Write "none" under the heading.
See AGENTS.md, "Before you push".`

var (
	comment  = regexp.MustCompile(`(?s)<!--.*?-->`)
	heading  = regexp.MustCompile(`^#{1,6}\s`)
	ours     = regexp.MustCompile(`(?i)^#{1,6}\s+release\s+notes?\s*:?\s*#*\s*$`)
	bullet   = regexp.MustCompile(`^[-*+](\s+|$)`)
	trailing = regexp.MustCompile(`\s*\(#\d+\)$`)
)

// Parse returns the release note in a pull request description. none is true when the
// description says there is nothing to tell. HTML comments, as in the template, are not read.
func Parse(body string) (note string, none bool, err error) {
	body = comment.ReplaceAllString(strings.ReplaceAll(body, "\r\n", "\n"), "")
	lines := strings.Split(body, "\n")
	at := -1
	for i, line := range lines {
		if !ours.MatchString(strings.TrimSpace(line)) {
			continue
		}
		if at >= 0 {
			return "", false, errors.New(`the description has more than one "## Release note" section`)
		}
		at = i
	}
	if at < 0 {
		return "", false, errors.New(`the description has no "## Release note" section`)
	}
	// The note is the first paragraph under the heading, so a footer after a blank line is
	// not taken for part of it.
	var para []string
	for _, line := range lines[at+1:] {
		line = strings.TrimSpace(line)
		if heading.MatchString(line) || (line == "" && len(para) > 0) {
			break
		}
		if line != "" {
			para = append(para, line)
		}
	}
	switch {
	case len(para) == 0:
		return "", false, errors.New(`the "## Release note" section is empty`)
	case len(para) > 1:
		return "", false, fmt.Errorf("the release note is %d lines; it must be one", len(para))
	}
	note = strings.TrimSpace(bullet.ReplaceAllString(para[0], ""))
	if strings.EqualFold(strings.TrimRight(strings.Trim(note, "`"), "."), "none") {
		return "", true, nil
	}
	if note == "" {
		return "", false, errors.New(`the "## Release note" section is empty`)
	}
	if n := utf8.RuneCountInString(note); n > MaxLen {
		return "", false, fmt.Errorf("the release note is %d characters; the most is %d", n, MaxLen)
	}
	return note, false, nil
}

// PR is a merged pull request, or a commit pushed without one (Number 0, its subject as Title).
type PR struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
}

// Change is one line of a release's notes.
type Change struct {
	Text   string
	Number int // the pull request, 0 for none
}

// Collect makes a release's changes from its pull requests, in the order given. One that says
// none is left out. One without a usable note, merged before notes were asked for or past the
// check, is told by its title and returned in untold as well, so the release can say so.
func Collect(prs []PR) (changes []Change, untold []PR) {
	seen := map[int]bool{}
	for _, pr := range prs {
		if pr.Number != 0 {
			if seen[pr.Number] {
				continue
			}
			seen[pr.Number] = true
		}
		note, none, err := Parse(pr.Body)
		if none {
			continue
		}
		if err != nil {
			note = strings.TrimSpace(trailing.ReplaceAllString(strings.TrimSpace(pr.Title), ""))
			untold = append(untold, pr)
			if note == "" {
				continue
			}
		}
		changes = append(changes, Change{Text: note, Number: pr.Number})
	}
	return changes, untold
}

// Markdown is the changes as a section of a GitHub release, "" when there are none.
func Markdown(changes []Change) string {
	if len(changes) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## What's new\n\n")
	for _, c := range changes {
		b.WriteString("- " + c.Text)
		if c.Number != 0 {
			fmt.Fprintf(&b, " (#%d)", c.Number)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Lines is the changes as plain text, as the desktop catalog carries them.
func Lines(changes []Change) []string {
	lines := make([]string, 0, len(changes))
	for _, c := range changes {
		lines = append(lines, c.Text)
	}
	return lines
}
