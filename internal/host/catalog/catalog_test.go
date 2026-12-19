package catalog

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fake struct {
	calls   atomic.Int32
	release chan struct{} // closed to let calls return (nil: at once)
	mu      sync.Mutex
	err     error
	usage   Usage
}

func (f *fake) Harness() string { return "claude" }

func (f *fake) wait() error {
	f.calls.Add(1)
	if f.release != nil {
		<-f.release
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

func (f *fake) Models(context.Context) ([]Model, error) {
	if err := f.wait(); err != nil {
		return nil, err
	}
	return []Model{{ID: "m", Label: "M", Default: true}}, nil
}

func (f *fake) Usage(context.Context) (Usage, error) {
	if err := f.wait(); err != nil {
		return Usage{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.usage, nil
}

func (f *fake) fail(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

func TestConcurrentCallsShareOneQuestionAndTheAnswerIsCached(t *testing.T) {
	f := &fake{release: make(chan struct{})}
	s := New(f)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := s.Models(context.Background(), "claude", "")
			if err != nil || len(res.Models) != 1 || res.FetchedAt == "" {
				t.Errorf("models = %+v, %v", res, err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(f.release)
	wg.Wait()
	if _, err := s.Models(context.Background(), "claude", ""); err != nil {
		t.Fatal(err)
	}
	if n := f.calls.Load(); n != 1 {
		t.Fatalf("the provider was asked %d times", n)
	}
}

func TestACallerThatLeavesDoesNotCancelTheQuestion(t *testing.T) {
	f := &fake{release: make(chan struct{})}
	s := New(f)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Models(ctx, "claude", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	close(f.release)
	res, err := s.Models(context.Background(), "claude", "")
	if err != nil || len(res.Models) != 1 || f.calls.Load() != 1 {
		t.Fatalf("models = %+v, %v after %d calls", res, err, f.calls.Load())
	}
}

func TestAnExpiredAnswerIsAskedAgainAndAFailureKeepsTheLastOne(t *testing.T) {
	f := &fake{usage: Usage{Limits: []Limit{{ID: "five_hour", Label: "Session", UsedPercent: 10}}, Plan: "max"}}
	s := New(f)
	now := time.Now()
	s.now = func() time.Time { return now }
	first, err := s.Usage(context.Background(), "claude", "")
	if err != nil || len(first.Limits) != 1 || first.Plan != "max" {
		t.Fatalf("usage = %+v, %v", first, err)
	}
	now = now.Add(s.UsageTTL + time.Second)
	f.fail(errors.New("signed out"))
	again, err := s.Usage(context.Background(), "claude", "")
	if err != nil || len(again.Limits) != 1 || again.FetchedAt != first.FetchedAt {
		t.Fatalf("usage = %+v, %v", again, err)
	}
	if f.calls.Load() != 2 {
		t.Fatalf("calls = %d", f.calls.Load())
	}
}

func TestUsageWithNothingToShow(t *testing.T) {
	f := &fake{}
	s := New(f)
	res, err := s.Usage(context.Background(), "claude", "")
	if err != nil || res.Limits == nil || len(res.Limits) != 0 || res.Reason != ReasonUnsupported {
		t.Fatalf("usage = %+v, %v", res, err)
	}

	broken := &fake{}
	broken.fail(errors.New("no CLI"))
	s = New(broken)
	res, err = s.Usage(context.Background(), "claude", "")
	if err != nil || res.Limits == nil || res.Reason != ReasonFailed {
		t.Fatalf("usage = %+v, %v", res, err)
	}
	if _, err := s.Models(context.Background(), "claude", ""); err == nil {
		t.Fatal("a models failure with nothing cached must be an error")
	}
	if _, err := s.Usage(context.Background(), "codex", ""); !errors.Is(err, ErrUnknownHarness) {
		t.Fatalf("err = %v", err)
	}
}

func TestObserveMergesByID(t *testing.T) {
	f := &fake{usage: Usage{AccountKey: "active", Limits: []Limit{{ID: "five_hour", Label: "Session", UsedPercent: 10}, {ID: "seven_day", Label: "Weekly", UsedPercent: 5}}, Plan: "max"}}
	s := New(f)
	if _, err := s.Usage(context.Background(), "claude", ""); err != nil {
		t.Fatal(err)
	}
	s.Observe("claude", "", "active", []Limit{{ID: "five_hour", Label: "Session", UsedPercent: 12}})
	s.Observe("claude", "", "old-seat", []Limit{{ID: "five_hour", UsedPercent: 99}})
	s.Observe("claude", "", "", []Limit{{ID: "five_hour", UsedPercent: 98}})
	res, _ := s.Usage(context.Background(), "claude", "")
	if len(res.Limits) != 2 || res.Limits[0].UsedPercent != 12 || res.Limits[1].UsedPercent != 5 || res.Plan != "max" || f.calls.Load() != 1 {
		t.Fatalf("usage = %+v after %d calls", res, f.calls.Load())
	}

	// Seen before anything was read: the first read still asks the CLI, and its answer wins.
	g := &fake{usage: Usage{Limits: []Limit{{ID: "seven_day", Label: "Weekly", UsedPercent: 5}}}}
	s = New(g)
	s.Observe("claude", "", "active", []Limit{{ID: "five_hour", Label: "Session", UsedPercent: 3}})
	res, _ = s.Usage(context.Background(), "claude", "")
	if g.calls.Load() != 1 || len(res.Limits) != 1 || res.Limits[0].ID != "seven_day" {
		t.Fatalf("usage = %+v after %d calls", res, g.calls.Load())
	}
}

func TestProfilesHaveIndependentUsageAndUpdates(t *testing.T) {
	personal := &fake{usage: Usage{AccountKey: "personal", Limits: []Limit{{ID: "weekly", UsedPercent: 90}}}}
	work := &fake{usage: Usage{AccountKey: "work", Limits: []Limit{{ID: "weekly", UsedPercent: 10}}}}
	s := New(personal)
	s.Add("Work", work)
	ctx := context.Background()
	_, _ = s.Usage(ctx, "claude", "")
	_, _ = s.Usage(ctx, "claude", "Work")
	s.Observe("claude", "Work", "work", []Limit{{ID: "weekly", UsedPercent: 12}})
	for profile, want := range map[string]float64{"": 90, "Work": 12} {
		got, err := s.Usage(ctx, "claude", profile)
		if err != nil || len(got.Limits) != 1 || got.Limits[0].UsedPercent != want {
			t.Fatalf("%q = %+v, %v", profile, got, err)
		}
	}
	if _, err := s.Usage(ctx, "claude", "missing"); !errors.Is(err, ErrUnknownHarness) {
		t.Fatalf("unknown profile: %v", err)
	}
}

func TestSetModelsReplacesTheCachedListWithoutAskingTheProvider(t *testing.T) {
	f := &fake{}
	s := New(f)
	s.SetModels("claude", "", []Model{{ID: "pushed", Label: "Pushed", Default: true}})
	res, err := s.Models(context.Background(), "claude", "")
	if err != nil || len(res.Models) != 1 || res.Models[0].ID != "pushed" || res.FetchedAt == "" {
		t.Fatalf("models = %+v, %v", res, err)
	}
	if n := f.calls.Load(); n != 0 {
		t.Fatalf("the provider was asked %d times", n)
	}
	// An empty push, or one for a harness with no provider, changes nothing.
	s.SetModels("claude", "", nil)
	s.SetModels("codex", "", []Model{{ID: "x"}})
	if res, _ := s.Models(context.Background(), "claude", ""); res.Models[0].ID != "pushed" {
		t.Fatalf("models = %+v", res)
	}
	if _, err := s.Models(context.Background(), "codex", ""); !errors.Is(err, ErrUnknownHarness) {
		t.Fatalf("codex: %v", err)
	}
}
