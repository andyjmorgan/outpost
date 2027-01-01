// Command releasenotes checks the release note of a pull request and collects the notes of a
// release (AGENTS.md "Before you push"). CI runs it; it is not shipped.
//
//	releasenotes check < description.md
//	releasenotes collect -prs prs.ndjson -markdown whatsnew.md -changes changes.json
//
// check reads a pull request description and fails, saying what to write, unless it carries a
// release note. collect reads the release's pull requests, one JSON object
// {"number", "title", "body"} after another as gh api --jq prints them, and writes the
// "What's new" section of the GitHub release and the lines the desktop catalog carries.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/andyjmorgan/outpost/internal/releasenotes"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: releasenotes check | collect -prs FILE -markdown FILE -changes FILE")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "check":
		err = check(os.Stdin, os.Stdout)
	case "collect":
		fs := flag.NewFlagSet("collect", flag.ExitOnError)
		prs := fs.String("prs", "", "the release's pull requests, JSON objects one after another")
		markdown := fs.String("markdown", "", "where to write the GitHub release's section")
		changes := fs.String("changes", "", "where to write the catalog's lines, a JSON array")
		fs.Parse(os.Args[2:])
		err = collect(*prs, *markdown, *changes, os.Stdout)
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "releasenotes:", err)
		os.Exit(1)
	}
}

func check(in io.Reader, out io.Writer) error {
	body, err := io.ReadAll(io.LimitReader(in, 1<<20))
	if err != nil {
		return err
	}
	note, none, err := releasenotes.Parse(string(body))
	if err != nil {
		return fmt.Errorf("%w.\n\n%s", err, releasenotes.Help)
	}
	if none {
		fmt.Fprintln(out, "release note: none")
	} else {
		fmt.Fprintln(out, "release note:", note)
	}
	return nil
}

func collect(prsPath, markdownPath, changesPath string, out io.Writer) error {
	if prsPath == "" || markdownPath == "" || changesPath == "" {
		return fmt.Errorf("-prs, -markdown and -changes are required")
	}
	f, err := os.Open(prsPath)
	if err != nil {
		return err
	}
	defer f.Close()
	var prs []releasenotes.PR
	for dec := json.NewDecoder(f); ; {
		var pr releasenotes.PR
		if err := dec.Decode(&pr); err == io.EOF {
			break
		} else if err != nil {
			return fmt.Errorf("%s: %w", prsPath, err)
		}
		prs = append(prs, pr)
	}
	changes, untold := releasenotes.Collect(prs)
	for _, pr := range untold {
		fmt.Fprintf(out, "no release note, told by its title: #%d %s\n", pr.Number, pr.Title)
	}
	if err := os.WriteFile(markdownPath, []byte(releasenotes.Markdown(changes)), 0o644); err != nil {
		return err
	}
	lines, err := json.Marshal(releasenotes.Lines(changes))
	if err != nil {
		return err
	}
	if err := os.WriteFile(changesPath, append(lines, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "%d changes from %d pull requests and commits\n", len(changes), len(prs))
	return nil
}
