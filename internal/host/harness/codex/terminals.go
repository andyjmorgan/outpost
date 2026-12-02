package codex

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// A command yielding its terminal to the agent is not the same as finishing it.
// The app-server owns this list, including terminals left running after their turn.
func (rt *runtime) watchTerminals(thread string) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-rt.done:
			return
		case <-tick.C:
		}
		select {
		case <-rt.checkTerminals:
			// A command or turn ended since the last poll.
		default:
			rt.mu.Lock()
			check := len(rt.terminals) > 0 || rt.tr.InTurn()
			rt.mu.Unlock()
			if !check {
				continue
			}
		}
		tasks, err := rt.listTerminals(thread)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "method not found") || strings.Contains(err.Error(), "unknown variant") {
				return
			}
			continue
		}
		rt.mu.Lock()
		changed := !slices.Equal(tasks, rt.terminals)
		rt.terminals = tasks
		rt.mu.Unlock()
		if changed {
			rt.out.Send(session.AdapterEvent{Kind: session.EventTasks, Tasks: slices.Clone(tasks)})
		}
	}
}

func (rt *runtime) listTerminals(thread string) ([]session.BackgroundTask, error) {
	var tasks []session.BackgroundTask
	cursor := ""
	for {
		params := map[string]any{"threadId": thread}
		if cursor != "" {
			params["cursor"] = cursor
		}
		res, err := rt.call("thread/backgroundTerminals/list", params, 5*time.Second)
		if err != nil {
			return nil, err
		}
		var page struct {
			Data       []struct{ Command, ItemID, ProcessID string }
			NextCursor string
		}
		if err := json.Unmarshal(res.Result, &page); err != nil {
			return nil, err
		}
		rt.mu.Lock()
		for _, t := range page.Data {
			if t.ProcessID == "" {
				continue
			}
			now := time.Now().UTC()
			task := session.BackgroundTask{ID: t.ProcessID, Key: t.ItemID, Title: t.Command, Kind: "command", StartedAt: &now}
			for _, prev := range rt.terminals {
				if prev.ID == task.ID {
					task.StartedAt = prev.StartedAt
					break
				}
			}
			if b := rt.tr.text[t.ItemID]; b != nil {
				line := strings.TrimSpace(b.String())
				if i := strings.LastIndexByte(line, '\n'); i >= 0 {
					line = line[i+1:]
				}
				if len(line) > 512 {
					line = line[:512]
				}
				task.Output = line
			}
			tasks = append(tasks, task)
		}
		rt.mu.Unlock()
		if page.NextCursor == "" {
			return tasks, nil
		}
		if cursor == page.NextCursor {
			return nil, errors.New("Codex repeated its terminal list cursor")
		}
		cursor = page.NextCursor
	}
}

func (rt *runtime) StopTask(id string) error {
	rt.mu.Lock()
	thread := rt.tr.ThreadID()
	found := slices.ContainsFunc(rt.terminals, func(task session.BackgroundTask) bool { return task.ID == id })
	rt.mu.Unlock()
	if !found {
		return errors.New("this background terminal is no longer running")
	}
	_, err := rt.call("thread/backgroundTerminals/terminate", map[string]string{"threadId": thread, "processId": id}, 30*time.Second)
	if err == nil {
		rt.refreshTerminals()
	}
	return err
}

func (rt *runtime) refreshTerminals() {
	select {
	case rt.checkTerminals <- struct{}{}:
	default:
	}
}
