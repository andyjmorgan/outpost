package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Update CLIs when idle (docs/contract.md, "Coding CLI updates"). With the machine's setting
// and the account's cli_auto_update switch both on, the machine runs a CLI's own updater, the
// same one tools.update runs, once a newer version has been the newest it has seen for a day
// and no session of that CLI is working. It checks that just before each update.

// Timings, variables so tests can shorten them.
var (
	autoFirst  = 5 * time.Minute // after start
	autoEvery  = time.Hour
	autoJitter = 10 * time.Minute
	// autoWait is how long a version must have been the newest before it is installed.
	autoWait = 24 * time.Hour
)

// autoRetry is how long after the nth failure in a row the next try waits.
func autoRetry(failures int) time.Duration {
	switch {
	case failures <= 1:
		return 6 * time.Hour
	case failures == 2:
		return 12 * time.Hour
	default:
		return 24 * time.Hour
	}
}

// autoState is tools.json in the state directory.
type autoState struct {
	Enabled   bool                 `json:"enabled"`
	ChangedAt *time.Time           `json:"changedAt,omitempty"`
	Tools     map[string]*autoTool `json:"tools,omitempty"`
}

type autoTool struct {
	// Latest is the newest version seen, and Since when it was first seen as that.
	Latest string    `json:"latest"`
	Since  time.Time `json:"since"`
	// Last is the last automatic attempt; Failures counts the failed ones in a row.
	Last     *autoAttempt `json:"last,omitempty"`
	Failures int          `json:"failures,omitempty"`
}

type autoAttempt struct {
	At      time.Time  `json:"at"`
	Target  string     `json:"target"`
	OK      bool       `json:"ok"`
	After   string     `json:"after,omitempty"`
	Error   string     `json:"error,omitempty"`
	RetryAt *time.Time `json:"retryAt,omitempty"`
}

func (a *autoAttempt) wire() *wire.ToolAutoAttempt {
	if a == nil {
		return nil
	}
	return &wire.ToolAutoAttempt{At: wire.Time(a.At), Target: a.Target, Ok: a.OK, After: wire.Opt(a.After),
		Error: wire.Opt(a.Error), RetryAt: wire.TimePtr(a.RetryAt)}
}

func (st *autoState) wire() *wire.ToolsAutoUpdate {
	return &wire.ToolsAutoUpdate{Enabled: st.Enabled, ChangedAt: wire.TimePtr(st.ChangedAt)}
}

func (s *Service) clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

func (s *Service) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// loadAuto reads tools.json once; the caller holds autoMu.
func (s *Service) loadAuto() *autoState {
	if s.auto != nil {
		return s.auto
	}
	s.auto = &autoState{}
	if s.StatePath != "" {
		raw, err := os.ReadFile(s.StatePath)
		if err == nil {
			if err := json.Unmarshal(raw, s.auto); err != nil {
				s.logf("tools: %s is unreadable, starting again: %v", s.StatePath, err)
				s.auto = &autoState{}
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			s.logf("tools: reading %s: %v", s.StatePath, err)
		}
	}
	if s.auto.Tools == nil {
		s.auto.Tools = map[string]*autoTool{}
	}
	return s.auto
}

// saveAuto writes tools.json; the caller holds autoMu.
func (s *Service) saveAuto() error {
	if s.StatePath == "" {
		return nil
	}
	raw, err := json.MarshalIndent(s.auto, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.StatePath + ".tmp"
	if err := os.MkdirAll(filepath.Dir(s.StatePath), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.StatePath)
}

// AutoUpdate is the machine's setting.
func (s *Service) AutoUpdate() wire.ToolsAutoUpdate {
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	return *s.loadAuto().wire()
}

// SetAutoUpdate answers tools.autoUpdate.set.
func (s *Service) SetAutoUpdate(enabled bool) (wire.ToolsAutoUpdate, error) {
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	st := s.loadAuto()
	if st.Enabled != enabled {
		now := s.clock()
		st.Enabled, st.ChangedAt = enabled, &now
		if err := s.saveAuto(); err != nil {
			return wire.ToolsAutoUpdate{}, wire.Errorf(wire.CodeAgentError, "saving the setting: %v", err)
		}
		s.logf("tools: update CLIs when idle turned %s", map[bool]string{true: "on", false: "off"}[enabled])
	}
	return *st.wire(), nil
}

// seeLatest records that latest is the newest version of tool, and answers since when.
func (s *Service) seeLatest(tool, latest string) time.Time {
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	st := s.loadAuto()
	t := st.Tools[tool]
	if t == nil {
		t = &autoTool{}
		st.Tools[tool] = t
	}
	if t.Latest != latest {
		t.Latest, t.Since = latest, s.clock()
		if err := s.saveAuto(); err != nil {
			s.logf("tools: saving %s: %v", s.StatePath, err)
		}
	}
	return t.Since
}

func (s *Service) lastAuto(tool string) *autoAttempt {
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	if t := s.loadAuto().Tools[tool]; t != nil {
		return t.Last
	}
	return nil
}

func (s *Service) registerAuto(r *rpc.Router) {
	r.Handle(wire.MethodToolsAutoUpdateSet, rpc.Typed(func(c *rpc.Call, p *wire.ToolsAutoUpdateSetParams) (any, error) {
		return s.SetAutoUpdate(p.Enabled)
	}), false)
}

// autoOn says whether automatic updating may run: the machine's setting and the account's switch.
func (s *Service) autoOn() bool {
	if s.Allowed == nil || !s.Allowed() {
		return false
	}
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	return s.loadAuto().Enabled
}

// RunAuto updates CLIs by themselves until ctx ends: first a few minutes after start, then
// about every hour.
func (s *Service) RunAuto(ctx context.Context) {
	wait := autoFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		s.AutoPass(ctx)
		wait = autoEvery
		if autoJitter > 0 {
			wait += time.Duration(rand.Int64N(int64(2*autoJitter))) - autoJitter
		}
	}
}

// AutoPass is one look at every CLI, updating each one that is due. It answers the tools it
// tried to update.
func (s *Service) AutoPass(ctx context.Context) []string {
	if !s.autoOn() {
		return nil
	}
	env := s.Env()
	if s.held == nil {
		s.held = map[string]string{}
	}
	var tried []string
	for _, c := range CLIs {
		if ctx.Err() != nil || !s.autoOn() {
			return tried
		}
		current := ""
		if updaters[c.Harness] != nil {
			current = hostenv.Version(env, c.Bin)
		}
		if current == "" {
			continue
		}
		latest := s.latestVersion(ctx, env, c.Harness)
		if latest == "" || !newer(latest, current) {
			continue
		}
		since := s.seeLatest(c.Harness, latest)
		now := s.clock()
		if now.Sub(since) < autoWait {
			continue
		}
		if last := s.lastAuto(c.Harness); last != nil && last.RetryAt != nil && now.Before(*last.RetryAt) {
			continue
		}
		// Just before updating: a session of this CLI working now holds it back to the next pass.
		if s.Busy != nil {
			busy, err := s.Busy(ctx, c.Harness)
			if err != nil || busy {
				if s.held[c.Harness] != latest {
					s.held[c.Harness] = latest
					why := "a session is working"
					if err != nil {
						why = err.Error()
					}
					s.logf("tools: auto-update %s %s to %s held back: %s", c.Harness, current, latest, why)
				}
				continue
			}
		}
		delete(s.held, c.Harness)
		tried = append(tried, c.Harness)
		s.autoUpdate(ctx, c.Harness, current, latest)
	}
	return tried
}

func (s *Service) autoUpdate(ctx context.Context, tool, current, target string) {
	s.logf("tools: auto-update %s %s to %s: starting", tool, current, target)
	res, err := s.Update(ctx, tool)
	now := s.clock()
	at := &autoAttempt{At: now, Target: target}
	if res != nil {
		at.After = res.After
	}
	switch {
	case err != nil:
		at.Error = err.Error()
	case res.After == "":
		at.Error = "the version afterwards could not be read"
	case newer(target, res.After):
		at.Error = "still on " + res.After + " after the update"
		if line := lastLine(res.Output, ""); line != "" {
			at.Error += ": " + line
		}
	default:
		at.OK = true
	}
	s.autoMu.Lock()
	t := s.loadAuto().Tools[tool]
	if t == nil {
		t = &autoTool{Latest: target, Since: now}
		s.auto.Tools[tool] = t
	}
	if at.OK {
		t.Failures = 0
	} else {
		t.Failures++
		retry := now.Add(autoRetry(t.Failures))
		at.RetryAt = &retry
	}
	t.Last = at
	failures := t.Failures
	if err := s.saveAuto(); err != nil {
		s.logf("tools: saving %s: %v", s.StatePath, err)
	}
	s.autoMu.Unlock()
	if at.OK {
		s.logf("tools: auto-update %s %s to %s: done, now %s", tool, current, target, at.After)
	} else {
		s.logf("tools: auto-update %s %s to %s: failed (%d in a row, next try after %s): %s", tool, current, target,
			failures, at.RetryAt.Format(time.RFC3339), at.Error)
	}
}
