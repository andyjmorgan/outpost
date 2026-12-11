package server

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// A registration belongs to one installation of the app. A token can change at
// launch or move to another signed-in account on the same phone.
type pushRegistration struct {
	Owner, Installation, Topic, Environment, Token string
	Kinds                                          []string
	RegisteredAt                                   time.Time
}

type pushStore interface {
	registerPush(context.Context, pushRegistration) error
	unregisterPush(ctx context.Context, owner, installation string) error
	hasPush(ctx context.Context, owner, topic string) (bool, error)
	// An empty kind selects all registered installations for an explicit operator alert.
	pushTargets(ctx context.Context, owner, topic, kind string) ([]pushRegistration, error)
	expirePush(context.Context, pushRegistration) error
}

func (m *MemoryStore) registerPush(_ context.Context, r pushRegistration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.accountDeleted(r.Owner) {
		return errAccountDeleted
	}
	m.push = slices.DeleteFunc(m.push, func(old pushRegistration) bool {
		return old.Owner == r.Owner && old.Installation == r.Installation ||
			old.Topic == r.Topic && old.Environment == r.Environment && old.Token == r.Token
	})
	m.push = append(m.push, r)
	return nil
}

func (m *MemoryStore) unregisterPush(_ context.Context, owner, installation string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.push = slices.DeleteFunc(m.push, func(r pushRegistration) bool {
		return r.Owner == owner && r.Installation == installation
	})
	return nil
}

func (m *MemoryStore) hasPush(_ context.Context, owner, topic string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.push, func(r pushRegistration) bool {
		return r.Owner == owner && r.Topic == topic
	}), nil
}

func (m *MemoryStore) pushTargets(_ context.Context, owner, topic, kind string) ([]pushRegistration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []pushRegistration
	for _, r := range m.push {
		if r.Owner == owner && r.Topic == topic && (kind == "" || slices.Contains(r.Kinds, kind)) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *MemoryStore) expirePush(_ context.Context, old pushRegistration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.push = slices.DeleteFunc(m.push, func(r pushRegistration) bool {
		return r.Owner == old.Owner && r.Installation == old.Installation && r.Token == old.Token && r.RegisteredAt.Equal(old.RegisteredAt)
	})
	return nil
}

func (p *PostgresStore) registerPush(ctx context.Context, r pushRegistration) error {
	return p.withActiveAccount(ctx, r.Owner, func(tx pgx.Tx) error {
		// Rotation replaces the installation's old token. Reinstallation or an
		// account switch can also claim its new token from an existing row.
		// Serialize these infrequent writes across both unique keys.
		if _, err := tx.Exec(ctx, "LOCK TABLE push_installations IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM push_installations WHERE owner=$1 AND installation=$2", r.Owner, r.Installation); err != nil {
			return err
		}
		// The token may be sealed, so it is found by its keyed hash, or as itself in a row
		// stored before sealing.
		hash := p.sealer.Lookup(r.Token, pushLookupContext)
		if _, err := tx.Exec(ctx, "DELETE FROM push_installations WHERE topic=$1 AND environment=$2 AND (token=$3 OR token_hash=$4)",
			r.Topic, r.Environment, r.Token, hash); err != nil {
			return err
		}
		token, err := p.sealNew(r.Token, pushTokenContext(r.Owner, r.Installation))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO push_installations(owner,installation,topic,environment,token,kinds,registered_at,token_hash)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
			r.Owner, r.Installation, r.Topic, r.Environment, token, r.Kinds, r.RegisteredAt, hash)
		return err
	})
}

func (p *PostgresStore) unregisterPush(ctx context.Context, owner, installation string) error {
	_, err := p.pool.Exec(ctx, "DELETE FROM push_installations WHERE owner=$1 AND installation=$2", owner, installation)
	return err
}

func (p *PostgresStore) hasPush(ctx context.Context, owner, topic string) (bool, error) {
	var ok bool
	err := p.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM push_installations WHERE owner=$1 AND topic=$2)", owner, topic).Scan(&ok)
	return ok, err
}

func (p *PostgresStore) pushTargets(ctx context.Context, owner, topic, kind string) ([]pushRegistration, error) {
	rows, err := p.pool.Query(ctx, `SELECT owner, installation, topic, environment, token, kinds, registered_at
		FROM push_installations WHERE owner=$1 AND topic=$2 AND ($3::text='' OR $3=ANY(kinds))`, owner, topic, kind)
	if err != nil {
		return nil, err
	}
	regs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pushRegistration])
	if err != nil {
		return nil, err
	}
	out := regs[:0]
	for _, r := range regs {
		token, err := p.sealer.Open(r.Token, pushTokenContext(r.Owner, r.Installation))
		if err != nil {
			// Left in place: a token that does not open with this key is not sent to Apple.
			log.Printf("push: a registered device token: %v", err)
			continue
		}
		r.Token = token
		out = append(out, r)
	}
	return out, nil
}

func (p *PostgresStore) expirePush(ctx context.Context, r pushRegistration) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM push_installations WHERE owner=$1 AND installation=$2
		AND (token=$3 OR token_hash=$5) AND registered_at=$4`, r.Owner, r.Installation, r.Token, r.RegisteredAt,
		p.sealer.Lookup(r.Token, pushLookupContext))
	return err
}
