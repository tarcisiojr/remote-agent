package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// APITokenPolicy devolve as regras dos tokens de API.
func (s *Store) APITokenPolicy(ctx context.Context) (cp.APITokenPolicy, error) {
	var p cp.APITokenPolicy
	err := s.pool.QueryRow(ctx, "SELECT enabled, max_days, login_days FROM api_token_policy").Scan(&p.Enabled, &p.MaxDays, &p.LoginDays)
	if errors.Is(err, pgx.ErrNoRows) {
		return cp.DefaultAPITokenPolicy, nil
	}
	return p, mapErr(err)
}

// SetAPITokenPolicy troca as regras.
func (s *Store) SetAPITokenPolicy(ctx context.Context, p cp.APITokenPolicy) error {
	return setAPITokenPolicy(ctx, s.pool, p)
}

func setAPITokenPolicy(ctx context.Context, db querier, p cp.APITokenPolicy) error {
	_, err := db.Exec(ctx, `INSERT INTO api_token_policy (enabled, max_days, login_days) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET enabled = $1, max_days = $2, login_days = $3`, p.Enabled, p.MaxDays, p.LoginDays)
	return mapErr(err)
}

// CreateAPIToken guarda o token, com o hash do valor.
func (s *Store) CreateAPIToken(ctx context.Context, t cp.APIToken, secret string, limit int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// A trava na pessoa põe em fila as criações simultâneas dela.
		var closed bool
		if err := tx.QueryRow(ctx, "SELECT disabled OR must_change_password FROM users WHERE id::text = $1 FOR UPDATE", t.OwnerID).Scan(&closed); err != nil {
			return mapErr(err)
		}
		if closed {
			return cp.ErrForbidden
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM api_tokens WHERE owner_id::text = $1", t.OwnerID).Scan(&count); err != nil {
			return err
		}
		if count >= limit {
			return cp.ErrConflict
		}
		_, err := tx.Exec(ctx, `INSERT INTO api_tokens (id, owner_id, name, token_hash, hint, scopes, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			t.ID, t.OwnerID, t.Name, hashToken(secret), t.Hint, t.Scopes, t.CreatedAt, t.ExpiresAt)
		return mapErr(err)
	})
}

// apiTokens lista os tokens. rest é o resto da consulta, sem valores de fora.
func (s *Store) apiTokens(ctx context.Context, rest string, args ...any) ([]cp.APIToken, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.id, t.owner_id::text, u.name, u.email, t.name, t.scopes, t.hint, t.created_at, t.expires_at, t.last_used_at, u.subject, u.last_login_at
		FROM api_tokens t JOIN users u ON u.id = t.owner_id WHERE `+rest, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.APIToken, error) {
		var t cp.APIToken
		var used, login *time.Time
		var owner cp.User
		err := row.Scan(&t.ID, &t.OwnerID, &t.Owner, &t.OwnerEmail, &t.Name, &t.Scopes, &t.Hint, &t.CreatedAt, &t.ExpiresAt, &used, &owner.Subject, &login)
		if used != nil {
			t.LastUsedAt = *used
		}
		if login != nil {
			t.OwnerLogin = *login
		}
		t.OwnerLocal = owner.IsLocal()
		return t, err
	})
}

func (s *Store) apiToken(ctx context.Context, where, arg string) (cp.APIToken, error) {
	list, err := s.apiTokens(ctx, where, arg)
	if err != nil {
		return cp.APIToken{}, err
	}
	if len(list) == 0 {
		return cp.APIToken{}, cp.ErrNotFound
	}
	return list[0], nil
}

// FindAPIToken acha o token pelo hash do valor.
func (s *Store) FindAPIToken(ctx context.Context, secret string) (cp.APIToken, error) {
	return s.apiToken(ctx, "t.token_hash = $1", hashToken(secret))
}

// GetAPIToken devolve um token.
func (s *Store) GetAPIToken(ctx context.Context, id string) (cp.APIToken, error) {
	return s.apiToken(ctx, "t.id = $1", id)
}

// ListAPITokens traz os da pessoa, ou os de todos.
func (s *Store) ListAPITokens(ctx context.Context, ownerID string) ([]cp.APIToken, error) {
	return s.apiTokens(ctx, "$1 IN ('', t.owner_id::text) ORDER BY t.created_at DESC, t.id DESC", ownerID)
}

// SetAPITokenUsed grava o último uso.
func (s *Store) SetAPITokenUsed(ctx context.Context, id string, at time.Time) error {
	return s.changeOne(ctx, "UPDATE api_tokens SET last_used_at = $2 WHERE id = $1", id, at)
}

// DeleteAPIToken apaga o token.
func (s *Store) DeleteAPIToken(ctx context.Context, id string) error {
	return s.changeOne(ctx, "DELETE FROM api_tokens WHERE id = $1", id)
}
