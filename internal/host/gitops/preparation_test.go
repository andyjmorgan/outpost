//go:build unix

// They compare git's output byte for byte, which Git for Windows changes (line endings, paths).

package gitops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreparationCounters(t *testing.T) {
	var reports []Progress
	r := &preparationRun{report: func(p Progress) error { reports = append(reports, p); return nil }}
	if err := r.phase("checkout", "sha"); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"private remote URL\nUpdating fi", "les:  12% (12/100)\rUpdating files:  18% (18/100)\rUpdating files: 100% (100/100), done.\n"} {
		if _, err := r.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	if len(reports) != 3 || reports[1].Done != 12 || reports[2].Done != 100 || reports[2].Total != 100 || reports[2].Commit != "sha" {
		t.Fatalf("reports: %+v", reports)
	}
}

func TestPrivateCheckoutAndPublication(t *testing.T) {
	r := newRepo(t)
	ctx := context.Background()
	r.write("tracked", "main\n")
	base := r.commit("initial")
	r.write("tracked", "agent is editing\n")
	target := filepath.Join(r.dir, WorktreesDir, "topic")
	cancelled := func(p Progress) error {
		if p.Phase == "finalizing" {
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatal("target visible before publication")
			}
			return context.Canceled
		}
		return nil
	}
	if _, _, err := r.svc.PrepareWorktree(ctx, r.dir, "feature/topic", "main", "prep_old", cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if list := r.run("worktree", "list"); strings.Contains(list, ".prep_") || strings.Contains(list, "topic") {
		t.Fatal(list)
	}
	if refs := r.run("branch", "--list", "feature/topic"); refs != "" {
		t.Fatal(refs)
	}
	report := func(Progress) error { return nil }
	started := make(chan string, 2)
	for _, key := range []string{"prep_one", "prep_two"} {
		go func() {
			_, _, err := r.svc.PrepareWorktree(ctx, r.dir, "feature/topic", "main", key, report)
			if err != nil {
				started <- ""
			} else {
				started <- key
			}
		}()
	}
	a, b := <-started, <-started
	if (a == "") == (b == "") {
		t.Fatalf("expected one winner, got %q and %q", a, b)
	}
	winner := a + b
	if got, err := os.ReadFile(filepath.Join(target, "tracked")); err != nil || string(got) != "main\n" {
		t.Fatalf("checkout content = %q, %v", got, err)
	}
	if got, _ := os.ReadFile(filepath.Join(r.dir, "tracked")); string(got) != "agent is editing\n" {
		t.Fatalf("changed active main: %q", got)
	}
	if head := r.git(target, "rev-parse", "HEAD"); head != base {
		t.Fatal(head)
	}
	if _, _, err := r.svc.PrepareWorktree(ctx, r.dir, "feature/topic", "main", winner, report); err != nil {
		t.Fatal("could not resume publication", err)
	}
	if _, _, err := r.svc.PrepareWorktree(ctx, r.dir, "feature/topic", "other", winner, report); err == nil {
		t.Fatal("adopted a different source")
	}
	if _, _, err := r.svc.PrepareWorktree(ctx, r.dir, "other/topic", "main", "prep_foreign", report); err == nil {
		t.Fatal("adopted another checkout")
	}
}
