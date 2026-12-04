package codex

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

type skill struct {
	Name, Description, ShortDescription, Path string
	Enabled                                   bool
	Interface                                 struct{ ShortDescription string }
}

func (rt *runtime) workspaceSkills() ([]skill, error) {
	rt.skillsMu.Lock()
	defer rt.skillsMu.Unlock()
	rt.mu.Lock()
	revision, cwd := rt.tr.skillRevision, rt.conf.Cwd
	rt.mu.Unlock()
	if rt.skills != nil && rt.skillsRevision == revision {
		return rt.skills, nil
	}
	res, err := rt.call("skills/list", map[string]any{"cwds": []string{cwd}}, 15*time.Second)
	if err != nil {
		if res != nil && res.ErrorCode == -32601 {
			// Older app-servers may have slash operations before they support skills/list.
			rt.skillsRevision, rt.skills = revision, []skill{}
			return rt.skills, nil
		}
		return nil, err
	}
	var list struct {
		Data []struct {
			Cwd    string
			Skills []skill
		}
	}
	if err := json.Unmarshal(res.Result, &list); err != nil {
		return nil, err
	}
	skills := []skill{}
	for _, entry := range list.Data {
		if entry.Cwd != cwd {
			// A workspace opened through a symlink can be returned under its real path.
			requested, err1 := os.Stat(cwd)
			returned, err2 := os.Stat(entry.Cwd)
			if err1 != nil || err2 != nil || !os.SameFile(requested, returned) {
				continue
			}
		}
		for _, s := range entry.Skills {
			if s.Enabled && s.Name != "" && s.Path != "" {
				skills = append(skills, s)
			}
		}
	}
	rt.skillsRevision, rt.skills = revision, skills
	return skills, nil
}

var codexCommands = []session.ComposerCommand{
	{Token: "/compact", Description: "Summarize this conversation to free up context"},
	{Token: "/goal", Description: "Set or inspect this thread’s goal", ArgumentHint: "[objective | pause | resume | clear]"},
	{Token: "/review", Description: "Review uncommitted changes or give review instructions", ArgumentHint: "[instructions]"},
}

func (rt *runtime) HasSlashCommand(token string) bool {
	return session.HasCommand(codexCommands, token)
}

func (rt *runtime) ComposerCommands() ([]session.ComposerCommand, error) {
	list := slices.Clone(codexCommands)
	skills, err := rt.workspaceSkills()
	if err != nil {
		if rt.a.Logf != nil {
			rt.a.Logf("codex: skills/list: %v", err)
		}
		return list, nil
	}
	for _, s := range skills {
		list = append(list, session.ComposerCommand{Token: "$" + s.Name, Description: cmp.Or(s.Interface.ShortDescription, s.ShortDescription, s.Description)})
	}
	return list, nil
}

// Keep the readable $name in history. Attach the exact skill discovered by this process
// so a queued or resumed turn resolves against its own workspace and profile.
func (rt *runtime) skillInput(in session.TurnInput) []map[string]any {
	items := input(in)
	var mentions map[string]bool
	for _, word := range strings.Fields(in.Text) {
		if len(word) > 1 && word[0] == '$' {
			if mentions == nil {
				mentions = make(map[string]bool)
			}
			mentions[word[1:]] = true
		}
	}
	if len(mentions) == 0 {
		return items
	}
	skills, err := rt.workspaceSkills()
	if err != nil {
		return items
	} // Codex can resolve the native mention from text itself.
	for _, s := range skills {
		if mentions[s.Name] {
			items = append(items, map[string]any{"type": "skill", "name": s.Name, "path": s.Path})
			delete(mentions, s.Name)
		}
	}
	return items
}

// Slash operations inherit the thread's current settings; normal turns take the same settings inline.
func (rt *runtime) startInput(thread string, conf session.Session, in session.TurnInput) (string, error) {
	policy := PolicyFor(conf.Mode)
	params := map[string]any{"threadId": thread, "approvalPolicy": policy.Approval,
		"approvalsReviewer": cmp.Or(policy.Reviewer, "user"), "sandboxPolicy": policy.sandboxPolicy(conf.Cwd)}
	if conf.Model != nil && *conf.Model != "" {
		params["model"] = *conf.Model
	}
	if conf.Effort != nil && *conf.Effort != "" {
		params["effort"] = *conf.Effort
	}

	rt.mu.Lock()
	ended := rt.tr.LastEnded()
	rt.mu.Unlock()
	method := "turn/start"
	command := ""
	args := ""
	if len(in.Images) == 0 {
		command = strings.TrimSpace(in.Text)
		if i := strings.IndexFunc(command, unicode.IsSpace); i >= 0 {
			args, command = strings.TrimSpace(command[i:]), command[:i]
		}
	}
	switch {
	case command == "/compact" && args == "":
		method, params = "thread/compact/start", map[string]any{"threadId": thread}
	case command == "/goal" || command == "/review":
		if _, err := rt.call("thread/settings/update", params, 30*time.Second); err != nil {
			return "", err
		}
		if command == "/goal" {
			work, err := rt.goal(thread, args, in.MessageID)
			if err != nil || !work {
				return "", err
			}
			return rt.waitForCommandTurn(ended, command)
		}
		target := map[string]any{"type": "uncommittedChanges"}
		if args != "" {
			target = map[string]any{"type": "custom", "instructions": args}
		}
		method, params = "review/start", map[string]any{"threadId": thread, "delivery": "inline", "target": target}
	default:
		params["input"] = rt.skillInput(in)
		if in.MessageID != "" {
			params["clientUserMessageId"] = in.MessageID
		}
	}
	res, err := rt.call(method, params, 60*time.Second)
	if err != nil {
		return "", err
	}
	if method == "thread/compact/start" || method == "review/start" {
		// Interrupt takes the worker ID from turn/started. A review/start response can
		// name a different (enclosing) turn. Hold an early interrupt until the worker starts.
		id, err := rt.waitForCommandTurn(ended, command)
		if err != nil || method == "thread/compact/start" {
			return id, err
		}
	}
	var reply struct{ Turn struct{ ID string } }
	if err := json.Unmarshal(res.Result, &reply); err != nil {
		return "", err
	}
	return reply.Turn.ID, nil
}

func (rt *runtime) waitForCommandTurn(ended, command string) (string, error) {
	if id := rt.awaitTurn(ended, 30*time.Second); id != "" {
		return id, nil
	}
	return "", fmt.Errorf("Codex did not start a turn for %s", command)
}

// Activating a goal starts a native turn. Reading, clearing, or pausing one only returns
// data, so complete those Outpost turns locally without sending a prompt to the model.
func (rt *runtime) goal(thread, args, messageID string) (bool, error) {
	params := map[string]any{"threadId": thread}
	method := "thread/goal/set"
	activate := false
	switch args {
	case "":
		method = "thread/goal/get"
	case "clear":
		method = "thread/goal/clear"
	case "pause":
		params["status"] = "paused"
	case "resume":
		params["status"], activate = "active", true
	default:
		params["objective"], params["status"], activate = args, "active", true
	}
	if method != "thread/goal/get" {
		params["origin"] = "user"
	}
	res, err := rt.call(method, params, 30*time.Second)
	if err != nil {
		return false, err
	}
	var result struct {
		Goal    *struct{ Objective, Status string }
		Cleared bool
	}
	if err := json.Unmarshal(res.Result, &result); err != nil {
		return false, err
	}
	if activate {
		if result.Goal == nil || result.Goal.Status != "active" {
			return false, errors.New("Codex did not activate the goal")
		}
		return true, nil
	}
	text := "No goal is set."
	if result.Goal != nil {
		text = fmt.Sprintf("Goal (%s): %s", result.Goal.Status, result.Goal.Objective)
	}
	if result.Cleared {
		text = "Goal cleared."
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	rt.out.Send(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "goal:" + messageID, Type: "assistant_message", Status: session.ItemCompleted, Body: body}})
	rt.out.Send(session.AdapterEvent{Kind: session.EventTurnEnded, Status: session.TurnCompleted})
	return false, nil
}
