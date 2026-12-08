// Package antigravity drives Google's personal coding agent over ACP on stdio.
package antigravity

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"golang.org/x/mod/semver"
)

type Adapter struct {
	OnWire func(sessionID, direction string, line []byte)
	// OnUnknown is told about a message from the CLI that has no mapping (the shape flywheel).
	OnUnknown func(where string, raw json.RawMessage)
	Env       func() []string
	Spawn     func(sessionID string) (env []string, started func(int), done func())
}

// SupportsACP reports whether this CLI version supports third-party personal ACP clients.
func SupportsACP(version string) bool {
	return semver.IsValid("v"+version) && semver.Compare("v"+version, "v1.5.1") >= 0
}

// SupportsAuto reports whether this CLI version supports ACP Auto mode.
func SupportsAuto(version string) bool {
	return semver.IsValid("v"+version) && semver.Compare("v"+version, "v1.5.4") >= 0
}

func (*Adapter) Harness() string { return session.HarnessAntigravity }
func (*Adapter) Capabilities() session.Capabilities {
	return session.Capabilities{Steer: true, Fork: session.ForkLatest, FullAccessAtStart: true}
}
func (a *Adapter) command(ctx context.Context, args ...string) (*exec.Cmd, error) {
	env := os.Environ()
	if a.Env != nil {
		env = a.Env()
	}
	// On Windows, nothing named without a path is looked for in the session's folder first.
	env = hostenv.Harness(env)
	path := hostenv.LookPath(env, "agy")
	if path == "" {
		return nil, errors.New("Antigravity CLI (agy) is not installed on this machine")
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = env
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

// The CLI emits one tab-separated ID and label per model/effort pair. Fold only
// when both the ID suffix and the display label identify the same effort.
func (a *Adapter) Models(ctx context.Context) ([]catalog.Model, error) {
	cmd, err := a.command(ctx, "models")
	if err != nil {
		return nil, err
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("reading Antigravity models: %w", err)
	}
	var models []catalog.Model
	positions := map[string]int{}
	s := bufio.NewScanner(strings.NewReader(string(out)))
	for s.Scan() {
		id, label, ok := strings.Cut(strings.TrimSpace(s.Text()), "\t")
		if !ok || id == "" || label == "" {
			continue
		}
		effort := ""
		for _, e := range []string{"low", "medium", "high", "xhigh", "max", "minimal"} {
			suffix := " (" + e + ")"
			if strings.HasSuffix(id, "-"+e) && strings.HasSuffix(strings.ToLower(label), suffix) {
				id = strings.TrimSuffix(id, "-"+e)
				label = label[:len(label)-len(suffix)]
				effort = e
				break
			}
		}
		pos, exists := positions[id]
		if !exists {
			pos = len(models)
			positions[id] = pos
			models = append(models, catalog.Model{ID: id, Label: label})
		}
		if effort != "" {
			models[pos].Efforts = append(models[pos].Efforts, effort)
		}
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, errors.New("Antigravity returned no model catalog")
	}
	return models, nil
}
func (a *Adapter) Usage(ctx context.Context) (catalog.Usage, error) {
	cmd, err := a.command(ctx, "usage", "--json")
	if err != nil {
		return catalog.Usage{}, err
	}
	raw, err := cmd.Output()
	if err != nil {
		return catalog.Usage{}, fmt.Errorf("reading Antigravity usage: %w", err)
	}
	return usage(raw)
}
func usage(raw []byte) (catalog.Usage, error) {
	var v struct {
		Status  string
		Command struct {
			Data struct {
				Groups []struct {
					Name    string
					Buckets []struct {
						ID, Name, Window string
						Remaining        *float64 `json:"remaining_fraction"`
						Reset            string   `json:"reset_time"`
					}
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return catalog.Usage{}, err
	}
	var out catalog.Usage
	if v.Status != "SUCCESS" {
		return out, errors.New("Antigravity could not read this subscription's limits")
	}
	for _, g := range v.Command.Data.Groups {
		for _, b := range g.Buckets {
			if b.ID == "" || b.Remaining == nil {
				continue
			}
			l := catalog.Limit{ID: b.ID, Label: b.Name, Group: g.Name, UsedPercent: math.Round((1-max(0, min(1, *b.Remaining)))*10000) / 100}
			switch b.Window {
			case "weekly":
				l.Label = "Weekly"
				l.WindowSeconds = 7 * 24 * 3600
			case "5h":
				l.Label = "Five hours"
				l.WindowSeconds = 5 * 3600
			}
			if t, err := time.Parse(time.RFC3339, b.Reset); err == nil && t.Unix() > 0 {
				l.ResetsAt = t.UTC().Format(time.RFC3339)
			}
			out.Limits = append(out.Limits, l)
		}
	}
	if len(out.Limits) == 0 {
		return out, errors.New("Antigravity returned no measured quota windows")
	}
	return out, nil
}
