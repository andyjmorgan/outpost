package server

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The strings the tests seed: none may appear in a raw read of any table once sealed.
const (
	canaryName    = "Seal-Canary-Laptop"
	canaryDisplay = "Seal Canary Display"
	canaryLogin   = "seal-canary-login"
	canaryPush    = "sealcanarypushtoken0123456789abcdef"
	canaryMesh    = "sealcanarymeshtoken0123456789abcdef"
	sealOwner     = "6b0c8a7e-seal-owner"
)

// openSealStore is a scratch store with the tables these tests write emptied.
func openSealStore(t *testing.T) *PostgresStore {
	t.Helper()
	p := openTestPostgres(t)
	if _, err := p.pool.Exec(context.Background(), `TRUNCATE github_accounts, push_installations, relay_pods, revoked_accounts`); err != nil {
		t.Fatal(err)
	}
	return p
}

// seedPlain writes one of everything as a server from before sealing would.
func seedPlain(t *testing.T, p *PostgresStore, id, suffix string) {
	t.Helper()
	ctx := context.Background()
	if err := p.Enrol(ctx, Device{ID: id, Owner: sealOwner, OS: "linux", Arch: "amd64", Name: canaryName + suffix}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Rename(ctx, sealOwner, id, canaryDisplay+suffix); err != nil {
		t.Fatal(err)
	}
	if err := p.registerPush(ctx, pushRegistration{Owner: sealOwner, Installation: "inst-" + id, Topic: "app", Environment: "sandbox",
		Token: canaryPush + suffix, Kinds: []string{"question"}, RegisteredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := p.Heartbeat(ctx, Pod{ID: "pod-" + id, MeshAddr: "10.0.0.1:9443", MeshToken: canaryMesh + suffix}); err != nil {
		t.Fatal(err)
	}
}

// rawDump is every row of every table in the schema, as text.
func rawDump(t *testing.T, p *PostgresStore) string {
	t.Helper()
	ctx := context.Background()
	rows, err := p.pool.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	}
	var b strings.Builder
	for _, table := range tables {
		rows, err := p.pool.Query(ctx, `SELECT t::text FROM "`+table+`" t`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			b.WriteString(table + ": " + line + "\n")
		}
	}
	return b.String()
}

func canariesIn(dump string) []string {
	var found []string
	for _, c := range []string{canaryName, canaryDisplay, canaryLogin, canaryPush, canaryMesh} {
		if strings.Contains(strings.ToLower(dump), strings.ToLower(c)) {
			found = append(found, c)
		}
	}
	return found
}

func connectGitHub(t *testing.T, p *PostgresStore, login string) {
	t.Helper()
	if err := p.SetGitHubAccount(context.Background(), sealOwner, &GitHubAccount{Login: login, Token: "gho_x", ConnectedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

// checkReads checks every sealed column reads back as written, for device id with suffix.
func checkReads(t *testing.T, p *PostgresStore, id, suffix string) {
	t.Helper()
	ctx := context.Background()
	d, err := p.Get(ctx, id)
	if err != nil || d == nil || d.Name != canaryName+suffix || d.DisplayName != canaryDisplay+suffix {
		t.Fatalf("Get %s: %+v %v", id, d, err)
	}
	_, devices, err := p.Directory(ctx, sealOwner)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range devices {
		if d.ID == id {
			found = d.Name == canaryName+suffix && d.DisplayName == canaryDisplay+suffix
		}
	}
	if !found {
		t.Fatalf("directory of %s: %+v", id, devices)
	}
	targets, err := p.pushTargets(ctx, sealOwner, "app", "question")
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, r := range targets {
		found = found || (r.Installation == "inst-"+id && r.Token == canaryPush+suffix)
	}
	if !found {
		t.Fatalf("push targets for %s: %+v", id, targets)
	}
	pods, err := p.LivePods(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, pod := range pods {
		found = found || (pod.ID == "pod-"+id && pod.MeshToken == canaryMesh+suffix)
	}
	if !found {
		t.Fatalf("live pods for %s: %+v", id, pods)
	}
}

func useTestSealer(t *testing.T, p *PostgresStore) {
	t.Helper()
	if err := p.UseSealer(context.Background(), testSealer(t)); err != nil {
		t.Fatal(err)
	}
}

func TestSealedColumnsRoundTripAndStayOutOfTheDump(t *testing.T) {
	p := openSealStore(t)
	useTestSealer(t, p)
	p.sealing.Store(true)
	seedPlain(t, p, "dev-a", "")
	connectGitHub(t, p, canaryLogin)

	checkReads(t, p, "dev-a", "")
	a, err := p.GitHubAccount(context.Background(), sealOwner)
	if err != nil || a == nil || a.Login != canaryLogin {
		t.Fatalf("login: %+v %v", a, err)
	}
	if found := canariesIn(rawDump(t, p)); len(found) > 0 {
		t.Fatalf("plain in the database: %v", found)
	}
}

func TestSealStoredSealsOldRowsOnceAndReadsBothForms(t *testing.T) {
	ctx := context.Background()
	p := openSealStore(t)
	// Rows as a server from before sealing wrote them.
	seedPlain(t, p, "dev-old", "")
	connectGitHub(t, p, canaryLogin)
	if found := canariesIn(rawDump(t, p)); len(found) != 5 {
		t.Fatalf("the seed did not store every canary plain: %v", found)
	}

	// A new process: it reads the plain rows, and writes new ones sealed.
	useTestSealer(t, p)
	p.sealing.Store(true)
	seedPlain(t, p, "dev-new", "-2")
	checkReads(t, p, "dev-old", "")
	checkReads(t, p, "dev-new", "-2")
	if a, _ := p.GitHubAccount(ctx, sealOwner); a == nil || a.Login != canaryLogin {
		t.Fatalf("plain login: %+v", a)
	}

	if err := p.SealStored(ctx); err != nil {
		t.Fatal(err)
	}
	first := rawDump(t, p)
	if found := canariesIn(first); len(found) > 0 {
		t.Fatalf("plain after sealing: %v", found)
	}
	// Idempotent: a second run changes nothing (a value sealed again would differ, its nonce
	// being random).
	if err := p.SealStored(ctx); err != nil {
		t.Fatal(err)
	}
	if again := rawDump(t, p); again != first {
		t.Fatalf("a second run changed rows:\n%s\n---\n%s", first, again)
	}
	checkReads(t, p, "dev-old", "")
	checkReads(t, p, "dev-new", "-2")
	if a, _ := p.GitHubAccount(ctx, sealOwner); a == nil || a.Login != canaryLogin {
		t.Fatalf("sealed login: %+v", a)
	}
	// A token registered again is found by its keyed hash: one row, not two.
	if err := p.registerPush(ctx, pushRegistration{Owner: "someone-else", Installation: "inst-x", Topic: "app", Environment: "sandbox",
		Token: canaryPush, Kinds: []string{"question"}, RegisteredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM push_installations`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("registrations: %d %v", n, err)
	}
}

func TestSealedValuesDoNotOpenElsewhere(t *testing.T) {
	ctx := context.Background()
	p := openSealStore(t)
	useTestSealer(t, p)
	p.sealing.Store(true)
	seedPlain(t, p, "dev-a", "")
	seedPlain(t, p, "dev-b", "-b")

	// A's name copied into B's row, and into A's other name column.
	if _, err := p.pool.Exec(ctx, `UPDATE devices SET name = (SELECT name FROM devices WHERE id = 'dev-a') WHERE id = 'dev-b'`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.pool.Exec(ctx, `UPDATE devices SET display_name = name WHERE id = 'dev-a'`); err != nil {
		t.Fatal(err)
	}
	b, _ := p.Get(ctx, "dev-b")
	a, _ := p.Get(ctx, "dev-a")
	if b.Name == canaryName || !sealed(b.Name) || a.DisplayName == canaryName || !sealed(a.DisplayName) {
		t.Fatalf("a copied name opened: %q %q", b.Name, a.DisplayName)
	}
	// Under another owner.
	var stored string
	if err := p.pool.QueryRow(ctx, `SELECT name FROM devices WHERE id = 'dev-a'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if _, err := p.sealer.Open(stored, deviceNameContext("name", "someone-else", "dev-a")); err == nil {
		t.Fatal("a name opened for another owner")
	}

	// A push token moved to another installation is not sent anywhere.
	if _, err := p.pool.Exec(ctx, `WITH a AS (DELETE FROM push_installations WHERE installation = 'inst-dev-a' RETURNING token)
		UPDATE push_installations SET token = (SELECT token FROM a) WHERE installation = 'inst-dev-b'`); err != nil {
		t.Fatal(err)
	}
	targets, err := p.pushTargets(ctx, sealOwner, "app", "question")
	if err != nil || len(targets) != 0 {
		t.Fatalf("targets: %+v %v", targets, err)
	}

	// A mesh token copied to another process does not open.
	if _, err := p.pool.Exec(ctx, `UPDATE relay_pods SET mesh_token = (SELECT mesh_token FROM relay_pods WHERE id = 'pod-dev-a')
		WHERE id = 'pod-dev-b'`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.LivePods(ctx); err == nil {
		t.Fatal("a copied mesh token opened")
	}

	// A login copied from one account to another.
	connectGitHub(t, p, canaryLogin)
	if _, err := p.pool.Exec(ctx, `INSERT INTO github_accounts (owner, login, token) SELECT 'someone-else', login, '' FROM github_accounts WHERE owner = $1`, sealOwner); err != nil {
		t.Fatal(err)
	}
	if other, err := p.GitHubAccount(ctx, "someone-else"); err != nil || other.Login == canaryLogin {
		t.Fatalf("a copied login opened: %+v %v", other, err)
	}
}

func TestFindDeviceMatchesSealedNamesWithoutCase(t *testing.T) {
	ctx := context.Background()
	p := openSealStore(t)
	useTestSealer(t, p)
	p.sealing.Store(true)
	seedPlain(t, p, "dev-a", "")
	for ref, want := range map[string]string{"dev-a": "dev-a", strings.ToUpper(canaryName): "dev-a", strings.ToLower(canaryDisplay): "dev-a"} {
		if got, err := p.FindDevice(ctx, ref); err != nil || got != want {
			t.Fatalf("FindDevice(%q) = %q %v", ref, got, err)
		}
	}
	if _, err := p.FindDevice(ctx, "no such machine"); err == nil {
		t.Fatal("found a machine that isn't there")
	}
	// Without the key a sealed name matches nothing, and an id still does.
	p.ReadWith(nil)
	if _, err := p.FindDevice(ctx, canaryName); err == nil {
		t.Fatal("matched a sealed name without the key")
	}
	if got, err := p.FindDevice(ctx, "dev-a"); err != nil || got != "dev-a" {
		t.Fatalf("by id without the key: %q %v", got, err)
	}
}

// While a process from before sealing is live, a new one writes plain values; once it has gone
// the next heartbeat turns sealing on and seals what was stored.
func TestSealingWaitsForOlderProcesses(t *testing.T) {
	ctx := context.Background()
	p := openSealStore(t)
	// An older process: its upsert does not name seals, so the column keeps its default.
	if _, err := p.pool.Exec(ctx, `INSERT INTO relay_pods (id, mesh_addr, mesh_token, heartbeat) VALUES ('old', '', 'oldtoken', now())`); err != nil {
		t.Fatal(err)
	}
	useTestSealer(t, p)
	seedPlain(t, p, "dev-a", "")
	if p.sealing.Load() {
		t.Fatal("sealing with an older process live")
	}
	connectGitHub(t, p, canaryLogin)
	if found := canariesIn(rawDump(t, p)); len(found) != 5 {
		t.Fatalf("an older process could not read these: %v", found)
	}

	if err := p.RemovePod(ctx, "old"); err != nil {
		t.Fatal(err)
	}
	if err := p.Heartbeat(ctx, Pod{ID: "pod-dev-a", MeshAddr: "10.0.0.1:9443", MeshToken: canaryMesh}); err != nil {
		t.Fatal(err)
	}
	if !p.sealing.Load() {
		t.Fatal("not sealing once every process can")
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(canariesIn(rawDump(t, p))) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("still plain: %v", canariesIn(rawDump(t, p)))
		}
		time.Sleep(50 * time.Millisecond)
	}
	checkReads(t, p, "dev-a", "")
}
