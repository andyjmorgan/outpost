package server

import (
	"context"
	"fmt"
	"log"

	"github.com/jackc/pgx/v5"
)

// What identifies a person or their machines is sealed in PostgreSQL as GitHub tokens are:
// machine names (devices.name, devices.display_name), the GitHub login, APNs device tokens and
// each process's mesh token. Each is sealed for its column and row, so a value copied elsewhere
// does not open.
//
// A process from before this can't read a sealed value: it would show "v1:…" as a machine's
// name, send it to Apple as a device token (and drop the registration when Apple refuses it),
// and dial the mesh with it. So a process writes these sealed only while every live process says
// in relay_pods that it can read them, and seals the rows already stored when that becomes true.
// Until then it writes them as before. Rows are read in either form.

// The associated data each value is sealed with: its table and column, and its row.
func deviceNameContext(column, owner, id string) string {
	return "devices." + column + "\x00" + owner + "\x00" + id
}

func pushTokenContext(owner, installation string) string {
	return "push_installations.token\x00" + owner + "\x00" + installation
}

func meshTokenContext(pod string) string { return "relay_pods.mesh_token\x00" + pod }

// pushLookupContext keys push_installations.token_hash. It names no row: the same token is
// found whichever account or installation holds it.
const pushLookupContext = "push_installations.token"

// sealNew seals a value for context once every live process can read sealed values, and
// otherwise returns it as it is.
func (p *PostgresStore) sealNew(plain, context string) (string, error) {
	if !p.sealing.Load() {
		return plain, nil
	}
	return p.sealer.seal(plain, context)
}

// openShown opens a value that is only shown (a name or login). One that does not open is
// returned as stored: a plain name that happens to start with "v1:" reads as itself, and a
// damaged one shows rather than failing the whole list.
func (p *PostgresStore) openShown(v, context string) string {
	plain, err := p.sealer.Open(v, context)
	if err != nil {
		p.warnOpen.Do(func() { log.Printf("a stored name does not open (%v): shown as stored", err) })
		return v
	}
	return plain
}

func (p *PostgresStore) openDevice(d *Device) {
	d.Name = p.openShown(d.Name, deviceNameContext("name", d.Owner, d.ID))
	d.DisplayName = p.openShown(d.DisplayName, deviceNameContext("display_name", d.Owner, d.ID))
}

// ReadWith opens sealed values with s without sealing anything (the agent-release command).
func (p *PostgresStore) ReadWith(s *Sealer) {
	p.sealer = s
	if s == nil {
		warnNoKey()
	}
}

func warnNoKey() {
	log.Print("OUTPOST_DATA_KEY is not set: machine names, GitHub logins and device tokens are stored as they are, and sealed ones can't be read")
}

// noteSealing records whether every live process can read sealed values, after a heartbeat.
// When that becomes true it seals the rows stored before, in the background.
func (p *PostgresStore) noteSealing(ctx context.Context) error {
	if p.sealer == nil {
		return nil
	}
	var all bool
	err := p.pool.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM relay_pods
		WHERE heartbeat > now() - make_interval(secs => $1) AND NOT seals)`, podStale.Seconds()).Scan(&all)
	if err != nil {
		return err
	}
	p.sealing.Store(all)
	if !all {
		// An older process is back (a rollback): seal again once it has gone.
		p.swept.Store(false)
		return nil
	}
	if p.swept.CompareAndSwap(false, true) {
		go func() {
			if err := p.SealStored(context.Background()); err != nil {
				log.Printf("sealing stored names and tokens: %v", err)
				p.swept.Store(false)
			}
		}()
	}
	return nil
}

// SealStored seals the identifying values stored in the plain form. It is idempotent: a sealed
// value is recognised by its prefix and left alone, and each row is read again under a lock
// before it is written. Nothing is deleted except a push registration whose token a later
// registration holds too, which registering would have removed.
func (p *PostgresStore) SealStored(ctx context.Context) error {
	if p.sealer == nil {
		return nil
	}
	steps := []struct {
		what string
		run  func(context.Context) error
	}{
		{"machine names", p.sealDeviceNames},
		{"GitHub logins", p.sealGitHubLogins},
		{"device tokens", p.sealPushTokens},
		{"mesh tokens", p.sealMeshTokens},
	}
	for _, s := range steps {
		if err := s.run(ctx); err != nil {
			return fmt.Errorf("%s: %w", s.what, err)
		}
	}
	return nil
}

// plainRows returns the first column of query's rows. Each query selects rows holding a value
// not yet sealed ($1 is the sealed prefix pattern).
func (p *PostgresStore) plainRows(ctx context.Context, query string) ([][]string, error) {
	rows, err := p.pool.Query(ctx, query, sealedPrefix+"%")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) ([]string, error) {
		var a, b string
		err := row.Scan(&a, &b)
		return []string{a, b}, err
	})
}

func (p *PostgresStore) sealDeviceNames(ctx context.Context) error {
	ids, err := p.plainRows(ctx, `SELECT id, owner FROM devices
		WHERE (name <> '' AND name NOT LIKE $1) OR (display_name <> '' AND display_name NOT LIKE $1)`)
	if err != nil {
		return err
	}
	for _, r := range ids {
		id, owner := r[0], r[1]
		err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
			var name, display string
			err := tx.QueryRow(ctx, `SELECT name, display_name FROM devices WHERE id = $1 AND owner = $2 FOR UPDATE`, id, owner).Scan(&name, &display)
			if isNoRows(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if name, err = p.sealPlain(name, deviceNameContext("name", owner, id)); err != nil {
				return err
			}
			if display, err = p.sealPlain(display, deviceNameContext("display_name", owner, id)); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE devices SET name = $3, display_name = $4 WHERE id = $1 AND owner = $2`, id, owner, name, display)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// sealPlain seals v unless it is empty or already sealed.
func (p *PostgresStore) sealPlain(v, context string) (string, error) {
	if v == "" || sealed(v) {
		return v, nil
	}
	return p.sealer.Seal(v, context)
}

func (p *PostgresStore) sealGitHubLogins(ctx context.Context) error {
	owners, err := p.plainRows(ctx, `SELECT owner, '' FROM github_accounts WHERE login <> '' AND login NOT LIKE $1`)
	if err != nil {
		return err
	}
	for _, r := range owners {
		owner := r[0]
		err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
			var login string
			err := tx.QueryRow(ctx, `SELECT login FROM github_accounts WHERE owner = $1 FOR UPDATE`, owner).Scan(&login)
			if isNoRows(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if login, err = p.sealPlain(login, githubTokenContext("login", owner)); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE github_accounts SET login = $2 WHERE owner = $1`, owner, login)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *PostgresStore) sealPushTokens(ctx context.Context) error {
	regs, err := p.plainRows(ctx, `SELECT owner, installation FROM push_installations
		WHERE token NOT LIKE $1 OR token_hash IS NULL`)
	if err != nil {
		return err
	}
	for _, r := range regs {
		owner, installation := r[0], r[1]
		err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
			// As registerPush: the token is unique per topic and environment.
			if _, err := tx.Exec(ctx, "LOCK TABLE push_installations IN SHARE ROW EXCLUSIVE MODE"); err != nil {
				return err
			}
			var reg pushRegistration
			err := tx.QueryRow(ctx, `SELECT topic, environment, token, registered_at FROM push_installations
				WHERE owner = $1 AND installation = $2`, owner, installation).Scan(&reg.Topic, &reg.Environment, &reg.Token, &reg.RegisteredAt)
			if isNoRows(err) {
				return nil
			}
			if err != nil {
				return err
			}
			plain, err := p.sealer.Open(reg.Token, pushTokenContext(owner, installation))
			if err != nil {
				return err
			}
			hash := p.sealer.Lookup(plain, pushLookupContext)
			// While old and new processes overlapped, an older one could store a token a newer
			// one already held. The later registration keeps it, as registering would.
			var newer bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM push_installations
				WHERE topic = $1 AND environment = $2 AND (token = $3 OR token_hash = $4) AND NOT (owner = $5 AND installation = $6)
				AND registered_at > $7)`, reg.Topic, reg.Environment, plain, hash, owner, installation, reg.RegisteredAt).Scan(&newer); err != nil {
				return err
			}
			if newer {
				_, err := tx.Exec(ctx, `DELETE FROM push_installations WHERE owner = $1 AND installation = $2`, owner, installation)
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM push_installations
				WHERE topic = $1 AND environment = $2 AND (token = $3 OR token_hash = $4) AND NOT (owner = $5 AND installation = $6)`,
				reg.Topic, reg.Environment, plain, hash, owner, installation); err != nil {
				return err
			}
			token, err := p.sealPlain(reg.Token, pushTokenContext(owner, installation))
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE push_installations SET token = $3, token_hash = $4 WHERE owner = $1 AND installation = $2`,
				owner, installation, token, hash)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *PostgresStore) sealMeshTokens(ctx context.Context) error {
	pods, err := p.plainRows(ctx, `SELECT id, '' FROM relay_pods WHERE mesh_token <> '' AND mesh_token NOT LIKE $1`)
	if err != nil {
		return err
	}
	for _, r := range pods {
		id := r[0]
		err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
			var token string
			err := tx.QueryRow(ctx, `SELECT mesh_token FROM relay_pods WHERE id = $1 FOR UPDATE`, id).Scan(&token)
			if isNoRows(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if token, err = p.sealPlain(token, meshTokenContext(id)); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE relay_pods SET mesh_token = $2 WHERE id = $1`, id, token)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}
