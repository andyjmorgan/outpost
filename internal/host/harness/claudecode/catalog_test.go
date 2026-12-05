//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

// The `initialize` response of claude 2.1.332, cut to two models and with the account removed.
const realInitialize = `{"models":[
 {"value":"default","resolvedModel":"claude-opus-5-5","displayName":"Default (recommended)","description":"Opus 5.5 · Best for everyday, complex tasks","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"],"supportsAdaptiveThinking":true},
 {"value":"opus","resolvedModel":"claude-opus-5-5","displayName":"Opus","description":"Opus 5.5 · Best for everyday, complex tasks","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"]},
 {"value":"haiku","resolvedModel":"claude-haiku-5-5","displayName":"Haiku","description":"Haiku 5.5 · Fastest for quick answers","supportsEffort":false}],
 "commands":[],"account":{"subscriptionType":"Claude Ultra","apiProvider":"firstParty"}}`

// The `get_usage` response of claude 2.1.332, cut to the fields that are read.
const realGetUsage = `{"session":{"total_cost_usd":0},"subscription_type":"max","rate_limits_available":true,"rate_limits":{
 "five_hour":null,
 "seven_day":{"utilization":15,"resets_at":"2026-12-06T05:59:59.842044+00:00","limit_dollars":null,"locked_reason":null},
 "seven_day_opus":null,
 "extra_usage":{"is_enabled":false,"monthly_limit":null,"used_credits":null,"utilization":null},
 "limits":[{"kind":"weekly_all","group":"weekly","percent":15}],
 "spend":{"used":{"amount_minor":0,"currency":"USD","exponent":2},"limit":null,"percent":0,"enabled":false},
 "model_scoped":[{"display_name":"Fable","utilization":19,"resets_at":"2026-12-06T05:59:59.842182+00:00"}]},
 "behaviors":{}}`

func TestModelsFromInitialize(t *testing.T) {
	models, err := ModelsFromInitialize(json.RawMessage(realInitialize))
	if err != nil {
		t.Fatal(err)
	}
	want := []catalog.Model{
		{ID: "opus", Label: "Opus", Description: "Opus 5.5 · Best for everyday, complex tasks", Efforts: []string{"low", "medium", "high", "xhigh", "max"}, Default: true, Resolved: "claude-opus-5-5"},
		{ID: "haiku", Label: "Haiku", Description: "Haiku 5.5 · Fastest for quick answers", Resolved: "claude-haiku-5-5"},
	}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("models = %+v", models)
	}

	// A default that is not otherwise listed stays, first.
	models, _ = ModelsFromInitialize(json.RawMessage(`{"models":[{"value":"sonnet","resolvedModel":"s","displayName":"Sonnet"},{"value":"default","resolvedModel":"x","displayName":"Default (recommended)"}]}`))
	if len(models) != 2 || models[0].ID != "default" || !models[0].Default || models[1].Default {
		t.Fatalf("models = %+v", models)
	}
}

func TestUsageFromGetUsage(t *testing.T) {
	u, scoped, err := UsageFromGetUsage(json.RawMessage(realGetUsage))
	if err != nil {
		t.Fatal(err)
	}
	want := []catalog.Limit{
		{ID: "seven_day", Label: "Weekly", UsedPercent: 15, ResetsAt: "2026-12-06T05:59:59Z", WindowSeconds: 604800},
		{ID: "seven_day_fable", Label: "Weekly · Fable", UsedPercent: 19, ResetsAt: "2026-12-06T05:59:59Z", WindowSeconds: 604800},
	}
	if !reflect.DeepEqual(u.Limits, want) || u.Plan != "max" || u.Reason != "" || scoped != "Fable" {
		t.Fatalf("usage = %+v, scoped %q", u, scoped)
	}

	// An API-key account has no subscription windows.
	u, _, _ = UsageFromGetUsage(json.RawMessage(`{"rate_limits_available":false}`))
	if len(u.Limits) != 0 || u.Reason != catalog.ReasonUnsupported {
		t.Fatalf("usage = %+v", u)
	}

	// A monthly spend budget is a limit; mismatched currencies are not compared.
	u, _, _ = UsageFromGetUsage(json.RawMessage(`{"rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":120,"resets_at":"bad"},
	 "spend":{"enabled":true,"used":{"amount_minor":250,"currency":"USD","exponent":2},"limit":{"amount_minor":1000,"currency":"USD","exponent":2}}}}`))
	want = []catalog.Limit{{ID: "five_hour", Label: "Session", UsedPercent: 100, WindowSeconds: 18000}, {ID: "monthly_spend", Label: "Monthly spend", UsedPercent: 25}}
	if !reflect.DeepEqual(u.Limits, want) {
		t.Fatalf("limits = %+v", u.Limits)
	}
}

func TestLimitsFromRateLimitEvent(t *testing.T) {
	got := LimitsFromRateLimitEvent(json.RawMessage(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","rateLimitType":"five_hour","utilization":0.815,"resetsAt":1796119200}}`), "")
	want := []catalog.Limit{{ID: "five_hour", Label: "Session", UsedPercent: 81.5, ResetsAt: "2026-12-01T10:00:00Z", WindowSeconds: 18000}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("limits = %+v", got)
	}
	overage := json.RawMessage(`{"type":"rate_limit_event","rate_limit_info":{"rateLimitType":"seven_day_overage_included","utilization":0.2}}`)
	if got := LimitsFromRateLimitEvent(overage, ""); got != nil {
		t.Fatalf("an unnamed bucket was kept: %+v", got)
	}
	if got := LimitsFromRateLimitEvent(overage, "Fable"); len(got) != 1 || got[0].ID != "seven_day_fable" || got[0].UsedPercent != 20 {
		t.Fatalf("limits = %+v", got)
	}
	// What the recorded transcripts hold: a status and nothing to show.
	if got := LimitsFromRateLimitEvent(json.RawMessage(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed"}}`), "Fable"); got != nil {
		t.Fatalf("limits = %+v", got)
	}
}

// A rate_limit_event in a session's stream reaches OnRateLimit and is not an unknown shape.
func TestTranslatorHandsOverRateLimits(t *testing.T) {
	tr := NewTranslator()
	var seen []catalog.Limit
	c := &Catalog{OnLimits: func(_ string, l []catalog.Limit) { seen = append(seen, l...) }}
	tr.OnRateLimit = func(raw json.RawMessage) { c.RateLimitEvent("seat", raw) }
	tr.OnUnknown = func(where string, _ json.RawMessage) { t.Errorf("unknown: %s", where) }
	res := tr.Line([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"seven_day","utilization":0.5,"resetsAt":1796119200},"session_id":"s"}`))
	if len(res.Events) != 0 || len(seen) != 1 || seen[0].ID != "seven_day" || seen[0].UsedPercent != 50 {
		t.Fatalf("events %d, seen %+v", len(res.Events), seen)
	}
}

func fakeCatalog(t *testing.T, extra ...string) (*Catalog, string) {
	t.Helper()
	dir := testdir.New(t)
	fake, _ := filepath.Abs("testdata/fakecli")
	log := filepath.Join(dir, "cli.log")
	env := append([]string{"HOME=" + dir, "PATH=" + fake + ":/usr/bin:/bin", "FAKE_CLAUDE_LOG=" + log, "ANTHROPIC_API_KEY=sk-should-never-reach-the-cli"}, extra...)
	return &Catalog{Adapter: &Adapter{Env: func() []string { return env }}, Dir: filepath.Join(dir, "probe"), Timeout: 10 * time.Second}, log
}

func TestCatalogAsksTheCLIOnce(t *testing.T) {
	c, log := fakeCatalog(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	models, err := c.Models(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(models, []catalog.Model{{ID: "m-1", Label: "Model One"}}) {
		t.Fatalf("models = %+v", models)
	}
	u, err := c.Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []catalog.Limit{
		{ID: "five_hour", Label: "Session", UsedPercent: 42, ResetsAt: "2026-12-01T10:00:00Z", WindowSeconds: 18000},
		{ID: "seven_day_model_one", Label: "Weekly · Model One", UsedPercent: 7, WindowSeconds: 604800},
	}
	if !reflect.DeepEqual(u.Limits, want) || u.Plan != "max" {
		t.Fatalf("usage = %+v", u)
	}

	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	runs := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(runs) != 1 {
		t.Fatalf("the CLI ran %d times for one models and one usage read", len(runs))
	}
	var run struct {
		Argv   []string `json:"argv"`
		Cwd    string   `json:"cwd"`
		Leaked []string `json:"leaked"`
	}
	_ = json.Unmarshal([]byte(runs[0]), &run)
	if len(run.Leaked) != 0 || run.Cwd != c.Dir || run.Argv[0] != "-p" {
		t.Fatalf("run = %+v", run)
	}

	// The scoped bucket of a later stream event lands on the row the read named.
	var seen []catalog.Limit
	c.OnLimits = func(_ string, l []catalog.Limit) { seen = l }
	c.RateLimitEvent("seat", json.RawMessage(`{"type":"rate_limit_event","rate_limit_info":{"rateLimitType":"seven_day_overage_included","utilization":0.09}}`))
	if len(seen) != 1 || seen[0].ID != "seven_day_model_one" || seen[0].UsedPercent != 9 {
		t.Fatalf("seen = %+v", seen)
	}
}

func TestCatalogWithACLIBeforeGetUsage(t *testing.T) {
	c, _ := fakeCatalog(t, "FAKE_CLAUDE_USAGE=old")
	u, err := c.Usage(context.Background())
	if err != nil || len(u.Limits) != 0 || u.Reason != catalog.ReasonUnsupported {
		t.Fatalf("usage = %+v, %v", u, err)
	}
	if models, err := c.Models(context.Background()); err != nil || len(models) != 1 {
		t.Fatalf("models = %+v, %v", models, err)
	}
}

func TestCatalogWithoutACLI(t *testing.T) {
	c := &Catalog{Adapter: &Adapter{Binary: "/nonexistent/claude", Env: func() []string { return nil }}, Dir: testdir.New(t)}
	if _, err := c.Models(context.Background()); err == nil {
		t.Fatal("no error without a CLI")
	}
}

func TestIdentityUsesTheActiveProfile(t *testing.T) {
	dir := testdir.New(t)
	err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"oauthAccount":{"accountUuid":"user","organizationUuid":"org","emailAddress":"person@example.org","organizationName":"Work","organizationRateLimitTier":"default_claude_max_20x"}}`), 0600)
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + testdir.New(t), "CLAUDE_CONFIG_DIR=" + dir}
	account := initAccount{Email: "person@example.org", Organization: "Work"}
	key, tier := account.identity(env)
	if key != catalog.AccountKey("claude", "user", "org") || tier != "Claude Max 20×" {
		t.Fatalf("identity = %q, %q", key, tier)
	}
	account.Organization = "Personal"
	if key, _ := account.identity(env); key != "" {
		t.Fatal("matched another organization")
	}
}
