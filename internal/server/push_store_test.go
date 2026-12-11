package server

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Use a private schema when an integration database is available. The same
// lifecycle assertions always run against the in-memory implementation.
func TestPushStore(t *testing.T) {
	t.Run("memory", func(t *testing.T) { checkPushStore(t, &MemoryStore{}) })
	for _, sealing := range []bool{false, true} {
		t.Run(map[bool]string{false: "postgres", true: "postgres sealed"}[sealing], func(t *testing.T) {
			store := isolatedPushStore(t)
			if sealing {
				store.sealer = testSealer(t)
				store.sealing.Store(true)
			}
			checkPushStore(t, store)
		})
	}
}

// isolatedPushStore is a store on a private schema holding the server's tables.
func isolatedPushStore(t *testing.T) *PostgresStore {
	t.Helper()
	dsn := os.Getenv("OUTPOST_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set OUTPOST_TEST_DATABASE_URL to test PostgreSQL")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	name := "push_test_" + strings.ToLower(rand.Text())
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DROP SCHEMA "+name+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = name
	isolated, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(isolated.Close)
	for range 2 {
		if _, err := isolated.Exec(ctx, schema); err != nil {
			t.Fatal(err)
		}
	}
	return &PostgresStore{pool: isolated}
}

func checkPushStore(t *testing.T, store pushStore) {
	t.Helper()
	ctx := t.Context()
	reg := pushRegistration{Owner: "alice", Installation: installID, Topic: "app", Environment: "sandbox", Token: "ab", Kinds: []string{"question"}, RegisteredAt: time.Now().UTC()}
	register := func() {
		t.Helper()
		if err := store.registerPush(ctx, reg); err != nil {
			t.Fatal(err)
		}
	}
	targets := func(owner string, n int) []pushRegistration {
		t.Helper()
		out, err := store.pushTargets(ctx, owner, "app", "question")
		if err != nil || len(out) != n {
			t.Fatalf("targets for %s: %v %v", owner, out, err)
		}
		return out
	}
	register()
	old := targets("alice", 1)[0]
	reg.RegisteredAt = reg.RegisteredAt.Add(time.Second)
	register()
	if err := store.expirePush(ctx, old); err != nil {
		t.Fatal(err)
	}
	targets("alice", 1)
	reg.Token = "bc"
	register()
	if got := targets("alice", 1)[0]; got.Token != "bc" {
		t.Fatal("old token retained")
	}
	reg.Owner = "bob"
	register()
	targets("alice", 0)
	current := targets("bob", 1)[0]
	if err := store.expirePush(ctx, current); err != nil {
		t.Fatal(err)
	}
	targets("bob", 0)
}
