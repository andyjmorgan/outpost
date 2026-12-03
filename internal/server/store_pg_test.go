package server

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"
)

// openTestPostgres opens OUTPOST_TEST_DATABASE_URL (a scratch database it may wipe), or skips.
func openTestPostgres(t *testing.T) *PostgresStore {
	t.Helper()
	dsn := os.Getenv("OUTPOST_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("OUTPOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	p, err := OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.pool.Close)
	if _, err := p.pool.Exec(ctx, `TRUNCATE devices, directory, access_events CASCADE`); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPostgresKeepsProvenKeysLevelsAndTheRevision(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	// The schema applies again over itself, as each server start does.
	if again, err := OpenPostgres(ctx, os.Getenv("OUTPOST_TEST_DATABASE_URL")); err != nil {
		t.Fatalf("applying the schema twice: %v", err)
	} else {
		again.pool.Close()
	}
	for _, id := range []string{"box1", "box2"} {
		if err := p.Enrol(ctx, Device{ID: id, Owner: "alice", Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	rev := func() int64 {
		r, _, err := p.Directory(ctx, "alice")
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if rev() != 0 {
		t.Fatalf("revision before any change: %d", rev())
	}
	if d, _ := p.Get(ctx, "box1"); d.Level != LevelView || d.NoisePub != nil {
		t.Fatalf("a new device: %+v", d)
	}
	k1, k2 := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	if out, err := p.ProveKey(ctx, "alice", "box1", k1); err != nil || out != KeyFirst || rev() != 1 {
		t.Fatalf("first proof: %v %v rev %d", out, err, rev())
	}
	if out, err := p.ProveKey(ctx, "alice", "box1", k1); err != nil || out != KeySame || rev() != 1 {
		t.Fatalf("same key: %v %v rev %d", out, err, rev())
	}
	if _, err := p.ProveKey(ctx, "bob", "box1", k1); err != ErrNotEnrolled {
		t.Fatalf("another account proving: %v", err)
	}
	if _, err := p.pool.Exec(ctx, `UPDATE devices SET level = 'steer' WHERE id = 'box1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.pool.Exec(ctx, `UPDATE devices SET level = 'admin' WHERE id = 'box1'`); err == nil {
		t.Fatal("an unknown level was stored")
	}
	if out, err := p.ProveKey(ctx, "alice", "box1", k2); err != nil || out != KeyChanged || rev() != 2 {
		t.Fatalf("a new key: %v %v rev %d", out, err, rev())
	}
	d, _ := p.Get(ctx, "box1")
	if d.Level != LevelView || !bytes.Equal(d.NoisePub, k2) || d.KeyChangedAt == nil || time.Since(*d.KeyChangedAt) > time.Minute {
		t.Fatalf("after the key change: %+v", d)
	}
	// Enrolling again keeps the proven key.
	if err := p.Enrol(ctx, Device{ID: "box1", Owner: "alice", Name: "box1"}); err != nil {
		t.Fatal(err)
	}
	if d, _ := p.Get(ctx, "box1"); !bytes.Equal(d.NoisePub, k2) || rev() != 2 {
		t.Fatalf("enrolling again dropped the key or moved the revision: rev %d", rev())
	}
	// Enrolling again under a new name is a change the siblings see.
	if err := p.Enrol(ctx, Device{ID: "box1", Owner: "alice", Name: "renamed"}); err != nil || rev() != 3 {
		t.Fatalf("a new name: %v rev %d", err, rev())
	}
	if found, err := p.Rename(ctx, "alice", "box2", "studio"); !found || err != nil || rev() != 4 {
		t.Fatalf("rename: %v %v rev %d", found, err, rev())
	}
	if found, _ := p.Rename(ctx, "bob", "box2", "x"); found || rev() != 4 {
		t.Fatal("another account's rename moved the revision")
	}
	if found, err := p.Remove(ctx, "alice", "box2"); !found || err != nil || rev() != 5 {
		t.Fatalf("remove: %v %v rev %d", found, err, rev())
	}
	if d, _ := p.Get(ctx, "box2"); d != nil {
		t.Fatal("a removed device is still there")
	}
	r, devices, err := p.Directory(ctx, "alice")
	if err != nil || r != 5 || len(devices) != 1 || devices[0].ID != "box1" || !bytes.Equal(devices[0].NoisePub, k2) {
		t.Fatalf("directory: %d %+v %v", r, devices, err)
	}
}

// A database the previous server version wrote: its machines come through the new columns as
// unproven and at view, and the previous server's queries still work over the new schema.
func TestPostgresUpgradesAnOlderDatabase(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	if _, err := p.pool.Exec(ctx, `DROP TABLE IF EXISTS access_events, directory, agent_wakes, devices CASCADE;
		CREATE TABLE devices (id text PRIMARY KEY, owner text NOT NULL, os text NOT NULL DEFAULT '', arch text NOT NULL DEFAULT '',
			agent_version text NOT NULL DEFAULT '', enrolled_at timestamptz NOT NULL DEFAULT now(),
			name text NOT NULL DEFAULT '', display_name text NOT NULL DEFAULT '');
		INSERT INTO devices (id, owner, name) VALUES ('old1', 'alice', 'old1')`); err != nil {
		t.Fatal(err)
	}
	up, err := OpenPostgres(ctx, os.Getenv("OUTPOST_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer up.pool.Close()
	d, err := up.Get(ctx, "old1")
	if err != nil || d == nil || d.Level != LevelView || d.NoisePub != nil || d.KeyProvenAt != nil {
		t.Fatalf("an older row: %+v %v", d, err)
	}
	// The previous server's own statements, unchanged.
	if _, err := up.pool.Exec(ctx, `INSERT INTO devices (id, owner, os, arch, agent_version, name) VALUES ('old2', 'alice', '', '', '', '')
		ON CONFLICT (id) DO UPDATE SET os = EXCLUDED.os WHERE devices.owner = EXCLUDED.owner`); err != nil {
		t.Fatalf("an older enrol: %v", err)
	}
	var n int
	if err := up.pool.QueryRow(ctx, `SELECT count(*) FROM devices WHERE owner = 'alice'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("an older list: %d %v", n, err)
	}
	if _, err := up.pool.Exec(ctx, `DELETE FROM devices WHERE id = 'old2' AND owner = 'alice'`); err != nil {
		t.Fatalf("an older removal: %v", err)
	}
}

func TestPostgresSetsLevelsAndKeepsAccessEvents(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	if err := p.Enrol(ctx, Device{ID: "box1", Owner: "alice", Name: "box1"}); err != nil {
		t.Fatal(err)
	}
	k1, k2 := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	p.ProveKey(ctx, "alice", "box1", k1)
	p.ProveKey(ctx, "alice", "box1", k2)
	before, _, _ := p.Directory(ctx, "alice")
	if found, err := p.SetLevel(ctx, "bob", "box1", LevelSteer); err != nil || found {
		t.Fatalf("another account: %v %v", found, err)
	}
	if found, err := p.SetLevel(ctx, "alice", "box1", LevelTerminal); err != nil || !found {
		t.Fatalf("set: %v %v", found, err)
	}
	d, _ := p.Get(ctx, "box1")
	after, _, _ := p.Directory(ctx, "alice")
	if d.Level != LevelTerminal || d.KeyChangedAt != nil || after != before+1 {
		t.Fatalf("after setting: %+v rev %d -> %d", d, before, after)
	}
	if _, err := p.SetLevel(ctx, "alice", "box1", "admin"); err == nil {
		t.Fatal("the CHECK let an unknown level in")
	}
	now := time.Now().UTC().Truncate(time.Minute)
	events := []AccessEvent{
		{At: now.Add(-time.Minute), Source: "box2", Target: "box1", Class: "view", Method: "sessions.watch", Outcome: "allowed", Count: 4},
		{At: now, Source: "box2", Target: "box1", Class: "view", Method: "command:session.start", Outcome: "refused:level", Count: 1},
		{At: now.Add(-31 * 24 * time.Hour), Source: "box2", Target: "box1", Class: "view", Method: "old", Outcome: "allowed", Count: 1},
	}
	if err := p.RecordAccess(ctx, "alice", events); err != nil {
		t.Fatal(err)
	}
	got, err := p.AccessEvents(ctx, "alice", now.Add(time.Hour), 2)
	if err != nil || len(got) != 2 || got[0].Method != "command:session.start" || got[1].Count != 4 {
		t.Fatalf("listed: %+v %v", got, err)
	}
	if other, _ := p.AccessEvents(ctx, "bob", now.Add(time.Hour), 10); len(other) != 0 {
		t.Fatalf("bob sees %+v", other)
	}
	if n, err := p.PruneAccess(ctx, time.Now().Add(-accessRetention)); err != nil || n != 1 {
		t.Fatalf("pruned %d %v", n, err)
	}
}
