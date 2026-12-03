package session

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"mvdan.cc/sh/v3/syntax"
)

func publicationState(action string) wire.PullRequestState {
	switch action {
	case "merged":
		return wire.PullRequestStateMerged
	case "closed":
		return wire.PullRequestStateClosed
	case "draft":
		return wire.PullRequestStateDraft
	case "ready", "reopened":
		return wire.PullRequestStateOpen
	default:
		// In particular, "created" does not distinguish an open PR from a draft.
		return wire.PullRequestStateUnknown
	}
}

func (s *Session) pullIndex(pr wire.SessionPullRequest) int {
	return slices.IndexFunc(s.PullRequests, func(p wire.SessionPullRequest) bool {
		return strings.EqualFold(p.Repo, pr.Repo) && p.Number == pr.Number
	})
}

// notePullRequest keeps attachment order stable. A less informative observation can
// follow a richer one, e.g. Claude's "created" after gh reported a draft.
func (s *Session) notePullRequest(pr wire.SessionPullRequest) bool {
	index := s.pullIndex(pr)
	if index < 0 {
		s.PullRequests = append(s.PullRequests, pr)
		s.addRepository(&wire.SessionRepository{Github: ptr(pr.Repo)})
		return true
	}
	old := s.PullRequests[index]
	pr.Repo = old.Repo
	if pr.Title == "" {
		pr.Title = old.Title
	}
	if pr.State == wire.PullRequestStateUnknown || old.State == wire.PullRequestStateMerged {
		pr.State = old.State
	}
	if pr == old {
		return false
	}
	s.PullRequests[index] = pr
	return true
}

var pullURL = regexp.MustCompile(`^https://github\.com/([^/]+/[^/]+)/pull/([1-9][0-9]*)/?$`)

func referenceFromURL(raw string) (wire.SessionPullRequest, bool) {
	match := pullURL.FindStringSubmatch(raw)
	if match == nil || !gitops.ValidGitHubRepo(match[1]) {
		return wire.SessionPullRequest{}, false
	}
	n, err := strconv.ParseInt(match[2], 10, 64)
	return wire.SessionPullRequest{Repo: match[1], Number: n, State: wire.PullRequestStateUnknown}, err == nil
}

// A single literal argument, optionally quoted. Expansions return the empty string.
func shellLiteral(word *syntax.Word) string {
	if len(word.Parts) == 1 {
		switch part := word.Parts[0].(type) {
		case *syntax.SglQuoted:
			return part.Value
		case *syntax.DblQuoted:
			if len(part.Parts) == 1 {
				if lit, ok := part.Parts[0].(*syntax.Lit); ok {
					return lit.Value
				}
			}
		}
	}
	return word.Lit()
}

// ghPullCall recognises a single gh command or "cd folder && gh ...". The parser
// only reads shell syntax. A quoted example, an echo, a pipeline or a later command's
// output cannot stand in for the result of a GitHub operation.
func ghPullCall(command string, unwrap bool) (string, []*syntax.Word) {
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil || len(file.Stmts) != 1 {
		return "", nil
	}
	stmt := file.Stmts[0]
	if pair, ok := stmt.Cmd.(*syntax.BinaryCmd); ok && pair.Op == syntax.AndStmt {
		cd, ok := pair.X.Cmd.(*syntax.CallExpr)
		if !ok || len(cd.Args) < 2 || cd.Args[0].Lit() != "cd" || pair.X.Negated {
			return "", nil
		}
		stmt = pair.Y
	}
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || stmt.Negated || stmt.Background || len(stmt.Redirs) > 0 || len(call.Args) < 3 {
		return "", nil
	}
	args := call.Args
	name := filepath.Base(args[0].Lit())
	if unwrap && (name == "bash" || name == "sh" || name == "zsh") && len(args) == 3 && (args[1].Lit() == "-lc" || args[1].Lit() == "-c") {
		return ghPullCall(shellLiteral(args[2]), false)
	}
	if name != "gh" {
		return "", nil
	}
	args = args[1:]
	if len(args) >= 2 && (args[0].Lit() == "-R" || args[0].Lit() == "--repo") {
		args = args[2:]
	}
	if len(args) < 2 || args[0].Lit() != "pr" {
		return "", nil
	}
	return args[1].Lit(), args[2:]
}

func (s *Session) recordPullCommand(item *Item) bool {
	if item.Type != "command" || item.Status != ItemCompleted {
		return false
	}
	var result struct {
		Command   string `json:"command"`
		Output    string `json:"output"`
		Truncated bool   `json:"outputTruncated"`
		ExitCode  *int   `json:"exitCode"`
	}
	if json.Unmarshal(item.Body, &result) != nil || result.Truncated || (result.ExitCode != nil && *result.ExitCode != 0) || !strings.Contains(result.Output, "https://github.com/") {
		return false
	}
	op, args := ghPullCall(result.Command, true)
	switch op {
	case "create":
		pr, ok := referenceFromURL(strings.TrimSpace(result.Output))
		if !ok {
			return false
		}
		pr.State = wire.PullRequestStateOpen
		for i := 0; i < len(args); i++ {
			switch shellLiteral(args[i]) {
			case "--dry-run":
				return false
			case "--draft", "-d":
				pr.State = wire.PullRequestStateDraft
			case "--title", "-t", "--body", "-b", "--body-file", "-F", "--base", "-B", "--head", "-H", "--repo", "-R", "--assignee", "-a", "--label", "-l", "--project", "-p", "--reviewer", "-r", "--milestone", "-m", "--template":
				i++
			}
		}
		return s.notePullRequest(pr)
	case "view":
		// Accept gh's structured fields, never a URL mentioned in a title or PR body.
		hasJSON := false
		for _, arg := range args {
			flag := shellLiteral(arg)
			switch {
			case flag == "--json", strings.HasPrefix(flag, "--json="):
				hasJSON = true
			case flag == "", strings.HasPrefix(flag, "-q"), strings.HasPrefix(flag, "-t"), strings.HasPrefix(flag, "--jq"), strings.HasPrefix(flag, "--template"):
				return false
			}
		}
		if !hasJSON {
			return false
		}
		var view struct {
			URL      string  `json:"url"`
			Number   int64   `json:"number"`
			Title    string  `json:"title"`
			State    string  `json:"state"`
			Draft    *bool   `json:"isDraft"`
			MergedAt *string `json:"mergedAt"`
		}
		if json.Unmarshal([]byte(result.Output), &view) != nil {
			return false
		}
		pr, ok := referenceFromURL(view.URL)
		if !ok || (view.Number != 0 && view.Number != pr.Number) {
			return false
		}
		pr.Title = view.Title
		switch {
		case view.State == "MERGED" || (view.MergedAt != nil && *view.MergedAt != ""):
			pr.State = wire.PullRequestStateMerged
		case view.State == "CLOSED":
			pr.State = wire.PullRequestStateClosed
		case view.Draft != nil && *view.Draft:
			pr.State = wire.PullRequestStateDraft
		case view.State == "OPEN" && view.Draft != nil:
			pr.State = wire.PullRequestStateOpen
		}
		return s.notePullRequest(pr)
	}
	return false
}
