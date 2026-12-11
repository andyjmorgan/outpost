package server

import (
	"context"
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5"
)

type memoryGitHub struct {
	mu       sync.Mutex
	accounts map[string]GitHubAccount
}

func (m *MemoryStore) GitHubAccount(_ context.Context, owner string) (*GitHubAccount, error) {
	m.github.mu.Lock()
	defer m.github.mu.Unlock()
	a, ok := m.github.accounts[owner]
	if !ok {
		return nil, nil
	}
	return &a, nil
}

func (m *MemoryStore) SetGitHubAccount(ctx context.Context, owner string, a *GitHubAccount) error {
	return m.ConnectGitHubAccount(ctx, owner, func() (*GitHubAccount, error) { return a, nil })
}

func (m *MemoryStore) ConnectGitHubAccount(_ context.Context, owner string, connect func() (*GitHubAccount, error)) error {
	m.github.mu.Lock()
	defer m.github.mu.Unlock()
	m.mu.Lock()
	deleted := m.accountDeleted(owner)
	m.mu.Unlock()
	if deleted {
		return errAccountDeleted
	}
	a, err := connect()
	if err != nil {
		return err
	}
	if m.github.accounts == nil {
		m.github.accounts = map[string]GitHubAccount{}
	}
	m.github.accounts[owner] = *a
	return nil
}

func (m *MemoryStore) RemoveGitHubAccount(_ context.Context, owner string) (*GitHubAccount, error) {
	m.github.mu.Lock()
	defer m.github.mu.Unlock()
	a, ok := m.github.accounts[owner]
	if !ok {
		return nil, nil
	}
	delete(m.github.accounts, owner)
	return &a, nil
}

func (m *MemoryStore) ChangeGitHubCredentials(_ context.Context, owner, token string, change func(*GitHubAccount) error) (*GitHubAccount, error) {
	m.github.mu.Lock()
	defer m.github.mu.Unlock()
	a, ok := m.github.accounts[owner]
	if !ok {
		return nil, nil
	}
	if a.Token == token {
		if err := change(&a); err != nil {
			return nil, err
		}
		m.github.accounts[owner] = a
	}
	return &a, nil
}

const githubAccountColumns = `login, token, scope, connected_at, refresh_token, expires_at`
const readGitHubAccount = `SELECT ` + githubAccountColumns + ` FROM github_accounts WHERE owner = $1`

// The associated data a GitHub token or login is sealed with: its column and its account.
func githubTokenContext(column, owner string) string {
	return "github_accounts." + column + "\x00" + owner
}

func (p *PostgresStore) scanGitHubAccount(owner string, row pgx.Row) (*GitHubAccount, error) {
	var a GitHubAccount
	err := row.Scan(&a.Login, &a.Token, &a.Scope, &a.ConnectedAt, &a.RefreshToken, &a.ExpiresAt)
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.Login = p.openShown(a.Login, githubTokenContext("login", owner))
	if a.Token, err = p.sealer.Open(a.Token, githubTokenContext("token", owner)); err != nil {
		return nil, err
	}
	if a.RefreshToken, err = p.sealer.Open(a.RefreshToken, githubTokenContext("refresh_token", owner)); err != nil {
		return nil, err
	}
	return &a, nil
}

// sealGitHubTokens returns the token and refresh token as they are stored.
func (p *PostgresStore) sealGitHubTokens(owner, token, refresh string) (string, string, error) {
	t, err := p.sealer.seal(token, githubTokenContext("token", owner))
	if err != nil {
		return "", "", err
	}
	r, err := p.sealer.seal(refresh, githubTokenContext("refresh_token", owner))
	return t, r, err
}

func (p *PostgresStore) GitHubAccount(ctx context.Context, owner string) (*GitHubAccount, error) {
	return p.scanGitHubAccount(owner, p.pool.QueryRow(ctx, readGitHubAccount, owner))
}

func (p *PostgresStore) SetGitHubAccount(ctx context.Context, owner string, a *GitHubAccount) error {
	return p.ConnectGitHubAccount(ctx, owner, func() (*GitHubAccount, error) { return a, nil })
}

func (p *PostgresStore) ConnectGitHubAccount(ctx context.Context, owner string, connect func() (*GitHubAccount, error)) error {
	return p.withActiveAccount(ctx, owner, func(tx pgx.Tx) error {
		a, err := connect()
		if err != nil {
			return err
		}
		token, refresh, err := p.sealGitHubTokens(owner, a.Token, a.RefreshToken)
		if err != nil {
			return err
		}
		login, err := p.sealNew(a.Login, githubTokenContext("login", owner))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO github_accounts (owner, login, token, scope, connected_at, refresh_token, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (owner) DO UPDATE SET login = EXCLUDED.login, token = EXCLUDED.token, scope = EXCLUDED.scope, connected_at = EXCLUDED.connected_at,
		refresh_token = EXCLUDED.refresh_token, expires_at = EXCLUDED.expires_at`,
			owner, login, token, a.Scope, a.ConnectedAt, refresh, a.ExpiresAt)
		return err
	})
}

func (p *PostgresStore) RemoveGitHubAccount(ctx context.Context, owner string) (*GitHubAccount, error) {
	return p.scanGitHubAccount(owner, p.pool.QueryRow(ctx, `DELETE FROM github_accounts WHERE owner = $1 RETURNING `+githubAccountColumns, owner))
}

func (p *PostgresStore) ChangeGitHubCredentials(ctx context.Context, owner, token string, change func(*GitHubAccount) error) (*GitHubAccount, error) {
	var a *GitHubAccount
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		var err error
		a, err = p.scanGitHubAccount(owner, tx.QueryRow(ctx, readGitHubAccount+" FOR UPDATE", owner))
		if err != nil || a == nil || a.Token != token {
			return err
		}
		if err := change(a); err != nil {
			return err
		}
		token, refresh, err := p.sealGitHubTokens(owner, a.Token, a.RefreshToken)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE github_accounts SET token = $2, refresh_token = $3, expires_at = $4 WHERE owner = $1`, owner, token, refresh, a.ExpiresAt)
		return err
	})
	return a, err
}

// UseSealer makes the store seal the secrets it writes and open those it reads with s, and seals
// any stored in plain. It runs at every start, not once: while a deploy rolls, a server from
// before sealing may still write a plain token, and the next start seals it. Names, logins and
// device tokens wait for every live process to read sealed values (seal_store.go).
func (p *PostgresStore) UseSealer(ctx context.Context, s *Sealer) error {
	p.sealer = s
	if s == nil {
		warnNoKey()
		return nil
	}
	rows, err := p.pool.Query(ctx, `SELECT owner FROM github_accounts
		WHERE (token <> '' AND token NOT LIKE $1) OR (refresh_token <> '' AND refresh_token NOT LIKE $1)`, sealedPrefix+"%")
	if err != nil {
		return err
	}
	owners, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, owner := range owners {
		err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
			a, err := p.scanGitHubAccount(owner, tx.QueryRow(ctx, readGitHubAccount+" FOR UPDATE", owner))
			if err != nil || a == nil {
				return err
			}
			token, refresh, err := p.sealGitHubTokens(owner, a.Token, a.RefreshToken)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE github_accounts SET token = $2, refresh_token = $3 WHERE owner = $1`, owner, token, refresh)
			return err
		})
		if err != nil {
			return fmt.Errorf("sealing GitHub tokens: %w", err)
		}
	}
	return nil
}
