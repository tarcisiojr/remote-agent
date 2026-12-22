package pgstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const agentCredentialQuery = `SELECT current_hash, pending_hash, generation, start_generation, held_hashes, revoked, renewed_at, boot_expires_at, boot_key, boot_since
	FROM agent_credentials WHERE sandbox_id = $1`

func scanAgentCredential(row pgx.Row) (cp.AgentCredential, error) {
	var c cp.AgentCredential
	err := row.Scan(&c.Current, &c.Pending, &c.Generation, &c.Start, &c.Held, &c.Revoked, &c.RenewedAt, &c.BootExpires, &c.BootKey, &c.BootSince)
	if errors.Is(err, pgx.ErrNoRows) {
		return cp.AgentCredential{}, nil
	}
	return c, err
}

// AgentCredential devolve a credencial da sandbox.
func (s *Store) AgentCredential(ctx context.Context, sandboxID string) (cp.AgentCredential, error) {
	return scanAgentCredential(s.pool.QueryRow(ctx, agentCredentialQuery, sandboxID))
}

// UpdateAgentCredential trava a sandbox enquanto decide: duas trocas da mesma
// credencial acontecem uma depois da outra.
func (s *Store) UpdateAgentCredential(ctx context.Context, sandboxID string, change func(cp.AgentCredential) cp.AgentCredential) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, "SELECT id FROM sandboxes WHERE id = $1 FOR NO KEY UPDATE", sandboxID).Scan(&id); err != nil {
			return mapErr(err)
		}
		c, err := scanAgentCredential(tx.QueryRow(ctx, agentCredentialQuery, sandboxID))
		if err != nil {
			return err
		}
		c = change(c)
		_, err = tx.Exec(ctx, `
			INSERT INTO agent_credentials (sandbox_id, current_hash, pending_hash, generation, start_generation, held_hashes, revoked, renewed_at, boot_expires_at, boot_key, boot_since)
			VALUES ($1, $2, $3, $4, $5, COALESCE($6, '{}'::text[]), $7, $8, $9, $10, $11)
			ON CONFLICT (sandbox_id) DO UPDATE SET current_hash = excluded.current_hash, pending_hash = excluded.pending_hash,
				generation = excluded.generation, start_generation = excluded.start_generation, held_hashes = excluded.held_hashes,
				revoked = excluded.revoked, renewed_at = excluded.renewed_at, boot_expires_at = excluded.boot_expires_at,
				boot_key = excluded.boot_key, boot_since = excluded.boot_since`,
			sandboxID, c.Current, c.Pending, c.Generation, c.Start, c.Held, c.Revoked, c.RenewedAt, c.BootExpires, c.BootKey, c.BootSince)
		return err
	})
}

// AdoptBootTokens preenche a chave de quem ainda não a tem.
func (s *Store) AdoptBootTokens(ctx context.Context, keyID string) error {
	_, err := s.pool.Exec(ctx, "UPDATE agent_credentials SET boot_key = $1 WHERE boot_key = ''", keyID)
	return err
}
