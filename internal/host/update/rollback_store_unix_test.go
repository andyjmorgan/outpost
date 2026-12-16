//go:build unix

package update

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRollbackProtectsMigratedScheduleStore(t *testing.T) {
	for _, fallback := range []string{"exit 1", "echo 1", "echo 2"} {
		t.Run(fallback, func(t *testing.T) {
			f, u := updated(t)
			db, err := sql.Open("sqlite", filepath.Join(u.StateDir, "sessions.db"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("PRAGMA user_version=2"); err != nil {
				t.Fatal(err)
			}
			db.Close()
			if err := os.WriteFile(PrevPath(f.binary), []byte("#!/bin/sh\n"+fallback+"\n"), 0755); err != nil {
				t.Fatal(err)
			}
			probe := func(context.Context, string) (string, error) { return "v0.1.7", nil }
			_, err = Rollback(context.Background(), u.StateDir, f.binary, "v0.1.8", "test", probe)
			if fallback == "echo 2" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || (!strings.Contains(err.Error(), "store compatibility") && !strings.Contains(err.Error(), "store version 2")) {
				t.Fatalf("unsafe rollback: %v", err)
			}
			if got := f.installed(); got != "new agent v0.1.8" {
				t.Fatalf("replaced safe binary: %s", got)
			}
			state, _ := LoadState(u.StateDir)
			if state.Pending == nil || state.RolledBack != "" {
				t.Fatal("rollback refusal changed probation")
			}
			g := f.guard(u)
			g.Start()
			if g.Fail("offline") {
				t.Fatal("probation bypassed store guard")
			}
		})
	}
}
