package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

var errAccountDeleted = errors.New("account has been deleted")

type accountStore interface {
	RevokedOwners(ctx context.Context, owners []string) ([]string, error)
	// DeleteAccount revokes the current GitHub grant under its store lock before
	// committing local erasure. On a revocation error the credentials survive for retry.
	DeleteAccount(ctx context.Context, owner string, until time.Time, revoke func(*GitHubAccount) error) error
}

func (m *MemoryStore) accountDeleted(owner string) bool {
	return time.Now().Before(m.revoked[sha256.Sum256([]byte(owner))])
}

func (m *MemoryStore) RevokedOwners(_ context.Context, owners []string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var revoked []string
	for _, owner := range owners {
		if m.accountDeleted(owner) {
			revoked = append(revoked, owner)
		}
	}
	return revoked, nil
}

func (m *MemoryStore) DeleteAccount(_ context.Context, owner string, until time.Time, revoke func(*GitHubAccount) error) error {
	m.github.mu.Lock()
	defer m.github.mu.Unlock()
	if account, ok := m.github.accounts[owner]; ok {
		if err := revoke(&account); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.revoked == nil {
		m.revoked = map[[32]byte]time.Time{}
	}
	m.revoked[sha256.Sum256([]byte(owner))] = until
	delete(m.github.accounts, owner)
	for id, d := range m.devices {
		if d.Owner == owner {
			m.removeDevice(owner, id)
			delete(m.gens, id)
		}
	}
	m.push = slices.DeleteFunc(m.push, func(r pushRegistration) bool { return r.Owner == owner })
	delete(m.prefs, owner)
	m.forgetGroups(owner, "")
	delete(m.shapes, owner)
	delete(m.sighted, owner)
	delete(m.revisions, owner)
	maps.DeleteFunc(m.tickets, func(_ string, t memTicket) bool { return t.owner == owner })
	for _, owners := range m.present {
		delete(owners, owner)
	}
	delete(m.leases, owner)
	maps.DeleteFunc(m.kept, func(k KeptAlert, _ time.Time) bool { return k.Owner == owner })
	maps.DeleteFunc(m.ended, func(k endedKey, _ memEnded) bool { return k.owner == owner })
	m.publish(Event{Kind: EventAccountGone, Owner: owner})
	return nil
}

const isDeleted = `SELECT EXISTS (SELECT 1 FROM revoked_accounts WHERE subject_hash = sha256(convert_to($1, 'UTF8')) AND expires > now())`

func (p *PostgresStore) RevokedOwners(ctx context.Context, owners []string) ([]string, error) {
	rows, err := p.pool.Query(ctx, `SELECT o FROM unnest($1::text[]) o JOIN revoked_accounts
		ON subject_hash = sha256(convert_to(o, 'UTF8')) AND expires > now()`, owners)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Serialize writes that can create owner data with deletion, even when there is no
// existing row to lock. Writers to different owners and ordinary writes to one owner
// can proceed concurrently. The second statement sees a deletion that won the lock.
func (p *PostgresStore) withActiveAccount(ctx context.Context, owner string, write func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended($1, 7411002))`, owner); err != nil {
			return err
		}
		var deleted bool
		if err := tx.QueryRow(ctx, isDeleted, owner).Scan(&deleted); err != nil {
			return err
		}
		if deleted {
			return errAccountDeleted
		}
		return write(tx)
	})
}

func (p *PostgresStore) DeleteAccount(ctx context.Context, owner string, until time.Time, revoke func(*GitHubAccount) error) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 7411002))`, owner); err != nil {
			return err
		}
		a, err := p.scanGitHubAccount(owner, tx.QueryRow(ctx, readGitHubAccount+" FOR UPDATE", owner))
		if err != nil {
			return err
		}
		if a != nil {
			if err := revoke(a); err != nil {
				return err
			}
		}

		// Deleting devices cascades to their agent_wakes and agent_pins. Deleting
		// shapes cascades to shape_sightings. Notify the same listeners as Remove.
		rows, err := tx.Query(ctx, `DELETE FROM devices WHERE owner = $1 RETURNING id`, owner)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := notify(ctx, tx, Event{Kind: EventGone, ID: id, Owner: owner}); err != nil {
				return err
			}
		}
		for _, table := range []string{"github_accounts", "push_installations", "preferences", "groups", "group_members", "shapes", "directory", "relay_tickets", "relay_presence", "relay_leases", "relay_kept_alerts", "agent_wakes", "ended_sessions"} {
			if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE owner = $1", owner); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO revoked_accounts (subject_hash, expires) VALUES (sha256(convert_to($1, 'UTF8')), $2)
			ON CONFLICT (subject_hash) DO UPDATE SET expires = GREATEST(revoked_accounts.expires, excluded.expires)`, owner, until); err != nil {
			return err
		}
		return notify(ctx, tx, Event{Kind: EventAccountGone, Owner: owner})
	})
}
