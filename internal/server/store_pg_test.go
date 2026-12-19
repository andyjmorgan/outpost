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
	if _, err := p.pool.Exec(ctx, `TRUNCATE devices, directory CASCADE`); err != nil {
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

func TestPostgresSetsLevels(t *testing.T) {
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
	if found, err := p.SetLevel(ctx, "alice", "box1", LevelSteer); err != nil || !found {
		t.Fatalf("set: %v %v", found, err)
	}
	d, _ := p.Get(ctx, "box1")
	after, _, _ := p.Directory(ctx, "alice")
	if d.Level != LevelSteer || d.KeyChangedAt != nil || after != before+1 {
		t.Fatalf("after setting: %+v rev %d -> %d", d, before, after)
	}
	if _, err := p.SetLevel(ctx, "alice", "box1", "admin"); err == nil {
		t.Fatal("the CHECK let an unknown level in")
	}
}

func TestPostgresUpgradeErasesMachineAccessHistory(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	if _, err := p.pool.Exec(ctx, `CREATE TABLE access_events (id bigserial PRIMARY KEY, owner text, method text);
		INSERT INTO access_events (owner, method) VALUES ('alice', 'sessions.watch'), ('bob', 'relay.dial')`); err != nil {
		t.Fatal(err)
	}
	up, err := OpenPostgres(ctx, os.Getenv("OUTPOST_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer up.pool.Close()
	var gone bool
	if err := up.pool.QueryRow(ctx, `SELECT to_regclass('access_events') IS NULL`).Scan(&gone); err != nil {
		t.Fatal(err)
	}
	if !gone {
		t.Fatal("the legacy access history table survived the upgrade")
	}
}

func TestPostgresListsTheSignInsOfRemovedMachines(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	if _, err := p.pool.Exec(ctx, `TRUNCATE ended_sessions`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"box1", "box2", "box3"} {
		if err := p.Enrol(ctx, Device{ID: id, Owner: "alice", Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	p.NoteSession(ctx, "alice", "box1", "s1")
	p.NoteSession(ctx, "alice", "box2", "s1")
	p.NoteSession(ctx, "bob", "box3", "s9") // not bob's: left alone
	if d, _ := p.Get(ctx, "box3"); d.SessionID != "" {
		t.Fatalf("another account recorded a session on alice's machine: %+v", d)
	}
	if n, err := p.SessionDevices(ctx, "alice", "s1"); err != nil || n != 2 {
		t.Fatalf("machines on s1: %d %v", n, err)
	}
	// Enrolling again keeps the recorded session.
	if err := p.Enrol(ctx, Device{ID: "box1", Owner: "alice", Name: "box1"}); err != nil {
		t.Fatal(err)
	}
	if found, sid, err := p.RemoveFencing(ctx, "alice", "box1"); !found || sid != "s1" || err != nil {
		t.Fatalf("remove box1: %v %q %v", found, sid, err)
	}
	if fenced, _ := p.Fenced(ctx, "alice", "s1"); !fenced {
		t.Fatal("s1 is not listed")
	}
	if fenced, _ := p.Fenced(ctx, "bob", "s1"); fenced {
		t.Fatal("s1 is listed for another account")
	}
	if n, _ := p.SessionDevices(ctx, "alice", "s1"); n != 1 {
		t.Fatalf("machines left on s1: %d", n)
	}
	// A machine with no recorded session lists nothing; a plain Remove lists nothing.
	if found, sid, err := p.RemoveFencing(ctx, "alice", "box3"); !found || sid != "" || err != nil {
		t.Fatalf("remove box3: %v %q %v", found, sid, err)
	}
	if found, sid, _ := p.RemoveFencing(ctx, "alice", "box3"); found || sid != "" {
		t.Fatal("removed twice")
	}
	if _, err := p.Remove(ctx, "alice", "box2"); err != nil {
		t.Fatal(err)
	}
	pending, err := p.PendingSessions(ctx, 10)
	if err != nil || len(pending) != 1 || pending[0].SessionID != "s1" || pending[0].Owner != "alice" {
		t.Fatalf("pending: %+v %v", pending, err)
	}
	ended := time.Now().UTC()
	if err := p.SessionEnded(ctx, "alice", "s1", ended); err != nil {
		t.Fatal(err)
	}
	if pending, _ := p.PendingSessions(ctx, 10); len(pending) != 0 {
		t.Fatalf("still pending: %+v", pending)
	}
	if n, _ := p.DropEndedSessions(ctx, ended.Add(-time.Minute)); n != 0 {
		t.Fatalf("dropped %d too soon", n)
	}
	if n, _ := p.DropEndedSessions(ctx, ended.Add(time.Minute)); n != 1 {
		t.Fatalf("dropped %d", n)
	}
	if fenced, _ := p.Fenced(ctx, "alice", "s1"); fenced {
		t.Fatal("still listed")
	}
}
