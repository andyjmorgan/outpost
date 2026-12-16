package mcptools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

type HandoffInput struct {
	Machine string `json:"machine" jsonschema:"destination machine ID from machines_list"`
	GitHub  string `json:"github,omitempty" jsonschema:"published GitHub repository as owner/name, instead of folder"`
	Folder  string `json:"folder,omitempty" jsonschema:"absolute path to an existing destination clone containing the commit, instead of github"`
	Branch  string `json:"branch" jsonschema:"current source branch, already pushed for github"`
	Commit  string `json:"commit" jsonschema:"full commit hash at the tip of the source branch"`
	Prompt  string `json:"prompt" jsonschema:"handover for the new session, including user instructions, progress, checks and next steps"`
}

type HandoffResult struct {
	MachineID string `json:"machineId"`
	SessionID string `json:"sessionId"`
	ChatURL   string `json:"chatUrl"`
	Branch    string `json:"branch" jsonschema:"the new branch on the destination"`
	Commit    string `json:"commit"`
	Note      string `json:"note,omitempty"`
}

func (s *Tools) sessionHandoff(ctx context.Context, req *mcp.CallToolRequest, in HandoffInput) (*mcp.CallToolResult, HandoffResult, error) {
	var out HandoffResult
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, out, err
	}
	if s.LocalTarget == nil || s.Handoff == nil {
		return nil, out, errors.New("handoff requires an attributed outpost-local session")
	}
	local, id, ok := s.LocalTarget()
	if !ok || local == "" || id == "" {
		return nil, out, errors.New("cannot identify the calling session")
	}
	in.Commit = strings.ToLower(strings.TrimSpace(in.Commit))
	if _, err := hex.DecodeString(in.Commit); err != nil || (len(in.Commit) != 40 && len(in.Commit) != 64) || strings.TrimSpace(in.Branch) == "" || strings.TrimSpace(in.Prompt) == "" || in.Machine == "" {
		return nil, out, errors.New("pass a destination, source branch, full commit hash and handover prompt")
	}
	if (in.GitHub == "") == (in.Folder == "") || (in.GitHub != "" && !gitops.ValidGitHubRepo(in.GitHub)) || (in.Folder != "" && !fullPath(in.Folder)) {
		return nil, out, errors.New("pass either github as owner/name or the full path of a destination clone")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	access, err := s.Gate(ctx, u, true)
	if err != nil {
		return nil, out, err
	}
	err = s.Handoff(ctx, func(src wire.Session, recheck func() error) error {
		if src.ID != id || src.ActiveTurnID == nil || src.Agent != nil {
			return errors.New("handoff requires the current ordinary session")
		}
		harness := string(src.Harness)
		if err := access.harness(harness); err != nil {
			return err
		}
		from, _, early, err := s.reachGated(ctx, u, local)
		if err != nil {
			return err
		}
		if from == nil {
			return fmt.Errorf("cannot check source: %s %s", early.Access, early.Error)
		}
		defer from.Close()
		checkSource := func() error {
			if err := checkCheckout(ctx, from, src.Cwd, in.Branch, in.Commit); err != nil {
				return fmt.Errorf("source: %w", err)
			}
			return recheck()
		}
		if err := checkSource(); err != nil {
			return err
		}
		c, h, early, err := s.reachGated(ctx, u, in.Machine)
		if err != nil {
			return err
		}
		if c == nil {
			return fmt.Errorf("cannot reach destination: %s %s", early.Access, early.Error)
		}
		defer c.Close()
		if h.ID == local {
			return errors.New("choose a different machine")
		}
		var info wire.HostInfoResult
		if err := c.Call(ctx, wire.MethodHostInfo, nil, &info); err != nil {
			return err
		}
		if !slices.Contains(info.Scopes, "steer") {
			return readOnlyOn(h)
		}
		// The new session keeps the source's permission mode, like for like.
		mode := src.Mode
		if mode == "" {
			mode = wire.SessionModeAsk
		}
		tool := harnessTools(info.Host)[harness]
		if tool == nil || tool.Version == "" || (harness != "codex" && harness != "claude" && len(tool.PermissionModes) == 0) {
			return fmt.Errorf("install %s on %s first", harness, h.Name)
		}
		if harness != "codex" && harness != "claude" && !slices.Contains(tool.PermissionModes, mode) {
			return fmt.Errorf("%s on %s cannot run in %s mode", harness, h.Name, mode)
		}
		if src.Profile != nil && !slices.Contains(hostProfiles(info.Host)[harness], *src.Profile) {
			return fmt.Errorf("missing %s subscription profile %q on %s", harness, *src.Profile, h.Name)
		}
		if in.GitHub != "" && !slices.Contains(info.Host.Capabilities, "session.github") {
			return fmt.Errorf("update Outpost on %s to start from GitHub", h.Name)
		}

		// Stable receipt keys prevent replays of a tool call from delivering a second prompt.
		hash := sha256.Sum256([]byte(strings.Join([]string{local, id, *src.ActiveTurnID, h.ID, in.Commit}, "\x00")))
		key := hex.EncodeToString(hash[:12])
		session := "ses_mcp-" + key
		out = HandoffResult{MachineID: h.ID, SessionID: session, Branch: "handoff-" + key, Commit: in.Commit,
			ChatURL: strings.TrimRight(s.WebURL, "/") + "/machines/" + url.PathEscape(h.ID) + "/sessions/" + url.PathEscape(session)}
		worktree := map[string]any{"branch": out.Branch, "from": in.Commit, "background": true}
		if in.GitHub != "" {
			worktree["github"], worktree["from"] = in.GitHub, in.Branch
		}
		// The draft contains no prompt. Verify the actual checkout even if the remote
		// branch advanced while the destination was fetching it.
		start := command("", "session.start", map[string]any{"sessionId": session, "harness": harness, "cwd": in.Folder,
			"mode": mode, "plan": src.Plan, "title": src.Title, "model": src.Model, "effort": src.Effort, "profile": src.Profile, "worktree": worktree})
		start.ID = "handoff-start-" + key
		if err := c.Call(ctx, wire.MethodCommand, start, nil); err != nil {
			return err
		}
		ready, err := waitHandoff(ctx, c, session, false)
		if err != nil {
			return err
		}
		if ready.Harness != src.Harness || ready.Agent != nil || ready.Mode != mode || ready.OwnedWorktree == nil || ready.OwnedWorktree.Branch != out.Branch {
			return errors.New("the destination session changed during setup")
		}
		if err := checkSource(); err != nil {
			return err
		}
		if err := checkCheckout(ctx, c, ready.Cwd, out.Branch, in.Commit); err != nil {
			return fmt.Errorf("destination: %w", err)
		}
		text := fmt.Sprintf("Continue the Outpost session %q from machine %q. Source branch %q at %s. Your new branch is %q.\n\n%s", id, local, in.Branch, in.Commit, out.Branch, in.Prompt)
		send := command(session, "turn.send", map[string]any{"messageId": "msg-handoff-" + key, "text": text})
		send.ID = "handoff-send-" + key
		if err := c.Call(ctx, wire.MethodCommand, send, nil); err != nil {
			return err
		}
		if _, err := waitHandoff(ctx, c, session, true); err != nil {
			return err
		}
		if group, _ := s.startGroup(ctx, u, ""); group != "" {
			if err := s.b.GroupMember(ctx, u, h.ID, session, group); err != nil {
				out.Note = "The new session could not be added to the source group."
			}
		}
		return nil
	})
	if err != nil && out.SessionID != "" {
		err = fmt.Errorf("%w. Check %s before retrying. The source stays open", err, out.ChatURL)
	}
	return nil, out, err
}

func checkCheckout(ctx context.Context, c Conn, cwd, branch, commit string) error {
	var rev wire.GitRevsResult
	if err := c.Call(ctx, wire.MethodGitRevs, wire.GitRevsParams{Cwd: cwd, AllowOutsideHome: wire.Ptr(true)}, &rev); err != nil {
		return err
	}
	if !rev.IsRepo || wire.Val(rev.Head, "") != commit || wire.Val(rev.Branch, "") != branch {
		return fmt.Errorf("expected branch %q at %s", branch, commit)
	}
	var status wire.GitStatusResult
	if err := c.Call(ctx, wire.MethodGitStatus, wire.GitCwdParams{Cwd: cwd, AllowOutsideHome: wire.Ptr(true)}, &status); err != nil {
		return err
	}
	if !status.IsRepo || !wire.Val(status.Clean, false) {
		return errors.New("the working tree must be clean")
	}
	return nil
}

func waitHandoff(ctx context.Context, c Conn, id string, sent bool) (wire.Session, error) {
	for {
		var recent wire.SessionRecent
		if err := c.Call(ctx, wire.MethodSessionRecent, wire.SessionRecentParams{SessionID: id, Limit: wire.Ptr(int64(1))}, &recent); err != nil {
			return wire.Session{}, err
		}
		sess := recent.Session
		if sess.ID != id || sess.ArchivedAt != nil {
			return sess, errors.New("the destination session is no longer available")
		}
		if p := sess.Preparation; p != nil {
			switch p.Phase {
			case wire.PreparationPhaseCancelled, wire.PreparationPhaseCancelling, wire.PreparationPhaseFailed:
				return sess, errors.New(wire.Val(p.Error, "destination worktree setup stopped"))
			}
		} else if sess.Status == wire.SessionStatusFailed || sess.LastError != nil {
			return sess, errors.New("the destination could not start the session")
		} else if !sent {
			if sess.Status != wire.SessionStatusIdle || len(recent.Entries) > 0 {
				return sess, errors.New("the destination has already received a message")
			}
			return sess, nil
		} else if sess.Status == wire.SessionStatusRunning || sess.Status == wire.SessionStatusWaiting || (sess.Status == wire.SessionStatusIdle && len(recent.Entries) > 0 && recent.Entries[len(recent.Entries)-1].Kind == "assistant") {
			return sess, nil
		}
		select {
		case <-ctx.Done():
			return sess, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}
