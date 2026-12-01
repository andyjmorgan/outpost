package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Catalog answers which models Codex offers and what the signed-in account has used. It starts
// an app-server, asks (`model/list`, `account/rateLimits/read`, `account/read`) and ends it. No
// thread is started, so nothing is spent.
type Catalog struct {
	// Adapter supplies the binary and the environment, so the probe signs in as sessions do.
	Adapter *Adapter
	// Dir is where the probe runs (default: a fixed empty directory under the temp directory).
	Dir string
}

func (c *Catalog) Harness() string { return session.HarnessCodex }

// open starts an app-server that has been initialised and nothing more.
func (c *Catalog) open() (*runtime, error) {
	dir := c.Dir
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "outpost-codex-catalog")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	rt, err := c.Adapter.start(dir, session.Session{Cwd: dir})
	if err == nil {
		rt.out.Stop() // a probe's events have no reader; they must not queue up waiting for one
	}
	return rt, err
}

func (c *Catalog) Models(ctx context.Context) ([]catalog.Model, error) {
	rt, err := c.open()
	if err != nil {
		return nil, err
	}
	defer rt.Close()
	var out []catalog.Model
	cursor := any(nil)
	for page := 0; page < 10; page++ {
		res, err := rt.call("model/list", map[string]any{"cursor": cursor, "includeHidden": false}, 30*time.Second)
		if err != nil {
			return nil, err
		}
		var body struct {
			Data []struct {
				ID          string `json:"id"`
				Model       string `json:"model"`
				DisplayName string `json:"displayName"`
				Description string `json:"description"`
				Hidden      bool   `json:"hidden"`
				IsDefault   bool   `json:"isDefault"`
				Efforts     []struct {
					Effort string `json:"reasoningEffort"`
				} `json:"supportedReasoningEfforts"`
			} `json:"data"`
			Next *string `json:"nextCursor"`
		}
		if err := json.Unmarshal(res.Result, &body); err != nil {
			return nil, fmt.Errorf("Codex's model list was not understood: %w", err)
		}
		for _, m := range body.Data {
			if m.Hidden {
				continue
			}
			model := catalog.Model{ID: cmp.Or(m.Model, m.ID), Label: cmp.Or(m.DisplayName, m.Model, m.ID), Description: m.Description, Default: m.IsDefault}
			for _, e := range m.Efforts {
				model.Efforts = append(model.Efforts, e.Effort)
			}
			out = append(out, model)
		}
		if body.Next == nil || *body.Next == "" {
			break
		}
		cursor = *body.Next
	}
	return out, ctx.Err()
}

func (c *Catalog) Usage(ctx context.Context) (catalog.Usage, error) {
	rt, err := c.open()
	if err != nil {
		return catalog.Usage{}, err
	}
	defer rt.Close()
	res, err := rt.call("account/rateLimits/read", nil, 30*time.Second)
	if err != nil {
		// Signed in with an API key, or not signed in: there are no subscription limits to show.
		return catalog.Usage{Reason: "unavailable"}, nil
	}
	var body struct {
		RateLimits json.RawMessage `json:"rateLimits"`
	}
	_ = json.Unmarshal(res.Result, &body)
	usage := catalog.Usage{Limits: Limits(body.RateLimits), Plan: planOf(body.RateLimits)}
	if usage.Plan == "" {
		if acct, err := rt.call("account/read", map[string]any{"refreshToken": false}, 15*time.Second); err == nil {
			var a struct {
				Account *struct {
					Plan string `json:"planType"`
				} `json:"account"`
			}
			if json.Unmarshal(acct.Result, &a) == nil && a.Account != nil {
				usage.Plan = planName(a.Account.Plan)
			}
		}
	}
	if len(usage.Limits) == 0 {
		usage.Reason = "none"
	}
	return usage, ctx.Err()
}

type window struct {
	UsedPercent float64 `json:"usedPercent"`
	Minutes     *int64  `json:"windowDurationMins"`
	ResetsAt    *int64  `json:"resetsAt"`
}

type snapshot struct {
	Primary   *window `json:"primary"`
	Secondary *window `json:"secondary"`
	Plan      *string `json:"planType"`
}

func planOf(raw json.RawMessage) string {
	var s snapshot
	if json.Unmarshal(raw, &s) != nil || s.Plan == nil {
		return ""
	}
	return planName(*s.Plan)
}

func planName(plan string) string {
	if plan == "" || plan == "unknown" {
		return ""
	}
	return "ChatGPT " + map[string]string{"free": "Free", "go": "Go", "plus": "Plus", "pro": "Pro", "team": "Team", "business": "Business",
		"enterprise": "Enterprise", "edu": "Edu"}[plan]
}

// Limits reads a rate-limit snapshot (from `account/rateLimits/read` or the
// `account/rateLimits/updated` notification) as the catalog's limits.
func Limits(raw json.RawMessage) []catalog.Limit {
	var s snapshot
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	var out []catalog.Limit
	add := func(id string, w *window) {
		if w == nil {
			return
		}
		l := catalog.Limit{ID: id, Label: "Usage", UsedPercent: min(100, max(0, w.UsedPercent))}
		if w.Minutes != nil && *w.Minutes > 0 {
			l.WindowSeconds = *w.Minutes * 60
			switch m := *w.Minutes; {
			case m <= 300:
				l.Label = "Session"
			case m == 10080:
				l.Label = "Weekly"
			case m%1440 == 0:
				l.Label = fmt.Sprintf("%d days", m/1440)
			default:
				l.Label = fmt.Sprintf("%d hours", (m+59)/60)
			}
		}
		if w.ResetsAt != nil && *w.ResetsAt > 0 {
			l.ResetsAt = time.Unix(*w.ResetsAt, 0).UTC().Format(time.RFC3339)
		}
		out = append(out, l)
	}
	add("primary", s.Primary)
	add("secondary", s.Secondary)
	return out
}
