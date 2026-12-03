package claudecode

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Catalog answers which models Claude Code offers and what the signed-in account has used. It
// starts the CLI the way a session does, asks two control requests and ends it: `initialize`
// (models, account) and `get_usage` (limits). No prompt is sent, so nothing is spent and no
// transcript is written.
type Catalog struct {
	// Adapter supplies the binary and the environment, so the probe signs in as sessions do.
	Adapter *Adapter
	// Dir is where the probe runs (default: a fixed empty directory under the temp directory,
	// so no project's settings, hooks or MCP servers load).
	Dir string
	// OnLimits is told about limits the CLI reports while a turn runs (RateLimitEvent).
	OnLimits func(key string, limits []catalog.Limit)
	// Timeout bounds each control request (default 20 s).
	Timeout time.Duration

	mu     sync.Mutex // one probe at a time; the second caller reuses the first one's answer
	last   *probe
	lastAt time.Time

	nmu    sync.Mutex
	scoped string // the model the weekly model-scoped limit is for, from the last probe
}

func (c *Catalog) Harness() string { return session.HarnessClaude }

type probe struct {
	accountKey string
	tier       string
	init       initBody
	usage      *usageBody
	usageErr   error
}

// initBody is the part of the `initialize` control response the catalog reads.
type initBody struct {
	Models []struct {
		Value          string   `json:"value"`
		ResolvedModel  string   `json:"resolvedModel"`
		DisplayName    string   `json:"displayName"`
		Description    string   `json:"description"`
		SupportsEffort bool     `json:"supportsEffort"`
		EffortLevels   []string `json:"supportedEffortLevels"`
	} `json:"models"`
	Account initAccount `json:"account"`
}

type initAccount struct {
	Email            string `json:"email"`
	Organization     string `json:"organization"`
	SubscriptionType string `json:"subscriptionType"`
}

// Claude sends display details during initialize. Match them to this profile's
// local account metadata before using its stable IDs or tier.
func (a initAccount) identity(env []string) (key, tier string) {
	if a.Email == "" || a.Organization == "" {
		return "", ""
	}
	dir := cmp.Or(lookup(env, "CLAUDE_CONFIG_DIR"), lookup(env, "HOME"))
	if dir == "" {
		return "", ""
	}
	data, err := os.ReadFile(filepath.Join(dir, ".claude.json"))
	if err != nil {
		return "", ""
	}
	var config struct {
		Account struct {
			User         string `json:"accountUuid"`
			Workspace    string `json:"organizationUuid"`
			Email        string `json:"emailAddress"`
			Organization string `json:"organizationName"`
			UserTier     string `json:"userRateLimitTier"`
			OrgTier      string `json:"organizationRateLimitTier"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(data, &config) != nil {
		return "", ""
	}
	stored := config.Account
	if !strings.EqualFold(a.Email, stored.Email) || a.Organization != stored.Organization {
		return "", ""
	}
	switch cmp.Or(stored.UserTier, stored.OrgTier) {
	case "default_claude_max_20x":
		tier = "Claude Max 20×"
	case "default_claude_max_5x":
		tier = "Claude Max 5×"
	}
	return catalog.AccountKey(session.HarnessClaude, stored.User, stored.Workspace), tier
}

type usageWindow struct {
	Utilization *float64 `json:"utilization"` // 0 to 100
	ResetsAt    string   `json:"resets_at"`
}

type money struct {
	AmountMinor float64 `json:"amount_minor"`
	Currency    string  `json:"currency"`
	Exponent    int     `json:"exponent"`
}

// usageBody is the part of the `get_usage` control response the catalog reads.
type usageBody struct {
	SubscriptionType    string `json:"subscription_type"`
	RateLimitsAvailable bool   `json:"rate_limits_available"`
	RateLimits          *struct {
		FiveHour    *usageWindow `json:"five_hour"`
		SevenDay    *usageWindow `json:"seven_day"`
		ModelScoped []struct {
			DisplayName string `json:"display_name"`
			usageWindow
		} `json:"model_scoped"`
		ExtraUsage *struct {
			IsEnabled    bool     `json:"is_enabled"`
			MonthlyLimit *float64 `json:"monthly_limit"`
			UsedCredits  *float64 `json:"used_credits"`
			Utilization  *float64 `json:"utilization"`
		} `json:"extra_usage"`
		Spend *struct {
			Enabled bool   `json:"enabled"`
			Used    *money `json:"used"`
			Limit   *money `json:"limit"`
		} `json:"spend"`
	} `json:"rate_limits"`
}

const (
	fiveHours = 5 * 60 * 60
	sevenDays = 7 * 24 * 60 * 60
)

// The windows the CLI names, as T3 Code labels them.
var claudeWindows = map[string]catalog.Limit{
	"five_hour": {ID: "five_hour", Label: "Session", WindowSeconds: fiveHours},
	"seven_day": {ID: "seven_day", Label: "Weekly", WindowSeconds: sevenDays},
}

var nonToken = regexp.MustCompile(`[^a-z0-9]+`)

func scopedLimit(name string, percent float64, resetsAt string) catalog.Limit {
	return catalog.Limit{ID: "seven_day_" + nonToken.ReplaceAllString(strings.ToLower(name), "_"), Label: "Weekly · " + name,
		UsedPercent: clampPercent(percent), ResetsAt: resetsAt, WindowSeconds: sevenDays}
}

func clampPercent(p float64) float64 {
	if math.IsNaN(p) {
		return 0
	}
	return math.Round(math.Max(0, math.Min(100, p))*10) / 10
}

func isoTime(s string) string {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// ModelsFromInitialize maps the `initialize` response's models. The CLI lists a "default" entry
// that stands for one of the others; it is folded into that one.
func ModelsFromInitialize(raw json.RawMessage) ([]catalog.Model, error) {
	var body initBody
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("reading Claude Code's models: %w", err)
	}
	return body.models(), nil
}

func (b *initBody) models() []catalog.Model {
	out := []catalog.Model{}
	resolved := map[string]string{}
	defaultResolved := ""
	for _, m := range b.Models {
		if m.Value == "" {
			continue
		}
		if m.Value == "default" && m.ResolvedModel != "" {
			defaultResolved = m.ResolvedModel
			continue
		}
		model := catalog.Model{ID: m.Value, Label: cmp.Or(m.DisplayName, m.Value), Description: m.Description, Default: m.Value == "default", Resolved: m.ResolvedModel}
		if m.SupportsEffort {
			model.Efforts = m.EffortLevels
		}
		resolved[m.Value] = m.ResolvedModel
		out = append(out, model)
	}
	if defaultResolved != "" {
		for i := range out {
			if resolved[out[i].ID] == defaultResolved {
				out[i].Default = true
				return out
			}
		}
		// The default is a model the list does not otherwise offer.
		for _, m := range b.Models {
			if m.Value == "default" {
				d := catalog.Model{ID: m.Value, Label: cmp.Or(m.DisplayName, "Default"), Description: m.Description, Default: true, Resolved: m.ResolvedModel}
				if m.SupportsEffort {
					d.Efforts = m.EffortLevels
				}
				return append([]catalog.Model{d}, out...)
			}
		}
	}
	return out
}

// UsageFromGetUsage maps the `get_usage` response. Its percentages are already 0 to 100. The
// second result is the model the weekly model-scoped limit applies to, if there is one.
func UsageFromGetUsage(raw json.RawMessage) (catalog.Usage, string, error) {
	var body usageBody
	if err := json.Unmarshal(raw, &body); err != nil {
		return catalog.Usage{}, "", fmt.Errorf("reading Claude Code's usage: %w", err)
	}
	u, scoped := body.usage()
	return u, scoped, nil
}

func (b *usageBody) usage() (catalog.Usage, string) {
	u := catalog.Usage{Plan: b.SubscriptionType}
	rl := b.RateLimits
	if !b.RateLimitsAvailable || rl == nil {
		u.Reason = catalog.ReasonUnsupported
		return u, ""
	}
	add := func(id string, w *usageWindow) {
		if w == nil || w.Utilization == nil {
			return
		}
		l := claudeWindows[id]
		l.UsedPercent, l.ResetsAt = clampPercent(*w.Utilization), isoTime(w.ResetsAt)
		u.Limits = append(u.Limits, l)
	}
	add("five_hour", rl.FiveHour)
	add("seven_day", rl.SevenDay)
	scoped := ""
	for _, m := range rl.ModelScoped {
		if m.DisplayName == "" || m.Utilization == nil {
			continue
		}
		u.Limits = append(u.Limits, scopedLimit(m.DisplayName, *m.Utilization, isoTime(m.ResetsAt)))
		if scoped == "" {
			scoped = m.DisplayName
		}
	}
	if p, ok := spendPercent(rl.Spend, rl.ExtraUsage); ok {
		u.Limits = append(u.Limits, catalog.Limit{ID: "monthly_spend", Label: "Monthly spend", UsedPercent: p})
	}
	if len(u.Limits) == 0 {
		u.Reason = catalog.ReasonUnsupported
	}
	return u, scoped
}

func ratio(used, limit float64) (float64, bool) {
	if used < 0 || limit <= 0 {
		return 0, false
	}
	return clampPercent(used / limit * 100), true
}

// spendPercent is how much of the monthly extra-usage budget is spent, when one is set.
func spendPercent(spend *struct {
	Enabled bool   `json:"enabled"`
	Used    *money `json:"used"`
	Limit   *money `json:"limit"`
}, extra *struct {
	IsEnabled    bool     `json:"is_enabled"`
	MonthlyLimit *float64 `json:"monthly_limit"`
	UsedCredits  *float64 `json:"used_credits"`
	Utilization  *float64 `json:"utilization"`
}) (float64, bool) {
	if spend != nil && spend.Enabled && spend.Used != nil && spend.Limit != nil &&
		spend.Used.Currency != "" && spend.Used.Currency == spend.Limit.Currency && spend.Used.Exponent == spend.Limit.Exponent {
		if p, ok := ratio(spend.Used.AmountMinor, spend.Limit.AmountMinor); ok {
			return p, true
		}
	}
	if extra == nil || !extra.IsEnabled {
		return 0, false
	}
	if extra.UsedCredits != nil && extra.MonthlyLimit != nil {
		if p, ok := ratio(*extra.UsedCredits, *extra.MonthlyLimit); ok {
			return p, true
		}
	}
	if extra.Utilization != nil && *extra.Utilization >= 0 {
		return clampPercent(*extra.Utilization), true
	}
	return 0, false
}

// LimitsFromRateLimitEvent maps a `rate_limit_event` line, which the CLI writes while a turn
// runs. Here utilisation is 0 to 1 and the reset is in epoch seconds. scoped names the model
// the "seven_day_overage_included" bucket belongs to; without it that bucket is dropped, since
// it could not be matched to a row of the full read.
func LimitsFromRateLimitEvent(raw json.RawMessage, scoped string) []catalog.Limit {
	var l struct {
		Info struct {
			RateLimitType string   `json:"rateLimitType"`
			Utilization   *float64 `json:"utilization"`
			ResetsAt      float64  `json:"resetsAt"`
		} `json:"rate_limit_info"`
	}
	if json.Unmarshal(raw, &l) != nil || l.Info.Utilization == nil {
		return nil
	}
	percent, resets := clampPercent(*l.Info.Utilization*100), ""
	if l.Info.ResetsAt > 0 {
		resets = time.Unix(int64(l.Info.ResetsAt), 0).UTC().Format(time.RFC3339)
	}
	if w, ok := claudeWindows[l.Info.RateLimitType]; ok {
		w.UsedPercent, w.ResetsAt = percent, resets
		return []catalog.Limit{w}
	}
	if l.Info.RateLimitType == "seven_day_overage_included" && scoped != "" {
		return []catalog.Limit{scopedLimit(scoped, percent, resets)}
	}
	return nil
}

// RateLimitEvent takes a `rate_limit_event` line from a running session (Adapter.OnRateLimit)
// and passes what it says to OnLimits.
func (c *Catalog) RateLimitEvent(key string, raw json.RawMessage) {
	c.nmu.Lock()
	scoped := c.scoped
	c.nmu.Unlock()
	if limits := LimitsFromRateLimitEvent(raw, scoped); len(limits) > 0 && c.OnLimits != nil {
		c.OnLimits(key, limits)
	}
}

// Models lists what the CLI's model picker offers this account.
func (c *Catalog) Models(ctx context.Context) ([]catalog.Model, error) {
	p, err := c.probe(ctx)
	if err != nil {
		return nil, err
	}
	return p.init.models(), nil
}

// Usage reads the account's limits. An account without subscription limits (an API key) has
// none, which is not an error.
func (c *Catalog) Usage(ctx context.Context) (catalog.Usage, error) {
	p, err := c.probe(ctx)
	if err != nil {
		return catalog.Usage{}, err
	}
	if p.usage == nil {
		var refused *refusal
		if errors.As(p.usageErr, &refused) && refused.code == "unsupported_request" {
			// A CLI from before `get_usage`.
			return catalog.Usage{Plan: p.init.Account.SubscriptionType, Reason: catalog.ReasonUnsupported}, nil
		}
		return catalog.Usage{}, p.usageErr
	}
	u, _ := p.usage.usage()
	u.AccountKey = p.accountKey
	u.Plan = cmp.Or(p.tier, p.init.Account.SubscriptionType, u.Plan)
	return u, nil
}

// probe runs the CLI once for both questions. Models and Usage are usually asked together, so
// an answer is reused for a short while.
func (c *Catalog) probe(ctx context.Context) (*probe, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last != nil && time.Since(c.lastAt) < 20*time.Second {
		return c.last, nil
	}
	p, err := c.run(ctx)
	if err != nil {
		return nil, err
	}
	if p.usage != nil {
		_, scoped := p.usage.usage()
		c.nmu.Lock()
		c.scoped = scoped
		c.nmu.Unlock()
	}
	c.last, c.lastAt = p, time.Now()
	return p, nil
}

// refusal is the CLI saying no to a control request.
type refusal struct{ message, code string }

func (r *refusal) Error() string { return r.message }

func (c *Catalog) run(ctx context.Context) (*probe, error) {
	a := c.Adapter
	if a == nil {
		a = &Adapter{}
	}
	env := a.environment()
	binary := cmp.Or(a.Binary, "claude")
	if !strings.Contains(binary, "/") {
		for _, dir := range filepath.SplitList(lookup(env, "PATH")) {
			if st, err := os.Stat(filepath.Join(dir, binary)); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
				binary = filepath.Join(dir, binary)
				break
			}
		}
	}
	dir := c.Dir
	if dir == "" {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("outpost-claude-probe-%d", os.Getuid()))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	cmd := exec.Command(binary, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--permission-prompt-tool", "stdio", "--permission-mode", "default", "--session-id", newUUID())
	cmd.Dir, cmd.Env = dir, env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr tailBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start Claude Code: %w", err)
	}
	lines := make(chan []byte, 16)
	go func() {
		defer close(lines)
		reader := bufio.NewReaderSize(stdout, 1<<20)
		for {
			line, err := reader.ReadBytes('\n')
			if line = bytes.TrimSpace(line); len(line) > 0 {
				lines <- line
			}
			if err != nil {
				return
			}
		}
	}()
	defer func() {
		_ = stdin.Close()
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		go func() {
			gone := make(chan struct{})
			go func() {
				for range lines { // let the reader finish
				}
				_ = cmd.Wait()
				close(gone)
			}()
			select {
			case <-gone:
			case <-time.After(5 * time.Second):
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
		}()
	}()

	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	n := 0
	ask := func(request map[string]any) (json.RawMessage, error) {
		n++
		id := fmt.Sprintf("cat_%d_%s", n, newUUID()[:8])
		line, _ := json.Marshal(ControlRequest(id, request))
		if _, err := stdin.Write(append(line, '\n')); err != nil {
			return nil, errors.New(cmp.Or(stderr.String(), "Claude Code exited"))
		}
		deadline := time.NewTimer(timeout)
		defer deadline.Stop()
		for {
			select {
			case raw, ok := <-lines:
				if !ok {
					return nil, errors.New(cmp.Or(stderr.String(), "Claude Code exited"))
				}
				var m struct {
					Type     string `json:"type"`
					Response struct {
						Subtype   string          `json:"subtype"`
						RequestID string          `json:"request_id"`
						Error     string          `json:"error"`
						ErrorCode string          `json:"error_code"`
						Response  json.RawMessage `json:"response"`
					} `json:"response"`
				}
				if json.Unmarshal(raw, &m) != nil || m.Type != "control_response" || m.Response.RequestID != id {
					continue
				}
				if m.Response.Subtype != "success" {
					return nil, &refusal{message: cmp.Or(m.Response.Error, "the request was refused"), code: m.Response.ErrorCode}
				}
				return m.Response.Response, nil
			case <-deadline.C:
				return nil, errors.New("no answer from Claude Code")
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}

	raw, err := ask(map[string]any{"subtype": "initialize", "hooks": nil})
	if err != nil {
		return nil, fmt.Errorf("Claude Code did not start: %w", err)
	}
	p := &probe{}
	if err := json.Unmarshal(raw, &p.init); err != nil {
		return nil, fmt.Errorf("reading Claude Code's models: %w", err)
	}
	p.accountKey, p.tier = p.init.Account.identity(env)
	// skip_behaviors leaves out the scan of local transcripts that /usage's advice needs.
	raw, err = ask(map[string]any{"subtype": "get_usage", "skip_behaviors": true})
	if err != nil {
		p.usageErr = fmt.Errorf("reading usage from Claude Code: %w", err)
		return p, nil
	}
	var body usageBody
	if err := json.Unmarshal(raw, &body); err != nil {
		p.usageErr = fmt.Errorf("reading Claude Code's usage: %w", err)
		return p, nil
	}
	p.usage = &body
	return p, nil
}
